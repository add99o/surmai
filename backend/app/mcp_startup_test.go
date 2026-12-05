package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "backend/migrations"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
)

type bearer string

func (token bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// Starts the application with its real schema and record rules, then drives the
// private MCP listener the way the tunnel client does.
func TestMCPPrivateListener(t *testing.T) {
	const token = "local-test-token-0123456789abcdefghij"
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	probe.Close()

	t.Setenv("SURMAI_ADMIN_EMAIL", "admin@example.test")
	t.Setenv("SURMAI_ADMIN_PASSWORD", "local-test-password-123")
	pb := pocketbase.NewWithConfig(pocketbase.Config{DefaultDataDir: t.TempDir()})
	if err := pb.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	defer pb.ResetBootstrapState()
	if err := pb.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	users, err := pb.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	user := core.NewRecord(users)
	user.SetEmail("traveller@example.test")
	user.SetPassword("local-test-password-123")
	user.Set("name", "Traveller")
	user.Set("timezone", "Pacific/Honolulu")
	if err := pb.Save(user); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SURMAI_MCP_ENABLED", "true")
	t.Setenv("SURMAI_MCP_LISTEN", address)
	t.Setenv("SURMAI_MCP_APP_URL", "https://trip.example.test")
	t.Setenv("SURMAI_MCP_USER_ID", user.Id)
	t.Setenv("SURMAI_MCP_TOKEN", token)
	surmai := &SurmaiApp{Pb: pb}
	surmai.BindRoutes()
	router, err := apis.NewRouter(pb)
	if err != nil {
		t.Fatal(err)
	}
	if err := pb.OnServe().Trigger(&core.ServeEvent{App: pb, Router: router, Server: &http.Server{}}); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if err := pb.OnTerminate().Trigger(&core.TerminateEvent{App: pb}); err != nil {
			t.Error(err)
		}
	}
	defer stop()

	// The public web router must not serve MCP or OAuth discovery.
	mux, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/mcp", "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Errorf("public router %s got %d", path, response.Code)
		}
	}

	ctx := context.Background()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "startup-test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://" + address + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args map[string]any) map[string]any {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(name, err)
		}
		if result.IsError {
			t.Fatalf("%s: %s", name, result.Content[0].(*mcp.TextContent).Text)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]any{}
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	created := call("create_trip", map[string]any{"fields": map[string]any{"name": "Real schema", "start_date": "2027-01-01", "end_date": "2027-01-05"}})
	tripID := created["trip"].(map[string]any)["id"].(string)
	if !strings.HasPrefix(created["url"].(string), "https://trip.example.test/trips/") {
		t.Fatalf("unexpected link: %v", created["url"])
	}
	read := func() map[string]any { return call("get_trip_itinerary", map[string]any{"trip_id": tripID}) }
	call("update_trip", map[string]any{"trip_id": tripID, "expected_revision": read()["trip_revision"], "fields": map[string]any{"description": "Updated"}})
	done := call("update_itinerary", map[string]any{"trip_id": tripID, "expected_revision": read()["itinerary_revision"], "changes": []any{
		map[string]any{"operation": "create", "entity_type": "activity", "fields": map[string]any{"name": "Museum", "start_time": "2027-01-02T10:00:00-10:00"}},
		map[string]any{"operation": "create", "entity_type": "lodging", "fields": map[string]any{"name": "Hotel", "type": "hotel", "address": "Known address", "start_time": "2027-01-01T15:00:00-10:00", "end_time": "2027-01-03T11:00:00-10:00"}},
		map[string]any{"operation": "create", "entity_type": "transportation", "fields": map[string]any{"type": "flight", "origin": "SFO", "destination": "HNL", "departure_time": "2027-01-01T08:00:00-08:00", "arrival_time": "2027-01-01T12:00:00-10:00"}},
	}})
	activityID := done["changes"].([]any)[0].(map[string]any)["record_id"].(string)
	call("update_itinerary", map[string]any{"trip_id": tripID, "expected_revision": read()["itinerary_revision"], "changes": []any{
		map[string]any{"operation": "update", "entity_type": "activity", "record_id": activityID, "fields": map[string]any{"name": "Gallery"}},
	}})
	call("update_itinerary", map[string]any{"trip_id": tripID, "expected_revision": read()["itinerary_revision"], "confirm_deletions": true, "changes": []any{
		map[string]any{"operation": "delete", "entity_type": "activity", "record_id": activityID},
	}})
	final := read()
	if len(final["activities"].([]any)) != 0 || len(final["lodgings"].([]any)) != 1 || len(final["transportations"].([]any)) != 1 {
		t.Fatalf("unexpected itinerary: %v", final)
	}
	for _, name := range []string{"list_trips", "get_profile"} {
		call(name, map[string]any{})
	}
	for _, name := range []string{"list_expenses", "list_attachments"} {
		call(name, map[string]any{"trip_id": tripID})
	}

	_ = session.Close()
	stop()
	if connection, err := net.Dial("tcp", address); err == nil {
		connection.Close()
		t.Error("MCP listener still accepting after shutdown")
	}
}
