# CefasDB + Go: audit timeline

A dependency-free Go CLI that seeds an audit timeline in [CefasDB](https://github.com/CefasDB/cefasdb-core), using `tenant` as the partition key and a UTC timestamp as the sort key. The query selects one tenant's events from January 10 UTC, with January 11 at midnight as the exclusive upper bound.

## Run with Docker Compose

With Docker and Compose running, from this project directory:

```sh
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:8083/audit
```

Compose starts the app after CefasDB passes `/readyz`. The app stays running, and its health check queries the audit timeline from CefasDB. Set `APP_PORT` to change the host port. Stop with `docker compose down`; data remains in the named volume. `docker compose down -v` also deletes that data.

The database image uses the checksum-verified CefasDB v0.9.4 release binary (Linux amd64/arm64), persistent storage, and a durable single-node profile inspired by CefasDB's `deploy/docker-compose.yml`. The database is only available on the Compose network.

## Run without Docker

Requires Go 1.22+. Download the `cefas-server` binary for your platform from the [CefasDB v0.9.4 release](https://github.com/CefasDB/cefasdb-core/releases/tag/v0.9.4) and start it in a separate terminal (Linux x86-64 shown):

```sh
chmod +x cefas-server-linux-amd64
./cefas-server-linux-amd64 -data ./demo-data -http 127.0.0.1:8080
```

```sh
go run .
```

Set `CEFAS_URL` to override the database URL. The demo uses `go_audit_events` and can be rerun with the same sample data.

Expected output:

```json
[{"tenant":"acme","at":"2026-01-10T10:00:00Z","action":"login"},{"tenant":"acme","at":"2026-01-10T11:00:00Z","action":"export"}]
```
