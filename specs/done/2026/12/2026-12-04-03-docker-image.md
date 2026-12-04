---
model: haiku
effort: low
pr: batch
automerge: false
---

# Publish a Docker image

## Problem

The server (specs `2026-12-04-01` and `-02`) has to run on Kubernetes behind `usage.solidping.io`. There is no image.

## Proposal

1. **`Dockerfile`**: multi-stage. Build with the Go version of `go.mod`, `CGO_ENABLED=0`, `-trimpath -ldflags "-s -w"`. Final stage `gcr.io/distroless/static-debian12:nonroot`, `EXPOSE 8080`, `ENTRYPOINT ["/install-pings"]`. No volume: the data is in PostgreSQL (`PINGS_DATABASE_URL`), the container keeps nothing on disk.

   2026-12-04: PostgreSQL instead of SQLite (see spec `2026-12-04-01`), so no `/data` volume and no `PINGS_DB_PATH`.

2. **`.github/workflows/image.yml`**: on a push to `main` and on a `v*` tag, build `linux/amd64` and `linux/arm64` and push to `ghcr.io/fclairamb/install-pings`. Tags: `main` and the short commit SHA on `main`, the version and `latest` on a tag. Uses `GITHUB_TOKEN` with `packages: write`, no other secret.

3. **`.dockerignore`**: `.git`, `specs`.

4. **README**, a "Run it" section: a `docker run` example with the required variables, and a note that it runs as one replica (the per-minute rate limit is in memory) and that a rolling update briefly running two pods is acceptable.

## Tests

- CI builds the image on pull requests without pushing it (`push: false`), so a broken `Dockerfile` fails the PR.
- Manual check, written in the PR description with its output: `docker run` the built image against a PostgreSQL, `curl -i localhost:8080/healthz` answers 200, a `POST /v1/solidping/pings` answers 204, and `docker inspect --format '{{.Config.User}}'` shows a non-root user.
