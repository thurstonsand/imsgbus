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

## Code style

- Pass imsg the parameters it documents and nothing else: it rejects unknown ones.
- A message GUID imsgbus creates is an uppercase UUID, as Messages writes them, passed to `send.tracked` as `attempt_id`. A text from Beeper stays pending under it as its transaction until the watch feed brings back Messages' row for it, matched by GUID or, when Messages saved it under a GUID of its own, by chat and text.

## Changelog

A user-facing change adds its entry under `## [Unreleased]` in `CHANGELOG.md`. Released sections are `## [X.Y.Z] - YYYY-MM-DD`, newest first; `mise run lint:changelog` enforces the format and that the latest release is `main.go`'s `Version`.

Versions follow semantic versioning: a release with any new feature (an `Added` entry), a raised Node, OS, or other non-Pi floor, or anything breaking is at least minor, and breaking is major from 1.0 on. Users are assumed to run the latest Pi, so a raised Pi floor with no user-facing change is a patch. Patch also covers fixes and dependency updates.
