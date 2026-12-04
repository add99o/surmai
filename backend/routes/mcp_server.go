package routes

// The MCP server listens on its own port, separate from the web app, so that it
// can stay on the private container network behind an outbound tunnel. Never
// publish this port or route a public reverse proxy to it.

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/pocketbase/core"
)

const (
	mcpDefaultListen  = ":8081"
	mcpMinTokenLength = 32
)

type MCPConfig struct {
	Listen string // address of the private MCP listener
	AppURL string // base URL of the web app, used for links in tool results
	UserID string // the normal Surmai user every MCP request acts as
	token  [sha256.Size]byte
}

// MCPConfigFromEnv returns nil when MCP is not enabled. MCP is deliberately
// opt-in and refuses to start with an incomplete configuration.
func MCPConfigFromEnv() (*MCPConfig, error) {
	if os.Getenv("SURMAI_MCP_ENABLED") != "true" {
		return nil, nil
	}
	c := &MCPConfig{
		Listen: os.Getenv("SURMAI_MCP_LISTEN"),
		AppURL: strings.TrimRight(os.Getenv("SURMAI_MCP_APP_URL"), "/"),
		UserID: strings.TrimSpace(os.Getenv("SURMAI_MCP_USER_ID")),
	}
	if c.Listen == "" {
		c.Listen = mcpDefaultListen
	}
	u, err := url.Parse(c.AppURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("SURMAI_MCP_APP_URL must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	if c.UserID == "" {
		return nil, errors.New("SURMAI_MCP_USER_ID must name a Surmai user record")
	}
	token := os.Getenv("SURMAI_MCP_TOKEN")
	if len(token) < mcpMinTokenLength || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
		return nil, errors.New("SURMAI_MCP_TOKEN must be at least 32 characters without whitespace")
	}
	c.token = sha256.Sum256([]byte(token))
	return c, nil
}

// NewMCPHandler authenticates the static bearer token and serves MCP at /mcp.
func NewMCPHandler(app core.App, config *MCPConfig) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		// Server-to-server clients send no Origin. Reject unexpected browser origins.
		if origin := r.Header.Get("Origin"); origin != "" && origin != mcpOrigin(config.AppURL) {
			http.Error(w, "Origin not allowed", http.StatusForbidden)
			return
		}
		auth := strings.Fields(r.Header.Get("Authorization"))
		valid := false
		if len(auth) == 2 && strings.EqualFold(auth[0], "Bearer") {
			given := sha256.Sum256([]byte(auth[1]))
			valid = subtle.ConstantTimeCompare(given[:], config.token[:]) == 1
		}
		if !valid {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Surmai authentication required", http.StatusUnauthorized)
			return
		}
		// Loaded per request so that a deleted user loses access immediately.
		user, err := app.FindRecordById("users", config.UserID)
		if err != nil {
			http.Error(w, "Configured Surmai user unavailable", http.StatusForbidden)
			return
		}
		// A fresh, stateless server per request: there are no sessions to
		// accumulate or expire.
		mcp.NewStreamableHTTPHandler(
			func(*http.Request) *mcp.Server { return newSurmaiMCPServer(app, config, user) },
			&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 256 << 10},
		).ServeHTTP(w, r)
	})
	return mux
}

// StartMCPServer binds the private listener and serves in the background. Bind
// failures are returned so that the application does not start half-configured.
func StartMCPServer(app core.App, config *MCPConfig) (*http.Server, error) {
	listener, err := net.Listen("tcp", config.Listen)
	if err != nil {
		return nil, err
	}
	server := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           NewMCPHandler(app, config),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.Logger().Error("MCP listener stopped", "error", err)
		}
	}()
	return server, nil
}

func mcpOrigin(appURL string) string {
	u, err := url.Parse(appURL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
