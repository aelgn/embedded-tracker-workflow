# embedded-tracker

An open-source AI agent workflow bundled with a lightweight local issue tracker in a single Go binary, `et`.

The skills and workflow are inspired by [mattpocock/skills](https://github.com/mattpocock/skills).

## Getting Started

### Prerequisites

Install [mise](https://mise.jdx.dev/) (`brew install mise` on macOS), or install Go 1.26+ and `just` directly. Then activate mise in your shell so the tools it installs are on `PATH`, and open a new terminal (for bash, use `~/.bashrc` and `mise activate bash`; see [mise activation](https://mise.jdx.dev/getting-started.html#activate-mise)):

```sh
echo 'eval "$(mise activate zsh)"' >> ~/.zshrc
```

From the repository, trust its `mise.toml` (mise ignores config files in a fresh clone until you do) and install the pinned toolchain:

```sh
mise trust
mise install
```

Without activation, `just` and `go` report "command not found"; run them through mise instead, for example `mise exec -- just setup`. If `et` isn't found after installing, add `~/.local/bin` to your `PATH`.

The background service runs under systemd on Linux (on WSL2, enable systemd first) and as a launchd agent on macOS (see [Install](docs/install.md)).

### Installation

Build and install the `et` binary, background service, and agent skills:

```sh
just install            # Install ~/.local/bin/et only (override with PREFIX=...)
just setup              # Run `et install`: binary + service + sandbox socket + agent skills
just update             # After rebuilding: update installed targets while keeping settings
```

`et install` detects and configures each supported agent it finds:

- **Claude Code**: installs the `et` plugin (skills, hooks, and bundled binary) and adds a short `et` section to `~/.claude/CLAUDE.md`; on macOS it also allows the tracker socket in Claude Code's sandbox.
- **Antigravity**: installs the `et` plugin into `~/.gemini/config/plugins/et` (see [Antigravity](docs/install.md#antigravity)).
- **Codex**: installs the skills and bundled binary into `~/.codex/skills/` and adds a short `et` section to `~/.codex/AGENTS.md` (skills and instructions only; no session hooks).

### Usage

Once the service is running, open the web UI at <http://localhost:3700>. Alongside projects and issues, the UI shows live agent sessions—what each session is working on and which issue it is attached to—reported read-only by the plugin hooks (see [Session reporting](docs/install.md#session-reporting)).

In Claude Code, drive your workflow with the installed skills (in Antigravity, omit the `et:` prefix; in Codex, use `$` instead of `/et:`, such as `$grill`):

* `/et:grill <topic> [label]` — Interview the user to settle open design decisions, record domain terms in `GLOSSARY.md` and architectural decisions as ADRs, and file approved work items as issues (optionally grouped under a new epic).
* `/et:cleanup [scope] [label]` — Review a bounded scope of code for behavior-preserving refactors and file issues for the selected improvements.
* `/et:groom [KEY] [label]` — Scan open issues against git history before reading source files to find and close already-fixed or obsolete issues.
* `/et:dispatch [label|epic ref]` — Dispatch open issues (all, by label, or an epic's children in the current repo; epics themselves are not dispatched) to subagents in isolated worktrees for implementation and review, then merge finished branches back into the home branch.

Working on multiple features concurrently in the same repository (for example, across worktrees in a monorepo)? Assign each effort its own **label** and pass it to the skills. A label is a loose grouping tag; when an effort has a clear done-when and you want progress tracking, use an **epic** (`et i set REF --epic KEY-N`). Within a single repository, create an epic-kind issue in that project (`et i add KEY "Title" --kind epic`); for cross-repository work, create an epic in the `EPIC` project (see [Labels and epics](docs/usage.md#labels-and-epics)).

## Documentation

- [Install](docs/install.md): what `et install` configures, shell completion, session reporting, and sandboxed containers
- [Usage](docs/usage.md): web UI, CLI commands, labels, epics, glossary, and ADR settings
- [Server and API](docs/server.md): server flags, access controls, and HTTP API reference
- [Development](docs/development.md): building, testing, and repository layout

## License

`embedded-tracker` is released under the [MIT License](LICENSE).
