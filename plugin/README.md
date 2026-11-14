# Surmai Travel private plugin

Run `python plugin/package.py` after installing `jsonschema` and `PyYAML`.
The archive is written outside the source directory under `dist/`.

The remote MCP server is part of Surmai's existing Go application. It is disabled
unless `SURMAI_MCP_ENABLED=true`. Configure its canonical HTTPS `/mcp` URL,
Auth0 issuer (including the trailing slash), and an explicit JSON map from Auth0
subject IDs to normal PocketBase user record IDs. No client secret, user password,
superuser token, or Auth0 Management API token is required by the runtime.

The server checks RS256 signatures against Auth0's rotating JWKS, issuer,
audience, expiry, not-before, subject mapping, scopes, and existing record rules.
The package uses OAuth discovery. The Auth0 API uses per-app authorization, so
the exact dynamically registered host client needs the appropriate delegated
Surmai permissions when the connection is established. Do not authorize an older
ChatGPT client by guessing its name. Keep client-credentials access separate.

Ten tools are exposed: get_profile, list_trips, get_trip_itinerary,
list_expenses, list_attachments, create_trip, update_trip, update_itinerary,
propose_itinerary_changes, and get_proposal. Creation always sets the linked
user as owner. Direct trip patches support names, local calendar dates, notes,
description, destinations and budget. Read get_trip_itinerary first: update_trip
requires its trip_revision and update_itinerary requires its itinerary_revision.
Itinerary batches support 1 to 25 activity/lodging/transportation changes, save
atomically, enforce native record rules, and reject stale revisions. Deletes
require explicit user confirmation and confirm_deletions=true; the tool is
marked destructive so the host can request approval. Proposals remain optional
and use the native Assistant review UI. No path makes another AI API call.
Expense edits, sharing changes, entire-trip deletion and attachment operations
remain excluded, and traveller profile/passport fields are not exported.

The private package binds the existing ChatGPT website connector through
.app.json. After deploying a new backend, refresh that connector's tools in
ChatGPT and publish the matching package to expose the new tools and guidance.

See `deployment/surmai-mcp/README.md` for staged deployment and rollback.
Do not claim the plugin is connected until a real OAuth-linked read succeeds.
