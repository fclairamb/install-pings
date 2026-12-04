---
model: sonnet
effort: medium
pr: batch
automerge: false
---

# Read the pings: latest per install, and aggregated statistics

## Problem

Pings are stored (spec `2026-12-04-01`) and nothing reads them. Two views are needed: the detail (the latest ping of each install) and the aggregate (what the active installs use). The payload fields will change over time, so the aggregate cannot know them.

## Decisions

- Statistics are computed at request time from the stored payloads. No pre-computed table.
- The aggregation is generic: it flattens each payload into dotted paths and aggregates by value type. A field added by a product shows up with no change here.
- One admin token for every project.

## Proposal

1. **Authentication**: `PINGS_ADMIN_TOKEN` (environment). Every `GET /v1/...` endpoint requires `Authorization: Bearer <token>`, compared with `subtle.ConstantTimeCompare`. Wrong or missing token: `401 UNAUTHORIZED`. When the variable is unset, these endpoints answer `404 NOT_FOUND` (the read API is off). A token under 32 characters stops the process at startup.

2. **Common rules**: an unknown project answers `404 NOT_FOUND`. `activeWithin` is a Go duration (`72h` by default, `8760h` at most). The latest ping of an install is its row with the highest `day`. An install is active when that row's `received_at` is within the window. Invalid parameters answer `400 VALIDATION_ERROR`.

3. **`GET /v1/{project}/installs?activeWithin=72h&limit=100`**: the latest ping of each active install, most recent first. `limit` is 100 by default, 1000 at most.

   ```json
   { "data": [ {
       "installUid": "8c1f0e0e-5d0b-4e55-9c0a-2f6f1f0c7a11",
       "firstSeenAt": "2026-11-02T09:12:00Z",
       "lastSeenAt": "2026-12-04T10:00:03Z",
       "days": 31,
       "payload": { "schemaVersion": 1, "installUid": "8c1f0e0e-…", "version": "0.65.0", "metrics": { "users": 3 } }
   } ] }
   ```

   `days` is the number of days with a ping. `payload` is the stored JSON, embedded as JSON (not as a string).

4. **`GET /v1/{project}/installs/{uid}`**: one install, with its 90 most recent pings, newest first. Unknown install: `404 NOT_FOUND`.

   ```json
   { "installUid": "…", "firstSeenAt": "…", "lastSeenAt": "…", "days": 31,
     "pings": [ { "day": "2026-12-04", "receivedAt": "…", "payload": { } } ] }
   ```

5. **`GET /v1/{project}/stats?activeWithin=72h`**: aggregate over the latest payload of each active install.

   ```json
   {
     "project": "solidping",
     "activeWithin": "72h0m0s",
     "installs": 42,
     "numbers": {
       "metrics.users": { "installs": 42, "nonZero": 40, "sum": 210, "min": 0, "max": 35, "avg": 5, "p50": 3, "p90": 12 },
       "metrics.checksByType.http": { "installs": 38, "nonZero": 38, "sum": 912, "min": 1, "max": 140, "avg": 24, "p50": 11, "p90": 60 }
     },
     "values": {
       "version": { "0.65.0": 30, "0.64.1": 12 },
       "context.dbType": { "sqlite": 31, "postgres": 11 },
       "metrics.archiveEnabled": { "false": 39, "true": 3 }
     }
   }
   ```

   Flattening rules:
   - an object adds its key to the path, joined with `.`;
   - a number goes to `numbers`. `installs` counts the installs where the path is present, `nonZero` those where it is not 0. Percentiles use the nearest-rank method on the installs where the path is present;
   - a string or a boolean goes to `values`, as a count of installs per value. A path keeps its 50 most frequent values, the rest is summed under `"(other)"`;
   - arrays and `null` are ignored;
   - the envelope fields `schemaVersion`, `installUid` and `date` are skipped.

   The receiver does not know the names `version`, `context` or `metrics`: they are the products' convention, and the rules above apply to any shape.

6. **`GET /v1/{project}/stats/daily?days=90`**: the number of installs per `day` (the UTC day of the report's `date`), oldest first, days without a ping included with 0. `days` is 90 by default, 730 at most.

   ```json
   { "data": [ { "day": "2026-12-03", "installs": 41 }, { "day": "2026-12-04", "installs": 42 } ] }
   ```

7. **README**: document `PINGS_ADMIN_TOKEN` and one `curl` example per endpoint.

## Tests

- `internal/api/installs_test.go`: latest ping per install is returned (an older day is not), order is most recent first, an install outside `activeWithin` is absent, `limit` caps the list, `days` and `firstSeenAt` are right, another project's installs are absent, the detail endpoint returns the history newest first and 404 for an unknown UID.
- `internal/api/stats_test.go`:
  - three installs with known payloads give the exact `numbers` (including `installs` lower than the total when a path is missing from one payload, and `nonZero`) and `values`;
  - nested objects produce dotted paths, booleans land in `values` as `"true"`/`"false"`, arrays and `null` produce nothing, `schemaVersion`, `installUid` and `date` are absent, and a root-level string such as `version` lands in `values` under its own name;
  - a path with 60 distinct values returns 50 and `"(other)"`;
  - only the latest payload of an install counts (an older ping with other values does not);
  - no active install gives `installs: 0` and empty maps, not an error.
- `internal/api/daily_test.go`: counts per day, zero-filled gaps, `days` bounds.
- `internal/api/auth_test.go`: no header and a wrong token answer 401, the right token answers 200, an unset `PINGS_ADMIN_TOKEN` answers 404, and `POST /v1/{project}/pings` needs no token.
