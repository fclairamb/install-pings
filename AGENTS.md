# AGENTS.md

Agent instructions for every coding agent. `CLAUDE.md` is a one-line `@AGENTS.md` stub. Edit `AGENTS.md`, never the stub.

## What this is

A Go server that receives anonymous usage pings (`POST /v1/{project}/pings`) and serves the latest ping per install and aggregated statistics. No UI. See `README.md`.

## Rules

- YAGNI. Standard library first (`net/http`, `database/sql`, `log/slog`). A new dependency needs a reason written in the PR.
- The server never interprets a payload beyond its envelope (`schemaVersion`, `installUid`, `date`). Statistics work on whatever fields are present. Never add a field-specific code path.
- Never store or log a raw IP address, and never log a payload.
- REST conventions are SolidPing's: camelCase JSON, lists wrapped in `{ "data": [...] }`, errors as `{ "title", "code", "detail" }` with codes `VALIDATION_ERROR`, `NOT_FOUND`, `UNAUTHORIZED`, `RATE_LIMITED`, `INTERNAL_ERROR`.
- This repository is public. Never name a real company, user or org: use `acme`. No secret in a tracked file.
- Before any push: `golangci-lint run ./...` and `go test ./...`, both green. Fix findings in code, never by relaxing the lint config.
- Never commit on `main`. Use a `feat/`, `fix/` or `chore/` branch and a PR.

## Specs

- Active: `specs/todos/`. Done: `specs/done/YYYY/MM/`. Move with `git mv`.
- Filename: `YYYY-MM-DD-NN-title.md`, `NN` unique per day.
- Never delete the `specs/todos/` directory itself.
