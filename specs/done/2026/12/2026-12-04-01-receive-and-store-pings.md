---
model: sonnet
effort: medium
pr: batch
automerge: false
---

# Receive and store pings: `POST /v1/{project}/pings`

## Problem

Self-hosted installs of a product (first one: SolidPing) will send one anonymous JSON ping a day. Nothing receives them yet. The receiver must work for several products and must not need a release when a product adds a field to its payload.

## Decisions

- One Go binary, `install-pings`, module `github.com/fclairamb/install-pings`. Standard library router (`net/http` with `POST /v1/{project}/pings` patterns), `log/slog`, `database/sql`.
- Storage is PostgreSQL through `github.com/jackc/pgx/v5` and its `stdlib` package, so `database/sql` stays. The pod keeps nothing on disk. One replica, because the per-minute rate limit is in memory.
- 2026-12-04: PostgreSQL instead of SQLite, for the cluster's S3 backups and a stateless pod.
- The server validates an envelope (`schemaVersion`, `installUid`, `date`) and stores the body as sent. It never reads another field.
- A row's `day` is the UTC day of the report's `date` (when the install built it), not the day the server received it. `received_at` is the server's clock.
- The raw IP is never stored and never logged. Payloads are never logged.

## Proposal

1. **Layout**: `main.go` (wiring and graceful shutdown on SIGTERM), `internal/config`, `internal/store`, `internal/api`.

2. **Configuration**, environment only:

   | Variable | Default | Meaning |
   |---|---|---|
   | `PINGS_LISTEN` | `:8080` | Listen address |
   | `PINGS_DATABASE_URL` | required | PostgreSQL libpq URL or keyword DSN. Never logged. Without a password in it, `PGPASSWORD` is used |
   | `PINGS_PROJECTS` | required | Comma-separated allowlist, e.g. `solidping`. Each name matches `^[a-z][a-z0-9-]{0,31}$` |
   | `PINGS_IP_SECRET` | required, 32 characters minimum | Key of the IP hash |
   | `PINGS_TRUSTED_PROXIES` | empty | CIDRs whose `X-Forwarded-For` is trusted |

   A missing or invalid required variable stops the process at startup with a message naming the variable.

3. **Schema**, created at startup when absent, in one transaction:

   ```sql
   CREATE TABLE IF NOT EXISTS pings (
     project     text        NOT NULL,
     install_uid text        NOT NULL,  -- kept as sent
     day         date        NOT NULL,  -- UTC day of the report's date
     received_at timestamptz NOT NULL,  -- server clock at reception
     ip_hash     text        NOT NULL,
     payload     jsonb       NOT NULL,  -- the body
     PRIMARY KEY (project, install_uid, day)
   );
   CREATE INDEX IF NOT EXISTS pings_ip ON pings (project, day, ip_hash);
   ```

   A second ping from the same install for the same `day` replaces the row (`ON CONFLICT (project, install_uid, day) DO UPDATE`). Connection pool: 4 open connections at most, 2 idle, 30 minutes of lifetime.

4. **`POST /v1/{project}/pings`**, public, answers `204` with no body. Checks, in this order:
   - `project` not in the allowlist: `404 NOT_FOUND`.
   - More than 30 requests in the current minute from this IP (in-memory fixed window keyed on the IP hash of the current UTC day, entries dropped when their minute ends): `429 RATE_LIMITED`.
   - Body over 16 KiB (`http.MaxBytesReader`): `413 VALIDATION_ERROR`.
   - Body is not a JSON object, `schemaVersion` is not an integer of 1 or more, `installUid` is not a UUID, or `date` is not an RFC 3339 timestamp: `400 VALIDATION_ERROR`, `detail` names the field.
   - The UTC day of `date` is after the current UTC day, or more than 2 days before it: `400 VALIDATION_ERROR`, `detail` says which. So on 2026-12-04, the accepted days are 12-02, 12-03 and 12-04.
   - More than 200 leaf values, or nesting deeper than 6: `400 VALIDATION_ERROR`.
   - This IP hash already sent 20 distinct `install_uid` for this project and this `day`, and this one is new: `429 RATE_LIMITED`. The count and the upsert share a transaction that first takes `pg_advisory_xact_lock` on (project, day, IP hash), so two requests arriving together cannot both pass at 20.
   - PostgreSQL refuses the body as `jsonb` (`\u0000`, an unpaired surrogate, a number out of range), or a number does not fit a 64-bit float: `400 VALIDATION_ERROR`.

5. **Client IP**: the connection's remote address. When it falls in `PINGS_TRUSTED_PROXIES`, the right-most `X-Forwarded-For` entry that is not itself a trusted proxy.

6. **IP hash**: `hex(HMAC-SHA256(PINGS_IP_SECRET, day + "|" + ip))`, `day` being the row's `day`. Two rows of the same `day` from the same IP share a hash, which is what the 20-install limit counts. The salt changes with the day, so a hash cannot link an install across days.

7. **`GET /healthz`**: `200` when the database answers `SELECT 1` within 2 seconds, else `503`.

8. **Errors** use the shape `{ "title", "code", "detail" }`.

9. **Access log**: method, path pattern, project, status, duration. No IP, no install UID, no payload.

10. **CI**: `.github/workflows/ci.yml` runs `golangci-lint run ./...` and `go test -race ./...` on pull requests and on `main`. Add a `.golangci.yml` and a `Makefile` with `build`, `test`, `lint`, `run`.

11. **README**: replace the "Status" line, document the variables above.

## Tests

- The tests need a real PostgreSQL, given by `PINGS_TEST_DATABASE_URL` (`make db` starts one). Without it they fail, they do not skip. Each test works in its own schema, dropped at the end.
- `internal/api/pings_test.go`:
  - a valid ping answers 204 and the row holds the body, the day of its `date`, a `received_at` from the server clock and a hash;
  - a ping dated 2 days ago answers 204 and is stored under that day, with today's `received_at`;
  - a ping dated 3 days ago, a ping dated tomorrow, a missing `date` and a malformed `date` each answer 400 and write nothing;
  - a second ping with the same day in its `date` replaces the row, a ping dated the next day adds one (inject the clock);
  - unknown project answers 404 and writes nothing;
  - each validation failure (not JSON, array body, missing `schemaVersion`, `schemaVersion: 0`, bad UUID, 17 KiB body, 201 leaves, depth 7) answers its status and writes nothing;
  - the 21st distinct install from one IP for one `day` answers 429, the same install dated the day before answers 204, an already-known install from that IP still answers 204;
  - the 31st request in a minute answers 429, and the next minute answers 204;
  - 30 new installs sent at the same time from one IP leave exactly 20 rows.
- `internal/api/clientip_test.go`: `X-Forwarded-For` is ignored from an untrusted peer and used from a trusted one, including a chain of two trusted proxies.
- `internal/api/iphash_test.go`: same IP and day give the same hash, another day gives another hash, and the raw IP appears neither in the stored row nor in the captured log output.
- `internal/config/config_test.go`: missing `PINGS_DATABASE_URL`, missing `PINGS_PROJECTS`, short `PINGS_IP_SECRET`, invalid project name and invalid CIDR each fail with the variable's name.
