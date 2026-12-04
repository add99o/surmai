package app

import (
	"context"
	"time"

	R "backend/routes"

	"github.com/pocketbase/pocketbase/core"
)

// bindMCP starts the private MCP listener alongside the web app when enabled.
func (surmai *SurmaiApp) bindMCP() {
	surmai.Pb.OnServe().BindFunc(func(se *core.ServeEvent) error {
		config, err := R.MCPConfigFromEnv()
		if err != nil {
			return err
		}
		if config == nil {
			return se.Next()
		}
		// Not fatal: a wrong or deleted user must not take the web app down.
		if _, err := se.App.FindRecordById("users", config.UserID); err != nil {
			se.App.Logger().Warn("SURMAI_MCP_USER_ID does not match a user; MCP requests will be refused", "error", err)
		}
		server, err := R.StartMCPServer(se.App, config)
		if err != nil {
			return err
		}
		se.App.OnTerminate().BindFunc(func(te *core.TerminateEvent) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil {
				te.App.Logger().Warn("MCP listener shutdown", "error", err)
			}
			return te.Next()
		})
		se.App.Logger().Info("MCP listener started", "address", server.Addr)
		return se.Next()
	})
}
