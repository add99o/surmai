package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

const testMCPToken = "local-test-token-0123456789abcdefghij"

func setMCPEnv(t *testing.T) {
	t.Helper()
	t.Setenv("SURMAI_MCP_ENABLED", "true")
	t.Setenv("SURMAI_MCP_LISTEN", "")
	t.Setenv("SURMAI_MCP_APP_URL", "https://trip.example.test/")
	t.Setenv("SURMAI_MCP_USER_ID", "user_record_id")
	t.Setenv("SURMAI_MCP_TOKEN", testMCPToken)
}

func TestMCPConfigFailsClosed(t *testing.T) {
	t.Setenv("SURMAI_MCP_ENABLED", "false")
	if config, err := MCPConfigFromEnv(); config != nil || err != nil {
		t.Fatal("disabled MCP must not need config")
	}
	setMCPEnv(t)
	config, err := MCPConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if config.Listen != ":8081" || config.AppURL != "https://trip.example.test" {
		t.Fatalf("unexpected defaults: %q %q", config.Listen, config.AppURL)
	}
	for name, values := range map[string][]string{
		"SURMAI_MCP_APP_URL": {"", "trip.example.test", "ftp://trip.example.test", "https://user:password@trip.example.test", "https://trip.example.test?x=1"},
		"SURMAI_MCP_USER_ID": {"", "  "},
		"SURMAI_MCP_TOKEN":   {"", "too-short", testMCPToken + " ", testMCPToken + "\n"},
	} {
		for _, bad := range values {
			setMCPEnv(t)
			t.Setenv(name, bad)
			if _, err := MCPConfigFromEnv(); err == nil {
				t.Errorf("accepted invalid %s %q", name, bad)
			}
		}
	}
}

func TestMCPAuthenticationBoundaries(t *testing.T) {
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	user := core.NewRecord(users)
	user.SetEmail("mcp-auth@example.test")
	user.SetPassword("local-test-password-123")
	if err := app.Save(user); err != nil {
		t.Fatal(err)
	}
	setMCPEnv(t)
	t.Setenv("SURMAI_MCP_USER_ID", user.Id)
	config, err := MCPConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	handler := NewMCPHandler(app, config)
	call := func(path, authorization, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://surmai:8081"+path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_profile","arguments":{}}}`))
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	valid := "Bearer " + testMCPToken
	for _, tc := range []struct {
		name, path, authorization, origin string
		status                            int
	}{
		{"valid", "/mcp", valid, "", 200},
		{"app origin", "/mcp", valid, "https://trip.example.test", 200},
		{"no token", "/mcp", "", "", 401},
		{"wrong token", "/mcp", "Bearer " + strings.Repeat("x", len(testMCPToken)), "", 401},
		{"truncated token", "/mcp", valid[:len(valid)-1], "", 401},
		{"extended token", "/mcp", valid + "x", "", 401},
		{"no scheme", "/mcp", testMCPToken, "", 401},
		{"basic scheme", "/mcp", "Basic " + testMCPToken, "", 401},
		{"foreign origin", "/mcp", valid, "https://evil.example.test", 403},
		{"other path", "/", valid, "", 404},
		{"web api path", "/api/collections/users/records", valid, "", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := call(tc.path, tc.authorization, tc.origin)
			if w.Code != tc.status {
				t.Fatalf("got %d want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.status == 200 && !strings.Contains(w.Body.String(), user.Id) {
				t.Fatalf("profile did not identify the configured user: %s", w.Body.String())
			}
		})
	}
	send := func(method, body string) int {
		r := httptest.NewRequest(method, "http://surmai:8081/mcp", strings.NewReader(body))
		r.Header.Set("Authorization", valid)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if code := send(method, ""); code != http.StatusMethodNotAllowed {
			t.Errorf("stateless %s got %d", method, code)
		}
	}
	oversized := `{"jsonrpc":"2.0","id":1,"method":"tools/list","padding":"` + strings.Repeat("x", 300<<10) + `"}`
	if code := send(http.MethodPost, oversized); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body got %d", code)
	}
	if err := app.Delete(user); err != nil {
		t.Fatal(err)
	}
	if w := call("/mcp", valid, ""); w.Code != 403 {
		t.Fatalf("deleted user retained access: %d", w.Code)
	}
}
