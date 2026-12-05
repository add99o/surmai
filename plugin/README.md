# Surmai Travel private plugin

Run `python plugin/package.py` after installing `jsonschema` and `PyYAML`.
The archive is written outside the source directory under `dist/`.

## Server

The MCP server is part of Surmai's Go application and is disabled unless
`SURMAI_MCP_ENABLED=true`. It listens on its own port, separate from the web app,
and is meant to be reached only over a private container network by an OpenAI
Secure MCP Tunnel client. Never publish the port or point a public reverse proxy
at it.

| Variable | Meaning |
| --- | --- |
| `SURMAI_MCP_ENABLED` | `true` to start the listener |
| `SURMAI_MCP_TOKEN` | Random bearer token, at least 32 characters, no whitespace |
| `SURMAI_MCP_USER_ID` | Record ID of the normal Surmai user every request acts as |
| `SURMAI_MCP_APP_URL` | Base URL of the web app, used for links in tool results |
| `SURMAI_MCP_LISTEN` | Listen address; defaults to `:8081` |

If MCP is enabled and a required value is missing or invalid, Surmai refuses to
start.

Anyone holding the token, or able to use the tunnel it is attached to, acts as
that one user. Restrict who can use the tunnel and the ChatGPT app accordingly.
The collections' record rules still apply to every call. A superuser cannot be
configured, because the user is looked up in the `users` collection.

## Tools

Eight tools are exposed: get_profile, list_trips, get_trip_itinerary,
list_expenses, list_attachments, create_trip, update_trip and update_itinerary.
Creation makes the configured user the owner. Direct trip patches support names,
local calendar dates, notes, description, destinations and budget. Read
get_trip_itinerary first: update_trip requires its trip_revision and
update_itinerary requires its itinerary_revision. Itinerary batches support 1 to
25 activity/lodging/transportation changes, save atomically, enforce record
rules, and reject stale revisions. Deletes require explicit user confirmation and
confirm_deletions=true; the tool is marked destructive so the host can request
approval. No tool calls another AI API. Expense edits, sharing changes,
entire-trip deletion and attachment operations are excluded, and traveller
profile and passport fields are not exported.

Trip `start_date` and `end_date` are calendar days in the timezone saved in the
configured user's Surmai profile, matching how the web app stores them. Without
one, reads assume UTC and writes that set a date are refused.

## Package

The package binds a ChatGPT app through `.app.json`. The app is created in ChatGPT
on the tunnel with authentication set to none, since the tunnel client supplies the
token. If the app is ever recreated, replace the ID there, raise the version and
rebuild the package.

ChatGPT creates a plugin for the app, named `dev-` plus the app ID's suffix. An
upload only updates it if `name` in both manifests stays that value and the
version is higher than the one there. The plugin's Edit page, Advanced tab, shows
both.

See `deployment/surmai-mcp/README.md` for deployment and rollback. Do not claim
the plugin is connected until a real read through the tunnel succeeds.
