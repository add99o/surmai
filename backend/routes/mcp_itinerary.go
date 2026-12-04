package routes

// Validation, authorization and application of MCP itinerary changes.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

type mcpChange struct {
	Operation  string         `json:"operation"`
	EntityType string         `json:"entity_type"`
	RecordID   *string        `json:"record_id,omitempty"`
	Fields     map[string]any `json:"fields,omitempty"`
	Clear      []string       `json:"clear,omitempty"`
}

// mcpItinerarySchema keeps optional change properties optional. The SDK
// validates this explicit schema before decoding.
func mcpItinerarySchema() map[string]any {
	str := map[string]any{"type": "string"}
	fields := map[string]any{}
	for _, name := range []string{"name", "description", "address", "type", "origin", "destination", "start_time", "end_time", "departure_time", "arrival_time", "confirmation", "notes", "link"} {
		fields[name] = map[string]any{"type": []string{"string", "null"}, "maxLength": 10000}
	}
	fields["metadata"] = map[string]any{"type": "object"}
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"trip_id", "expected_revision", "changes"}, "properties": map[string]any{
		"trip_id":           str,
		"expected_revision": map[string]any{"type": "string", "minLength": 1},
		"confirm_deletions": map[string]any{"type": "boolean"},
		"changes": map[string]any{
			"type": "array", "minItems": 1, "maxItems": 25,
			"description": "Activity fields: name, description, address, start_time, end_time, link, metadata. Lodging fields: name, type, address, start_time, end_time, confirmation, link, metadata. Transportation fields: type, origin, destination, departure_time, arrival_time, notes, link, metadata. Times must be RFC3339 in the event local timezone. A create has no record_id; update and delete require one. Cost editing is not supported.",
			"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"operation", "entity_type"}, "properties": map[string]any{
				"operation":   map[string]any{"type": "string", "enum": []string{"create", "update", "delete"}},
				"entity_type": map[string]any{"type": "string", "enum": []string{"activity", "lodging", "transportation"}},
				"record_id":   map[string]any{"type": []string{"string", "null"}},
				"fields":      map[string]any{"type": "object", "properties": fields, "additionalProperties": false},
				"clear":       map[string]any{"type": "array", "items": str, "maxItems": 50},
			}},
		},
	}}
}

