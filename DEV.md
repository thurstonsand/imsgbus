# DEV.md

## Setup

```sh
mise trust && mise bootstrap
```

## Commands

If `mise` is unavailable, inform the user. Always prefer these tasks over running anything directly.

```bash
mise run build          # Build binary to bin/imsgbus
mise run test           # Run unit tests
mise run lint           # Every lint:* check at once
mise run lint:go        # Or one: lint:versions, lint:go, lint:actions, lint:markdown, lint:changelog, lint:renovate
mise run fix            # Auto-fix lint and formatting issues
mise run imsgbus -- [ARGS]
mise run update-deps    # Upgrade Go modules + pinned tools, refresh lockfiles
mise run release-check  # Build snapshot release artifacts
mise run release X.Y.Z  # Release [Unreleased] as X.Y.Z: commit, tag, push
mise run clean          # Remove build artifacts
```

`GOFLAGS=-tags=goolm,sqlite_fts5` is set in `mise.toml`, so builds use mautrix's pure-Go olm instead of libolm and compile SQLite's FTS5 for the search index. Builds need cgo for mattn/go-sqlite3, which mxmain imports, so CI and releases run on macOS.

## Layout

- `main.go`: the mxmain host process. It runs the bridge when `network.matrix.enabled` is on and starts the search indexer and, when `network.mcp.enabled` is on, the MCP server once the bridge runs; with the bridge off it starts core and those itself, without Matrix.
- `internal/imsg`: the JSON-RPC client for one `imsg rpc` child, and typed wrappers for the methods imsgbus calls.
- `internal/chatdb`: read-only reads of Messages' chat.db for what imsg doesn't report: deliveries and reads, deleted chats, group changes, and every one-on-one chat, from which core gathers the chats of a person's conversation.
- `internal/contacts`: the contacts catalog, read from the AddressBook stores: names for handles, and handles for names.
- `internal/search`: the pluggable search `Backend` and its FTS5 implementation.
- `internal/core`: frontend-neutral service over imsg.
- `internal/mcp`: the MCP frontend: `resolve.go` turns names into chats and handles into names, `tools.go` holds the tools.
- `internal/matrix`: the bridgev2 network connector: `client.go` connects and watches, `convert.go` turns iMessages into Matrix events, `handlematrix.go` the reverse, and `backfill.go` pages through history.

## Code style

- Pass imsg the parameters it documents and nothing else: it rejects unknown ones.
- A message GUID imsgbus creates is an uppercase UUID, as Messages writes them, passed to `send.tracked` as `attempt_id`. A text from Beeper stays pending under it as its transaction until the watch feed brings back Messages' row for it, matched by GUID or, when Messages saved it under a GUID of its own, by chat and text.

## Changelog

A user-facing change adds its entry under `## [Unreleased]` in `CHANGELOG.md`. Released sections are `## [X.Y.Z] - YYYY-MM-DD`, newest first; `mise run lint:changelog` enforces the format and that the latest release is `main.go`'s `Version`.

Versions follow semantic versioning: a release with any new feature (an `Added` entry), a raised Node, OS, or other non-Pi floor, or anything breaking is at least minor, and breaking is major from 1.0 on. Users are assumed to run the latest Pi, so a raised Pi floor with no user-facing change is a patch. Patch also covers fixes and dependency updates.
