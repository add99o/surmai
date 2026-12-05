package routes

// Exposed to the tests in routes_test, which need the migrated schema from testutil.
var (
	MCPCanCreate       = mcpCanCreate
	NewSurmaiMCPServer = newSurmaiMCPServer
)
