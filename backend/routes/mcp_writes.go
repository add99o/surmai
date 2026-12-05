package routes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/pocketbase/core"
)

type mcpDestination struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	StateName   string `json:"stateName,omitempty"`
	CountryName string `json:"countryName,omitempty"`
	Latitude    string `json:"latitude,omitempty"`
	Longitude   string `json:"longitude,omitempty"`
	Timezone    string `json:"timezone,omitempty"`
}
type mcpBudget struct {
	Value    float64 `json:"value"`
	Currency string  `json:"currency"`
}
type mcpTripFields struct {
	Name         *string           `json:"name,omitempty"`
	Description  *string           `json:"description,omitempty"`
	Notes        *string           `json:"notes,omitempty"`
	StartDate    *string           `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD local calendar date"`
	EndDate      *string           `json:"end_date,omitempty" jsonschema:"YYYY-MM-DD local calendar date, inclusive"`
	Destinations *[]mcpDestination `json:"destinations,omitempty" jsonschema:"Complete destination list; omitted preserves existing list, empty clears it"`
	Budget       *mcpBudget        `json:"budget,omitempty"`
}
type mcpCreateTripInput struct {
	Fields mcpTripFields `json:"fields"`
}
type mcpUpdateTripInput struct {
	TripID           string        `json:"trip_id"`
	ExpectedRevision string        `json:"expected_revision" jsonschema:"trip_revision from a fresh get_trip_itinerary"`
	Fields           mcpTripFields `json:"fields"`
}
type mcpUpdateItineraryInput struct {
	TripID           string      `json:"trip_id"`
	ExpectedRevision string      `json:"expected_revision"`
	Changes          []mcpChange `json:"changes"`
	ConfirmDeletions bool        `json:"confirm_deletions,omitempty"`
}

