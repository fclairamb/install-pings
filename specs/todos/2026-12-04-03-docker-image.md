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

1. **`Dockerfile`**: multi-stage. Build with the Go version of `go.mod`, `CGO_ENABLED=0`, `-trimpath -ldflags "-s -w"`. Final stage `gcr.io/distroless/static-debian12:nonroot`, `EXPOSE 8080`, `ENTRYPOINT ["/install-pings"]`. The database path defaults to `/data/install-pings.db` in the image (`ENV PINGS_DB_PATH`), with `VOLUME /data` owned by the nonroot user.

2. **`.github/workflows/image.yml`**: on a push to `main` and on a `v*` tag, build `linux/amd64` and `linux/arm64` and push to `ghcr.io/fclairamb/install-pings`. Tags: `main` and the short commit SHA on `main`, the version and `latest` on a tag. Uses `GITHUB_TOKEN` with `packages: write`, no other secret.

3. **`.dockerignore`**: `.git`, `specs`, `*.db*`.

4. **README**, a "Run it" section: a `docker run` example with the required variables and a volume on `/data`, and a note that one replica only may use the SQLite file.

## Tests

- CI builds the image on pull requests without pushing it (`push: false`), so a broken `Dockerfile` fails the PR.
- Manual check, written in the PR description with its output: `docker run` the built image with a temporary volume, `curl -i localhost:8080/healthz` answers 200, a `POST /v1/solidping/pings` answers 204, and `docker inspect --format '{{.Config.User}}'` shows a non-root user.
