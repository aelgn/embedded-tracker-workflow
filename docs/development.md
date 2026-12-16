# Development

## Build

```sh
mise trust              # Trust mise.toml (once per clone)
mise install            # Install Go and just versions pinned in mise.toml (activate mise first; see README)
just                    # List available recipes
just build              # Build ./et
just lint               # Run gofmt check, go vet, and staticcheck (pinned in go.mod)
just test               # Run go test -race ./...
just install            # Install ~/.local/bin/et only (override with PREFIX=...)
just setup              # Run `et install`: binary + service + sandbox socket + agent skills
just run                # Run a dev server against a throwaway DB
```

Building `et` requires no cgo (`CGO_ENABLED=0`); SQLite uses the pure-Go `modernc.org/sqlite` driver. `just test` enables `CGO_ENABLED=1` solely for Go's race detector (`-race`), which requires a C compiler (`gcc` or `clang`). CI (`.github/workflows/ci.yml`) runs format, vet, staticcheck, race-enabled tests, and a static `CGO_ENABLED=0` build.

## Layout

```
cmd/et/              Binary entry point
internal/store/      SQLite schema, migrations (PRAGMA user_version), CRUD operations
internal/server/     HTTP handlers, IP allowlist, host/cross-origin guards, request logging
  ui/                Embedded single-page web UI (index.html, app.js, style.css)
internal/sessions/   In-memory registry of agent sessions reported via `et __hook`
internal/client/     Typed HTTP client
internal/cli/        CLI subcommands, systemd/launchd/sandbox/skill setup, shell completion
  skill/NAME/        Agent skill templates; each FILE.tmpl installs as PLUGIN/skills/NAME/FILE
  plugin/AGENT/      Per-agent plugin manifests and hooks (claude, antigravity, codex)
  completion/        Bash, zsh, and fish completion templates
justfile             Build, install, and service management recipes
CLAUDE.md            Repository invariants for contributors and agents
GLOSSARY.md          Canonical domain terms (project, ref, lane, batch, ...)
docs/*.md            User manual (beyond Getting Started)
docs/adr/            Architecture Decision Records explaining key design trade-offs
```

[README.md](../README.md) and `docs/*.md` make up the user manual. `CLAUDE.md`, `GLOSSARY.md`, and `docs/adr/` document repository conventions and architectural decisions—read them before making changes.
