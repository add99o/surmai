# Surmai MCP behind an OpenAI Secure MCP Tunnel

Surmai serves MCP on a second port that stays inside the Compose network. A
tunnel client in the same project connects outward to OpenAI and forwards calls
to it with a static bearer token. Nothing new is published on the host or the
reverse proxy.

The listener accepts connections on every interface of the container. Any other
container on a network that `surmai` joins can reach it, though it still needs the
token. If `surmai` shares a network with other services, such as a reverse proxy,
consider that exposure. Do not use host networking, which would open the port on
the host.

[`compose.override.example.yaml`](compose.override.example.yaml) shows what to add
to the **existing** Surmai stack. It is not a complete stack and holds
placeholders only. Never start a second Surmai against the same data directory.

## Read this before updating the image

The settings of the earlier public OAuth version are no longer enough. An image
with this change that starts with `SURMAI_MCP_ENABLED=true` but without
`SURMAI_MCP_TOKEN`, `SURMAI_MCP_USER_ID` and `SURMAI_MCP_APP_URL` **refuses to
start**, which takes the web app down with it. The process can exit with status 0,
so an `on-failure` restart policy will not retry it. Change the stack settings in
the same redeploy that pulls the new image, and turn off anything that updates the
image automatically until then.

The earlier version ignores the new variables, and this one ignores the old ones.
With both sets present either image starts, so add the new variables first and
remove the old ones after verification.

## Before cutover

1. Record the running image's repository digest, and keep that image available.
   A mutable `latest` tag is not a rollback artifact.
2. Make a consistent backup of the whole PocketBase data directory, including
   uploaded files, and check the database copies' integrity. A plain copy of an
   active SQLite database is not sufficient.
3. Create a tunnel and a restricted runtime key for it in the OpenAI platform.
4. Generate a random token, for example `openssl rand -hex 32`.
5. Save the token and runtime key as secret variables of the stack, and the tunnel
   ID as a normal one. Keep the token, the key and the real user record ID out of
   Git and logs.

The token and the runtime key are part of the containers' environment, so anything
that prints container configuration will show them, including the logs some
auto-updaters keep. The example excludes `tunnel-client` from Dockhand updates. If
that matters for `surmai` too, exclude it as well, and rotate after any exposure.

## Cutover

- Add the `SURMAI_MCP_*` settings and the `tunnel-client` service from the example.
- Remove `SURMAI_MCP_PUBLIC_URL`, `SURMAI_MCP_AUTH0_ISSUER` and
  `SURMAI_MCP_IDENTITY_MAP`.
- Remove `OPENAI_API_KEY` unless something else needs it. It served the removed
  in-app trip assistant; booking import takes its key from Surmai's settings page.
- Preserve existing data mounts, ports, other settings and the project name.

The removed trip assistant's `trip_assistant_messages` and
`trip_assistant_proposals` collections stay in an existing database with their
history. A migration restricts them to superusers. Delete them from the admin
interface only if you no longer want that history.

## Verification

1. The application is healthy and ordinary signed-in use works.
2. The log shows `MCP listener started`.
3. The public site no longer serves MCP or OAuth discovery: `POST /mcp` and
   `/.well-known/oauth-protected-resource` do not reach an MCP server.
4. The tunnel client reports ready.
5. In ChatGPT, create an app on the tunnel with authentication set to none, then
   check `get_profile` returns the intended user and a trip read works. Try a
   write on a throwaway trip, and check its dates in the web app.

Trip dates follow the timezone saved in that user's Surmai profile settings. Choose
and save one: without it, creating a trip or changing its dates is refused.

A healthy container alone is not proof that the MCP workflow works.

## Rotating or revoking access

Change `SURMAI_MCP_TOKEN` and redeploy both services. To cut access immediately,
stop the tunnel client or delete the tunnel.

## Rollback

Restore the prior stack settings together with the prior image digest and redeploy
against the same data mount. The migration that restricts the old assistant
collections stays applied. The earlier image's assistant reads them through its
own routes and is unaffected; only direct collection API access stays limited to
superusers. Do not remove volumes and do not run `migrate down`.
Restore the backup only if necessary, after accounting for data created since it
was taken.
