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

Run Go only through mise, which sets `GOFLAGS` to compile SQLite's FTS5: a plain `go build` succeeds without it, and the search index then fails to open.

## Code style

- Pass imsg the parameters it documents and nothing else: it rejects unknown ones.
