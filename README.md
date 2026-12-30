# libredesk-chat-api

Go backend of the Libredesk chat trial. The mobile app talks only to this API.
The API owns customer accounts (SuperTokens and PostgreSQL) and relays chat to a
self-hosted Libredesk, so the inbox secret and Libredesk session tokens never
reach the app.

## Start from a clean checkout

You need Go 1.26.2 or newer, Docker, and Libredesk running on port 9000. Run
these in PowerShell from this folder.

1. Create the settings file:

   ```powershell
   Copy-Item .env.example .env
   ```

   In Libredesk, create an inbox under **Admin > Inboxes > New inbox > Live
   Chat**. Under **Conversations > Users**, allow starting conversations,
   prevent multiple conversations, and leave replies to closed conversations
   allowed. Copy the inbox UUID and secret from the **Setup** tab into `.env` as
   `LIBREDESK_INBOX_ID` and `LIBREDESK_INBOX_SECRET`. Without them the API
   still starts, and chat answers 503 `chat_unavailable`.

2. Start PostgreSQL, create the tables, then start SuperTokens. SuperTokens
   needs the `auth` schema that the first migration creates.

   ```powershell
   docker compose -f docker-compose-local.yml up -d --wait db
   ```

   ```powershell
   go run . migrate up
   ```

   ```powershell
   docker compose -f docker-compose-local.yml up -d --wait
   ```

3. Start the API on `http://127.0.0.1:8071` (`http://10.0.2.2:8071` from the
   Android emulator). Ctrl+C stops it.

   ```powershell
   go run . api start
   ```

To check Libredesk alone, run `go run . libredesk probe` and answer the test
customer from the dashboard. It prints how long the reply took to arrive.

## Test

Tests that need PostgreSQL or SuperTokens skip unless these are set. They use
throwaway databases, but leave test logins in the local SuperTokens.

```powershell
$env:TEST_DATABASE_URL = 'postgres://libredesk_chat:local_dev_only@127.0.0.1:5433/postgres?sslmode=disable'
```

```powershell
$env:TEST_SUPERTOKENS_CONNECTION_URI = 'http://127.0.0.1:3568'
```

```powershell
go test -race ./...
```

`-race` needs a C compiler; leave it out if there is none.

## Generated code

After changing `db/queries` or a migration, run sqlc. Turning cgo off avoids
compiling its C parser:

```powershell
$env:CGO_ENABLED = '0'; go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0 generate; Remove-Item Env:CGO_ENABLED
```

After changing an endpoint, update `internal/services/api/docs/swagger.yaml`:

```powershell
go generate ./internal/services/api
```

## Roll back

`go run . migrate down` removes the `users` table. `migrate down -s 2` also
deletes every login; restart the `auth` container after migrating up again.
