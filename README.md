# libredesk-chat-api

Go backend of the Libredesk chat trial. The mobile app talks only to this API;
the API owns customer accounts and relays chat to a self-hosted Libredesk.

## Run

```powershell
Copy-Item .env.example .env
go run . api start
```

`GET http://127.0.0.1:8071/health` answers 200. Ctrl+C stops it cleanly.
