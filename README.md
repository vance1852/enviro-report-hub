# Enviro Report Hub

Enviro Report Hub is a Go backend for environmental supervision reports. Residents submit evidence-backed pollution reports, supervisors triage and assign them, inspectors conduct field inspections, and supervisors approve enforcement actions. It is an operational API rather than a generic CRUD service: report, inspection, evidence, enforcement, audit, idempotency, and notification state move together under explicit transactions and state machines.

## Runtime

- Go 1.22.5 (the module language version is Go 1.22)
- SQLite through the pure-Go `modernc.org/sqlite` driver
- Versioned embedded SQL migrations
- JSON HTTP API at `:8080` by default
- Persistent notification worker with leases, retry backoff, and terminal failures

The application creates its database directory, applies pending migrations, starts the HTTP server and worker, and shuts both down when it receives `SIGINT` or `SIGTERM`.

## Start

```bash
go run ./cmd/server
```

Configuration is provided by environment variables. See `.env.example` for the complete set. Important values are:

| Variable | Default | Meaning |
| --- | --- | --- |
| `ENVIRO_ADDR` | `:8080` | HTTP listen address |
| `ENVIRO_DATABASE_PATH` | `./data/enviro.db` | SQLite database path |
| `ENVIRO_SESSION_TTL` | `8h` | Server-side session lifetime |
| `ENVIRO_WORKER_POLL` | `250ms` | Notification polling interval |
| `ENVIRO_WORKER_LEASE` | `30s` | Job ownership lease |
| `ENVIRO_WORKER_MAX_ATTEMPTS` | `5` | Delivery attempts before permanent failure |
| `ENVIRO_SHUTDOWN_TIMEOUT` | `10s` | Graceful shutdown deadline |
| `ENVIRO_BOOTSTRAP_DEMO` | `false` | Explicitly create local demonstration users in an empty database |

Production startup does not create a fixed-password account. For local exploration only, set `ENVIRO_BOOTSTRAP_DEMO=true` on an empty database. This creates `reporter`, `inspector`, and `supervisor` with the corresponding `<username>-change-me` password. Do not enable that option for a deployed database.

## API

Unauthenticated endpoints:

- `GET /healthz` confirms that the process is alive.
- `GET /readyz` checks the database connection and required SQLite settings.
- `POST /api/v1/login` exchanges a username and password for a revocable random bearer token.

Authenticated endpoints use `Authorization: Bearer <token>`:

- `POST /api/v1/logout` revokes the current server-side session.
- `GET /api/v1/me` returns the authenticated principal.
- `POST /api/v1/reports` submits a report and requires `Idempotency-Key`.
- `GET /api/v1/reports` lists role-scoped reports with status, limit, offset, and time filters.
- `GET /api/v1/reports/{reportID}` returns a role-scoped report.
- `POST /api/v1/reports/{reportID}/triage` triages a submitted report.
- `POST /api/v1/reports/{reportID}/assign` assigns an eligible inspector.
- `POST /api/v1/inspections/{inspectionID}/start` starts assigned field work.
- `POST /api/v1/inspections/{inspectionID}/evidence` records immutable evidence metadata.
- `GET /api/v1/inspections/{inspectionID}/evidence` lists authorized evidence.
- `POST /api/v1/inspections/{inspectionID}/complete` completes an inspection after evidence exists.
- `POST /api/v1/enforcement` proposes an action from a completed inspection.
- `POST /api/v1/enforcement/{actionID}/approve` applies separation of duties and resolves the report.

Every error response has a stable code, user-facing message, and request ID:

```json
{
  "error": {
    "code": "version_conflict",
    "message": "the resource changed; reload and try again",
    "request_id": "f6e7d8c9"
  }
}
```

## Persistence And Consistency

The initial migration creates twelve related business tables plus the migration ledger. Foreign keys are enabled for every connection, WAL mode supports concurrent readers, and a busy timeout avoids immediate transient lock failures.

Multi-entity operations use serializable SQL transactions. Report submission atomically creates the report, lifecycle event, scoped idempotency record, audit event, and notification job. Assignment atomically updates the optimistic report version, establishes the unique active assignment, creates the inspection, and records audit and notification state. Inspection completion and enforcement approval similarly keep report state, evidence prerequisites, audit, and outgoing work consistent.

Optimistic version checks and partial unique indexes protect competing assignments and updates. Notification jobs are persisted before delivery, leased with an expiry, retried with bounded exponential backoff, and recoverable after process restart. Idempotency records bind a caller and key to a request fingerprint, so a replay returns the original resource while different content is rejected.

## Tests

```bash
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
go build ./...
```

The suite uses temporary real SQLite databases. It covers migrations, restart recovery, foreign-key rollback, optimistic concurrency, pagination consistency, job lease recovery, state transitions, authentication expiry and revocation, role and organization isolation, cross-entity workflows, HTTP error contracts, request IDs, worker retries, cancellation, and permanent failure handling. Tests do not require an online service and do not skip the database integration layer.

## Docker

```bash
docker build --platform linux/amd64 -t enviro-report-hub:amd64 .
docker run --rm -p 8080:8080 enviro-report-hub:amd64
```

The multi-stage image uses Go 1.26 (which satisfies the module's Go 1.22 language version) on the builder platform to cross-compile the real `./cmd/server` entry for the requested target. Dependencies are pinned by `go.mod`, `go.sum`, and the committed Go vendor tree so image builds do not depend on an online module proxy. The image copies only the static binary and a writable data directory into a non-root `scratch` runtime. Mount `/data` for persistent storage. Check `http://localhost:8080/healthz` and `http://localhost:8080/readyz` after startup.