func mcpRecordHash(r *core.Record) string {
	data, _ := json.Marshal(r.PublicExport())
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func mcpValidateChanges(changes []mcpChange) error {
	if len(changes) < 1 || len(changes) > 25 {
		return errors.New("provide 1 to 25 changes")
	}
	for i, change := range changes {
		if _, err := mcpCollectionFor(change.EntityType); err != nil {
			return fmt.Errorf("change %d: %w", i+1, err)
		}
		switch change.Operation {
		case "create":
			if mcpRecordID(change) != "" {
				return fmt.Errorf("change %d: create must not include record_id", i+1)
			}
		case "update", "delete":
			if mcpRecordID(change) == "" {
				return fmt.Errorf("change %d: record_id is required", i+1)
			}
		default:
			return fmt.Errorf("change %d: unsupported operation", i+1)
		}
		if err := mcpValidateTimes(change); err != nil {
			return fmt.Errorf("change %d: %w", i+1, err)
		}
	}
	return nil
}

func mcpValidateTimes(change mcpChange) error {
	first := func(names ...string) string {
		for _, name := range names {
			if value := mcpString(change.Fields[name]); value != "" {
				return value
			}
		}
		return ""
	}
	start, end := first("start_time", "departure_time"), first("end_time", "arrival_time")
	var startTime, endTime time.Time
	var err error
	if start != "" {
		if startTime, err = mcpParseTime(start); err != nil {
			return fmt.Errorf("invalid start time: %w", err)
		}
	}
	if end != "" {
		if endTime, err = mcpParseTime(end); err != nil {
			return fmt.Errorf("invalid end time: %w", err)
		}
	}
	if start != "" && end != "" && !endTime.After(startTime) {
		return errors.New("end time must be after start time")
	}
	return nil
}

// mcpAuthorizeChanges checks the whole batch against the field allow-list and
// the collections' own record rules before anything is written.
func mcpAuthorizeChanges(app core.App, user, trip *core.Record, changes []mcpChange) error {
	seen := map[string]bool{}
	for _, change := range changes {
		collectionName, err := mcpCollectionFor(change.EntityType)
		if err != nil {
			return err
		}
		for field := range change.Fields {
			// Costs use dedicated expense records, which are edited in Surmai.
			if field == "cost_value" || field == "cost_currency" {
				return errors.New("edit expenses in Surmai; MCP itinerary changes do not change costs")
			}
			if !mcpAllowedField(change.EntityType, field) {
				return fmt.Errorf("unsupported field: %s", field)
			}
			if field == "metadata" && len(mcpMap(change.Fields[field])) == 0 {
				return errors.New("metadata must be a nonempty object")
			}
		}
		for _, field := range change.Clear {
			if field == "metadata" || !mcpAllowedField(change.EntityType, field) {
				return fmt.Errorf("unsupported clear field: %s", field)
			}
		}
		var record *core.Record
		method := "POST"
		if change.Operation == "create" {
			collection, err := app.FindCollectionByNameOrId(collectionName)
			if err != nil {
				return err
			}
			record = core.NewRecord(collection)
			record.Set("trip", trip.Id)
		} else {
			record, err = mcpTripRecord(app, collectionName, mcpRecordID(change), trip.Id)
			if err != nil {
				return errors.New("target record unavailable in this trip")
			}
			if !mcpCanAccess(app, user, record, false) {
				return errors.New("target record is not readable by this user")
			}
			key := collectionName + "/" + record.Id
			if seen[key] {
				return errors.New("combine multiple changes to the same record into one change")
			}
			seen[key] = true
			method = "PATCH"
			if change.Operation == "delete" {
				method = "DELETE"
			}
		}
		if method != "DELETE" {
			if err := mcpSetChangeFields(record, change, method == "POST"); err != nil {
				return err
			}
		}
		allowed := false
		switch method {
		case "POST":
			allowed = mcpCanCreate(app, user, record)
		case "PATCH":
			allowed, err = app.CanAccessRecord(record, &core.RequestInfo{Auth: user, Method: method, Body: record.PublicExport()}, record.Collection().UpdateRule)
		case "DELETE":
			allowed, err = app.CanAccessRecord(record, &core.RequestInfo{Auth: user, Method: method, Body: record.PublicExport()}, record.Collection().DeleteRule)
		}
		if err != nil || !allowed {
			return errors.New("target operation is not permitted for this user")
		}
	}
	return nil
}

func mcpApplyChange(app core.App, tripID string, change mcpChange) (map[string]any, error) {
	collectionName, err := mcpCollectionFor(change.EntityType)
	if err != nil {
		return nil, err
	}
	result := func(recordID string) map[string]any {
		return map[string]any{"operation": change.Operation, "entity_type": change.EntityType, "record_id": recordID}
	}
	switch change.Operation {
	case "create":
		collection, err := app.FindCollectionByNameOrId(collectionName)
		if err != nil {
			return nil, err
		}
		record := core.NewRecord(collection)
		record.Set("trip", tripID)
		if err := mcpSetChangeFields(record, change, true); err != nil {
			return nil, err
		}
		if err := app.Save(record); err != nil {
			return nil, err
		}
		return result(record.Id), nil
	case "update", "delete":
		record, err := mcpTripRecord(app, collectionName, mcpRecordID(change), tripID)
		if err != nil {
			return nil, err
		}
		if change.Operation == "delete" {
			if err := app.Delete(record); err != nil {
				return nil, err
			}
			return result(record.Id), nil
		}
		if err := mcpSetChangeFields(record, change, false); err != nil {
			return nil, err
		}
		if err := app.Save(record); err != nil {
			return nil, err
		}
		return result(record.Id), nil
	default:
		return nil, errors.New("unsupported operation")
	}
}

// mcpPocketBaseFields maps tool field names to collection field names.
var mcpPocketBaseFields = map[string]string{
	"name": "name", "description": "description", "address": "address", "type": "type",
	"origin": "origin", "destination": "destination", "notes": "notes", "link": "link",
	"start_time": "startDate", "end_time": "endDate",
	"departure_time": "departureTime", "arrival_time": "arrivalTime",
	"confirmation": "confirmationCode",
}

func mcpSetChangeFields(record *core.Record, change mcpChange, creating bool) error {
	for _, field := range change.Clear {
		if name := mcpPocketBaseFields[field]; name != "" {
			record.Set(name, nil)
		}
	}
	for field, value := range change.Fields {
		name := mcpPocketBaseFields[field]
		if value == nil || name == "" {
			continue
		}
		if strings.HasSuffix(field, "_time") {
			t, err := mcpParseTime(mcpString(value))
			if err != nil {
				return err
			}
			value = t.Format("2006-01-02T15:04:05Z")
		}
		record.Set(name, value)
	}
	if metadata := mcpMap(change.Fields["metadata"]); len(metadata) > 0 {
		record.Set("metadata", metadata)
	}

	if creating {
		required := map[string][]string{
			"activity":       {"name", "startDate"},
			"lodging":        {"name", "type", "address", "startDate", "endDate"},
			"transportation": {"type", "origin", "destination", "departureTime", "arrivalTime"},
		}
		for _, name := range required[change.EntityType] {
			if strings.TrimSpace(record.GetString(name)) == "" {
				return fmt.Errorf("%s is required", name)
			}
		}
	}
	startName, endName := "startDate", "endDate"
	if change.EntityType == "transportation" {
		startName, endName = "departureTime", "arrivalTime"
	}
	start, end := record.GetDateTime(startName).Time(), record.GetDateTime(endName).Time()
	if !start.IsZero() && !end.IsZero() && !end.After(start) {
		return errors.New("end time must be after start time")
	}
	return nil
}

func mcpAllowedField(entity, field string) bool {
	fields := map[string]string{
		"activity":       " name description address start_time end_time link metadata ",
		"lodging":        " name type address start_time end_time confirmation link metadata ",
		"transportation": " type origin destination departure_time arrival_time notes link metadata ",
	}
	return field != "" && strings.Contains(fields[entity], " "+field+" ")
}

func mcpCollectionFor(entity string) (string, error) {
	switch entity {
	case "activity":
		return "activities", nil
	case "lodging":
		return "lodgings", nil
	case "transportation":
		return "transportations", nil
	default:
		return "", errors.New("unsupported entity type")
	}
}

func mcpTripRecord(app core.App, collection, recordID, tripID string) (*core.Record, error) {
	if recordID == "" {
		return nil, errors.New("missing record id")
	}
	record, err := app.FindRecordById(collection, recordID)
	if err != nil {
		return nil, err
	}
	if record.GetString("trip") != tripID {
		return nil, errors.New("record does not belong to this trip")
	}
	return record, nil
}

// mcpParseTime keeps the local wall-clock reading and drops the offset, which
// is how Surmai stores itinerary times.
func mcpParseTime(value string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC), nil
	}
	return time.Parse("2006-01-02T15:04:05", value)
}

func mcpRecordID(change mcpChange) string {
	if change.RecordID == nil {
		return ""
	}
	return strings.TrimSpace(*change.RecordID)
}

func mcpString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func mcpMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