func registerMCPWrites(server *mcp.Server, app core.App, config *MCPConfig, user *core.Record) {
	mcp.AddTool(server, mcpTool("create_trip", "Create a trip owned by the connected user. Requires name, start_date and end_date (YYYY-MM-DD). Optional description, notes, destinations and budget. Does not book travel. After an uncertain result, list trips before retrying to avoid duplicates.", false), func(ctx context.Context, req *mcp.CallToolRequest, in mcpCreateTripInput) (*mcp.CallToolResult, mcpOutput, error) {
		var record *core.Record
		err := app.RunInTransaction(func(tx core.App) error {
			c, err := tx.FindCollectionByNameOrId("trips")
			if err != nil {
				return err
			}
			record = core.NewRecord(c)
			record.Set("ownerId", user.Id)
			if err := mcpSetTripFields(record, user, in.Fields); err != nil {
				return err
			}
			if !mcpCanCreate(tx, user, record) {
				return errors.New("trip creation is not permitted for this user")
			}
			return tx.Save(record)
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, mcpWrittenTrip(config, user, record), nil
	})
	mcp.AddTool(server, mcpTool("update_trip", "Directly update a saved trip's name, dates, description, notes, destinations or budget. Read get_trip_itinerary first and supply trip_revision. Omitted fields are preserved. Empty description/notes or destination list clears them. Ownership and access permissions cannot be changed.", false), func(ctx context.Context, req *mcp.CallToolRequest, in mcpUpdateTripInput) (*mcp.CallToolResult, mcpOutput, error) {
		var record *core.Record
		err := app.RunInTransaction(func(tx core.App) error {
			var err error
			record, err = mcpAccessibleTrip(tx, user, in.TripID, true)
			if err != nil {
				return err
			}
			if in.ExpectedRevision == "" || in.ExpectedRevision != mcpRecordHash(record) {
				return errors.New("trip changed; read get_trip_itinerary again before updating")
			}
			if err := mcpSetTripFields(record, user, in.Fields); err != nil {
				return err
			}
			allowed, err := tx.CanAccessRecord(record, &core.RequestInfo{Auth: user, Method: "PATCH", Body: record.PublicExport()}, record.Collection().UpdateRule)
			if err != nil || !allowed {
				return errors.New("trip update is not permitted for this user")
			}
			return tx.Save(record)
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, mcpWrittenTrip(config, user, record), nil
	})
	tool := mcpTool("update_itinerary", "Directly apply 1 to 25 activity, lodging or transportation creates, updates or deletes atomically. Read get_trip_itinerary first and supply itinerary_revision. Obtain user confirmation before deletions and set confirm_deletions=true only then. Return value applied=true means records were saved.", false)
	destructive := true
	tool.Annotations.DestructiveHint = &destructive
	tool.InputSchema = mcpItinerarySchema()
	mcp.AddTool(server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in mcpUpdateItineraryInput) (*mcp.CallToolResult, mcpOutput, error) {
		if err := mcpValidateChanges(in.Changes); err != nil {
			return nil, nil, err
		}
		for _, c := range in.Changes {
			if c.Operation == "delete" && !in.ConfirmDeletions {
				return nil, nil, errors.New("confirm deletions with the user before setting confirm_deletions=true")
			}
		}
		var output mcpOutput
		err := app.RunInTransaction(func(tx core.App) error {
			trip, err := mcpAccessibleTrip(tx, user, in.TripID, true)
			if err != nil {
				return err
			}
			revision, err := mcpItineraryRevision(tx, user, trip)
			if err != nil {
				return err
			}
			if in.ExpectedRevision == "" || in.ExpectedRevision != revision {
				return errors.New("itinerary changed; read get_trip_itinerary again before updating")
			}
			if err := mcpAuthorizeChanges(tx, user, trip, in.Changes); err != nil {
				return err
			}
			changes := []map[string]any{}
			for _, c := range in.Changes {
				saved, err := mcpApplyChange(tx, trip.Id, c)
				if err != nil {
					return err
				}
				changes = append(changes, saved)
			}
			revision, err = mcpItineraryRevision(tx, user, trip)
			if err != nil {
				return err
			}
			output = mcpOutput{"applied": true, "changes": changes, "itinerary_revision": revision, "url": mcpTripURL(config, trip.Id)}
			return nil
		})
		return nil, output, err
	})
}

func mcpWrittenTrip(config *MCPConfig, user, r *core.Record) mcpOutput {
	return mcpOutput{"applied": true, "trip": mcpTripSummary(user, r, "name", "description", "notes", "destinations", "budget"), "trip_revision": mcpRecordHash(r), "url": mcpTripURL(config, r.Id)}
}
func mcpSetTripFields(r, user *core.Record, f mcpTripFields) error {
	for name, value := range map[string]*string{"name": f.Name, "description": f.Description, "notes": f.Notes} {
		if value != nil {
			if len(*value) > 100000 {
				return fmt.Errorf("%s is too long", name)
			}
			r.Set(name, *value)
		}
	}
	for name, value := range map[string]*string{"startDate": f.StartDate, "endDate": f.EndDate} {
		if value != nil {
			d, err := time.Parse("2006-01-02", *value)
			if err != nil {
				return fmt.Errorf("%s must be YYYY-MM-DD", name)
			}
			location, err := mcpUserLocation(user)
			if err != nil {
				return err
			}
			r.Set(name, mcpDayBoundary(d, location, name == "endDate"))
		}
	}
	if strings.TrimSpace(r.GetString("name")) == "" || r.GetDateTime("startDate").IsZero() || r.GetDateTime("endDate").IsZero() {
		return errors.New("name, start_date and end_date are required")
	}
	if r.GetDateTime("endDate").Time().Before(r.GetDateTime("startDate").Time()) {
		return errors.New("end_date must not precede start_date")
	}
	if f.Destinations != nil {
		if len(*f.Destinations) > 100 {
			return errors.New("at most 100 destinations are supported")
		}
		for _, d := range *f.Destinations {
			if strings.TrimSpace(d.Name) == "" {
				return errors.New("destination name is required")
			}
			if d.Timezone != "" {
				if _, err := time.LoadLocation(d.Timezone); err != nil {
					return errors.New("invalid destination timezone")
				}
			}
		}
		r.Set("destinations", *f.Destinations)
	}
	if f.Budget != nil {
		b := f.Budget
		if b.Value < 0 || math.IsNaN(b.Value) || math.IsInf(b.Value, 0) || len(b.Currency) != 3 || strings.IndexFunc(b.Currency, func(c rune) bool { return c < 'A' || c > 'Z' }) >= 0 {
			return errors.New("budget requires a nonnegative value and a three-letter uppercase currency")
		}
		r.Set("budget", b)
	}
	return nil
}
func mcpItineraryRevision(app core.App, user, trip *core.Record) (string, error) {
	rowsByCollection := mcpOutput{}
	for _, c := range []string{"activities", "lodgings", "transportations"} {
		rows, err := mcpTripRecords(app, user, c, trip.Id)
		if err != nil {
			return "", err
		}
		rowsByCollection[c] = rows
	}
	return mcpItinerarySnapshotRevision(trip, rowsByCollection)
}

// Hash exactly the records returned to the client, rather than rereading them
// and potentially pairing an old preview with a newer revision.
func mcpItinerarySnapshotRevision(trip *core.Record, rowsByCollection mcpOutput) (string, error) {
	snapshot := map[string]any{"trip": mcpRecordHash(trip)}
	for _, c := range []string{"activities", "lodgings", "transportations"} {
		snapshot[c] = rowsByCollection[c]
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}
