package routes_test

import (
	"backend/routes"
	"backend/testutil"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

func TestMCPIntegration(t *testing.T) {
	app := testutil.NewApp(t)
	find := func(name string) *core.Collection {
		collection, err := app.FindCollectionByNameOrId(name)
		if err != nil {
			t.Fatal(err)
		}
		return collection
	}
	owner := testutil.CreateUser(t, app, "owner@example.test")
	outsider := testutil.CreateUser(t, app, "outsider@example.test")
	owner.Set("timezone", "America/Los_Angeles")
	if err := app.Save(owner); err != nil {
		t.Fatal(err)
	}
	trips, activities := find("trips"), find("activities")
	// Gives the batch rollback check below a write that fails part way through.
	activities.AddIndex("idx_mcp_activity_unique", true, "name", "")
	if err := app.Save(activities); err != nil {
		t.Fatal(err)
	}
	trip := testutil.CreateTrip(t, app, owner, map[string]any{"name": "Test trip", "startDate": "2026-01-01 00:00:00.000Z", "endDate": "2026-01-10 00:00:00.000Z"})
	ctx := context.Background()
	config := &routes.MCPConfig{AppURL: "https://example.test"}
	connect := func(user *core.Record) *mcp.ClientSession {
		h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return routes.NewSurmaiMCPServer(app, config, user) }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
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
	if saved.GetString("ownerId") != owner.Id || saved.GetString("startDate") != "2027-01-01 08:00:00.000Z" || saved.GetString("endDate") != "2027-01-04 07:59:59.999Z" {
		t.Fatalf("incorrect owner/dates: %v", saved.PublicExport())
	}
	read := func() map[string]any {
		return decode(call(ownerClient, "get_trip_itinerary", map[string]any{"trip_id": newID}))
	}
	current := read()
	for _, trip := range []any{created["trip"], current["trip"]} {
		if got := trip.(map[string]any); got["start_date"] != "2027-01-01" || got["end_date"] != "2027-01-03" {
			t.Fatalf("trip dates did not round trip: %v", got)
		}
	}
	if r := call(outsiderClient, "create_trip", newTrip); !r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "timezone") {
		t.Fatal("a user without a profile timezone must be asked to set one")
	}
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
	activities = find("activities")
	deleteRule := activities.DeleteRule
	denyDelete := "trip.ownerId = 'nobody'"
	activities.DeleteRule = &denyDelete
	if err := app.Save(activities); err != nil {
		t.Fatal(err)
	}
	if !call(ownerClient, "update_itinerary", direct).IsError {
		t.Fatal("collection delete rule bypassed")
	}
	activities.DeleteRule = deleteRule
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
	trips = find("trips")
	trips.CreateRule = nil
	if err := app.Save(trips); err != nil {
		t.Fatal(err)
	}
	if !call(ownerClient, "create_trip", newTrip).IsError {
		t.Fatal("locked create rule bypassed")
	}
}
