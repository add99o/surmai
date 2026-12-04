package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

func TestMCPIntegration(t *testing.T) {
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	makeUser := func(email string) *core.Record {
		u := core.NewRecord(users)
		u.SetEmail(email)
		u.SetPassword("test-password-123")
		if err := app.Save(u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	owner, outsider := makeUser("owner@example.test"), makeUser("outsider@example.test")
	trips := core.NewBaseCollection("trips")
	trips.Fields.Add(&core.TextField{Name: "name"}, &core.TextField{Name: "description"}, &core.TextField{Name: "notes"}, &core.JSONField{Name: "destinations"}, &core.JSONField{Name: "budget"}, &core.DateField{Name: "startDate"}, &core.DateField{Name: "endDate"}, &core.RelationField{Name: "ownerId", CollectionId: users.Id, MaxSelect: 1}, &core.RelationField{Name: "collaborators", CollectionId: users.Id, MaxSelect: 20}, &core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true})
	createRule := "ownerId = @request.auth.id"
	trips.CreateRule = &createRule
	tripRule := "ownerId = @request.auth.id || collaborators.id ?= @request.auth.id"
	trips.ListRule, trips.ViewRule, trips.UpdateRule = &tripRule, &tripRule, &tripRule
	if err := app.Save(trips); err != nil {
		t.Fatal(err)
	}
	activities := core.NewBaseCollection("activities")
	activities.Fields.Add(&core.RelationField{Name: "trip", CollectionId: trips.Id, MaxSelect: 1}, &core.TextField{Name: "name", Required: true}, &core.DateField{Name: "startDate", Required: true}, &core.AutodateField{Name: "created", OnCreate: true}, &core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true})
	childRule := "trip.ownerId = @request.auth.id || trip.collaborators.id ?= @request.auth.id"
	activities.ListRule, activities.ViewRule, activities.CreateRule, activities.UpdateRule, activities.DeleteRule = &childRule, &childRule, &childRule, &childRule, &childRule
	activities.AddIndex("idx_mcp_activity_unique", true, "name", "")
	if err := app.Save(activities); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lodgings", "transportations", "trip_expenses", "trip_attachments"} {
		collection := core.NewBaseCollection(name)
		collection.Fields.Add(&core.RelationField{Name: "trip", CollectionId: trips.Id, MaxSelect: 1}, &core.TextField{Name: "name"}, &core.AutodateField{Name: "created", OnCreate: true})
		if name == "lodgings" || name == "transportations" {
			collection.Fields.Add(&core.TextField{Name: "type"}, &core.TextField{Name: "address"}, &core.TextField{Name: "origin"}, &core.TextField{Name: "destination"}, &core.TextField{Name: "notes"}, &core.DateField{Name: "startDate"}, &core.DateField{Name: "endDate"}, &core.DateField{Name: "departureTime"}, &core.DateField{Name: "arrivalTime"})
			collection.CreateRule, collection.UpdateRule, collection.DeleteRule = &childRule, &childRule, &childRule
		}
		collection.ListRule, collection.ViewRule = &childRule, &childRule
		if err := app.Save(collection); err != nil {
			t.Fatal(err)
		}
	}
	trip := core.NewRecord(trips)
	trip.Set("name", "Test trip")
	trip.Set("ownerId", owner.Id)
	trip.Set("startDate", "2026-01-01 00:00:00.000Z")
	trip.Set("endDate", "2026-01-10 00:00:00.000Z")
	if err := app.Save(trip); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	config := &MCPConfig{AppURL: "https://example.test"}
	connect := func(user *core.Record) *mcp.ClientSession {
		h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return newSurmaiMCPServer(app, config, user) }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		session, err := mcp.NewClient(&mcp.Implementation{Name: "integration-test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	ownerClient, outsiderClient := connect(owner), connect(outsider)
	tools, err := ownerClient.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{"get_profile": true, "list_trips": true, "get_trip_itinerary": true, "list_expenses": true, "list_attachments": true, "create_trip": true, "update_trip": true, "update_itinerary": true}
	if len(tools.Tools) != len(expected) {
		t.Fatalf("unexpected tool count: %d", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if !expected[tool.Name] {
			t.Fatalf("unexpected tool: %s", tool.Name)
		}
		delete(expected, tool.Name)
	}
	if len(expected) != 0 {
		t.Fatalf("missing tools: %v", expected)
	}
	call := func(s *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	content := func(r *mcp.CallToolResult) string {
		if r.IsError {
			t.Fatalf("tool error: %+v", r.Content[0].(*mcp.TextContent))
		}
		b, err := json.Marshal(r.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := content(call(ownerClient, "get_profile", map[string]any{})); !strings.Contains(got, owner.Id) {
		t.Fatalf("profile missing owner id: %s", got)
	}
	if got := content(call(ownerClient, "list_trips", map[string]any{})); !strings.Contains(got, "Test trip") {
		t.Fatalf("owner trip missing: %s", got)
	}
	if got := content(call(outsiderClient, "list_trips", map[string]any{})); strings.Contains(got, trip.Id) || !strings.Contains(got, `"trips":[]`) {
		t.Fatalf("outsider trip list: %s", got)
	}
	if got := content(call(ownerClient, "get_trip_itinerary", map[string]any{"trip_id": trip.Id})); !strings.Contains(got, "Test trip") {
		t.Fatalf("itinerary missing trip: %s", got)
	}
	for _, name := range []string{"list_expenses", "list_attachments"} {
		content(call(ownerClient, name, map[string]any{"trip_id": trip.Id}))
	}
	if r := call(outsiderClient, "get_trip_itinerary", map[string]any{"trip_id": trip.Id}); !r.IsError {
		t.Fatal("outsider read should fail")
	}
	duplicate := map[string]any{"operation": "create", "entity_type": "activity", "fields": map[string]any{"name": "Duplicate", "start_time": "2026-01-02T10:00:00Z"}}
	// Exercise direct writes through the real MCP SDK, not just helper calls.
	decode := func(result *mcp.CallToolResult) map[string]any {
		var data map[string]any
		if err := json.Unmarshal([]byte(content(result)), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	newTrip := map[string]any{"fields": map[string]any{"name": "Winter trip", "start_date": "2027-01-01", "end_date": "2027-01-03", "notes": "Keep this", "destinations": []any{map[string]any{"name": "Honolulu", "timezone": "Pacific/Honolulu"}}, "budget": map[string]any{"value": 2500, "currency": "USD"}}}
	created := decode(call(ownerClient, "create_trip", newTrip))
	newID := created["trip"].(map[string]any)["id"].(string)
	saved, err := app.FindRecordById("trips", newID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.GetString("ownerId") != owner.Id || saved.GetString("startDate") != "2027-01-01 00:00:00.000Z" || saved.GetString("endDate") != "2027-01-03 23:59:59.999Z" {
		t.Fatalf("incorrect owner/dates: %v", saved.PublicExport())
	}
	read := func() map[string]any {
		return decode(call(ownerClient, "get_trip_itinerary", map[string]any{"trip_id": newID}))
	}
	current := read()
	update := map[string]any{"trip_id": newID, "expected_revision": current["trip_revision"], "fields": map[string]any{"name": "Renamed"}}
	if !call(outsiderClient, "update_trip", update).IsError {
		t.Fatal("unauthorized trip update")
	}
	decode(call(ownerClient, "update_trip", update))
	if !call(ownerClient, "update_trip", update).IsError {
		t.Fatal("stale trip update succeeded")
	}
	saved, _ = app.FindRecordById("trips", newID)
	if saved.GetString("notes") != "Keep this" || saved.GetString("ownerId") != owner.Id {
		t.Fatal("patch lost unrelated fields")
	}
	for _, fields := range []map[string]any{{"ownerId": outsider.Id}, {"end_date": "2026-12-31"}, {"start_date": "tomorrow"}, {"name": " "}, {"destinations": []any{map[string]any{"name": "X", "timezone": "Invalid/Zone"}}}, {"budget": map[string]any{"value": -1, "currency": "USD"}}} {
		if !call(ownerClient, "update_trip", map[string]any{"trip_id": newID, "expected_revision": read()["trip_revision"], "fields": fields}).IsError {
			t.Fatalf("invalid patch accepted: %v", fields)
		}
	}
	current = read()
	direct := map[string]any{"trip_id": newID, "expected_revision": current["itinerary_revision"], "changes": []any{map[string]any{"operation": "create", "entity_type": "activity", "fields": map[string]any{"name": "Beach", "start_time": "2027-01-02T10:00:00-10:00"}}}}
	if !call(outsiderClient, "update_itinerary", direct).IsError {
		t.Fatal("unauthorized itinerary update")
	}
	done := decode(call(ownerClient, "update_itinerary", direct))
	activityID := done["changes"].([]any)[0].(map[string]any)["record_id"].(string)
	a, _ := app.FindRecordById("activities", activityID)
	if a.GetString("startDate") != "2027-01-02 10:00:00.000Z" {
		t.Fatal("local wall-clock time shifted")
	}
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("stale itinerary write succeeded")
	}
	// Child changes invalidate revisions even when the trip itself is unchanged.
	beforeChildEdit := read()["itinerary_revision"]
	a.Set("name", "Native edit")
	if err := app.Save(a); err != nil {
		t.Fatal(err)
	}
	direct["expected_revision"] = beforeChildEdit
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("concurrent child edit was overwritten")
	}
	// A later failure rolls back earlier writes in the same direct batch.
	direct["expected_revision"] = read()["itinerary_revision"]
	direct["changes"] = []any{duplicate, duplicate}
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("conflicting direct batch succeeded")
	}
	if n, _ := app.CountRecords("activities", dbx.HashExp{"trip": newID}); n != 1 {
		t.Fatalf("direct batch was not atomic: %d", n)
	}
	// A record from another trip cannot be retargeted through a batch.
	direct["changes"] = []any{map[string]any{"operation": "update", "entity_type": "activity", "record_id": activityID, "fields": map[string]any{"name": "Updated beach"}}}
	direct["trip_id"] = trip.Id
	direct["expected_revision"] = decode(call(ownerClient, "get_trip_itinerary", map[string]any{"trip_id": trip.Id}))["itinerary_revision"]
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("cross-trip target update succeeded")
	}
	direct["trip_id"] = newID
	direct["expected_revision"] = read()["itinerary_revision"]
	decode(call(ownerClient, "update_itinerary", direct))
	direct["expected_revision"] = read()["itinerary_revision"]
	direct["changes"] = []any{map[string]any{"operation": "delete", "entity_type": "activity", "record_id": activityID}}
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("unconfirmed deletion succeeded")
	}
	direct["confirm_deletions"] = true
	denyDelete := "trip.ownerId = 'nobody'"
	activities.DeleteRule = &denyDelete
	if err := app.Save(activities); err != nil {
		t.Fatal(err)
	}
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("collection delete rule bypassed")
	}
	activities.DeleteRule = &childRule
	if err := app.Save(activities); err != nil {
		t.Fatal(err)
	}
	decode(call(ownerClient, "update_itinerary", direct))
	if _, err := app.FindRecordById("activities", activityID); err == nil {
		t.Fatal("confirmed deletion did not delete")
	}
	// Creating a trip also honors a locked collection rule.
	for _, change := range []map[string]any{
		{"operation": "create", "entity_type": "lodging", "fields": map[string]any{"name": "Hotel", "type": "hotel", "address": "Known address", "start_time": "2027-01-01T15:00:00-10:00", "end_time": "2027-01-03T11:00:00-10:00"}},
		{"operation": "create", "entity_type": "transportation", "fields": map[string]any{"type": "flight", "origin": "SFO", "destination": "HNL", "departure_time": "2027-01-01T08:00:00-08:00", "arrival_time": "2027-01-01T12:00:00-10:00"}},
	} {
		decode(call(ownerClient, "update_itinerary", map[string]any{"trip_id": newID, "expected_revision": read()["itinerary_revision"], "changes": []any{change}}))
	}
	saved, _ = app.FindRecordById("trips", newID)
	saved.Set("collaborators", []string{outsider.Id})
	if err := app.Save(saved); err != nil {
		t.Fatal(err)
	}
	update["expected_revision"] = read()["trip_revision"]
	update["fields"] = map[string]any{"description": "Collaborator edit"}
	decode(call(outsiderClient, "update_trip", update))
	saved, _ = app.FindRecordById("trips", newID)
	saved.Set("collaborators", []string{})
	if err := app.Save(saved); err != nil {
		t.Fatal(err)
	}
	update["expected_revision"] = read()["trip_revision"]
	if !call(outsiderClient, "update_trip", update).IsError {
		t.Fatal("revoked collaborator retained write access")
	}
	trips.CreateRule = nil
	if err := app.Save(trips); err != nil {
		t.Fatal(err)
	}
	if !call(ownerClient, "create_trip", newTrip).IsError {
		t.Fatal("locked create rule bypassed")
	}
}
