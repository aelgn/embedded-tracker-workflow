# Usage

## Web UI

`et serve` includes a built-in web UI at `/` (on the host: <http://localhost:3700/>). It opens on the **Overview**, showing issues across every project as cards ordered by project and issue number. You can filter by status or label, search by text, and sort by issue number or timestamp (recently updated, newest, or oldest; comments count as updates). Click a card to open the issue in a modal over the Overview to read comments, change status or labels, or post a comment. **Edit** switches the title and description to raw markdown fields (`Save` or `Ctrl+Enter` saves changes; `Cancel` or `Esc` discards them). Background polling skips edits in progress, and saving overwrites concurrent external edits just like `et i set`. **Copy** places `# Title` and the description onto the clipboard as markdown. Closing the modal, pressing `Esc`, clicking outside, or using browser Back returns to the Overview in its previous state. Selecting a project from the dropdown (or choosing "All projects" / clicking "et" to return) switches to the project's list view with the selected issue open beside it and enables creating issues; direct hash links (`#/KEY-N`) open the issue there too.

When agent sessions report to the tracker (see [Session reporting](install.md#session-reporting)), a collapsible pane at the bottom displays active sessions as tiles (collapse state persists in browser storage): each tile shows the session's state (`working`, `waiting on you`, `idle`, or `quiet`), active issue, last tool, directory and host, and time since last event. Sessions waiting on user input sort first, and issues currently worked on display the session's state badge. The session pane lists sessions across all projects regardless of the active filter and is strictly read-only.

The `cards` / `list` / `stats` toggle switches views between card grid, split list, and **Stats**. Stats summarizes the selected project—or all projects on the Overview—filtered by the active label: open and in-progress counts, a 13-week bar chart of opened vs. finished issues, median and 90th-percentile **lead time** and **cycle time** for issues finished in that window, and the oldest unfinished issues. Pruned issues are excluded, so the default 90-day prune window can undercount older weeks; legacy issues without recorded finish timestamps fall back to their last-updated time and omit cycle time. Layout and sort preferences are saved separately for the Overview and project views.

Use **New project** to create a project. A project's **Settings** panel lets you edit its glossary mode, ADR mode, and notes (see [Glossary, ADRs and notes](#glossary-adrs-and-notes)), and manage its ADRs (view, update status, or create—prompting first if ADR mode is `repo` or `off`). **Delete project** at the bottom of Settings removes the project along with its issues, comments, and ADRs after typing its key to confirm; children in other projects that pointed to an epic in a deleted epic project remain intact with their epic cleared. Issue descriptions, comments, and ADRs render markdown (headings, lists, quotes, code, emphasis, links, and auto-linked refs such as `ET-12`), escape raw HTML as text, and show plain-text previews on cards. While the tab is visible, the UI polls every 5 seconds so CLI, agent, or multi-tab updates appear automatically, alongside the server version indicator (and an update link when a newer version is available) next to "et" (matching `et version`). The UI lives in `internal/server/ui/` as a zero-build-step single page embedded into the binary and talks exclusively to the [HTTP JSON API](server.md#http-api-curl-cheat-sheet).

## CLI

`p`, `i`, and `c` are aliases for `project`, `issue`, and `comment`, and most flags have single-letter shortcuts (`et help` lists every command; `et COMMAND -h`, such as `et issue ls -h`, prints command help).

```sh
et p add ET "Embedded Tracker" -d "the tracker itself"
et p ls
et p set ET --glossary repo --adrs et --notes -   # Doc settings; --notes - reads stdin
et i add ET "Fix login" -b "details..." -l auth,ui   # -b - reads body from stdin
et i ls ET                                     # open, in_progress, and review
et i ls ET -a | -s done -q login | -l auth
et i ls                                        # Every project: open, in_progress, and review
et i show ET-1
et i start ET-1        # Also: review, done, close, reopen (each accepts multiple refs)
et i claim ET-1 --as claude --ttl 2h               # Acquires/renews a lease; --renew requires a live lease
et i release ET-1 --as claude                      # Drops lease and sets open (--force overrides another owner)
et i done ET-1 ET-2 --commit HEAD --where "x.go"   # Comments "fixed in <hash> <subject>" and sets where:
et i set ET-1 -t "New title" -s open
et i set ET-1 -l auth                          # Replaces labels; -l "" clears all labels
et i set ET-1 --agents -                       # Agent-only notes; hidden in web UI, preserves updated_at
et i add EPIC "Offline mode"                   # An epic inside the EPIC epic project
et i set ET-1 --epic EPIC-1                    # Links ET-1 as a child; --epic "" unlinks
et i ls --epic EPIC-1                          # Lists children across every project
et i add ET "Auth rework" --kind epic          # An epic scoped within ET only
et i set ET-3 --kind normal                    # Converts back to normal once it has no children
et p add ROAD "Roadmap" --kind epic            # Create another epic project
et i prune ET -n                               # Dry-run prune of done/closed issues untouched for 90 days
et i prune --days 30                           # Prune across all projects; newest issue per project is kept
et c ET-1 "picked this up"                     # Author from -a, $TRACKER_AUTHOR, or $USER
et adr add ET "Use SQLite" -b -                # Creates ET-ADR-1; -s sets status
et adr ls ET                                   # Accepted ADRs by default; -a for all, -q to search
et adr show ET-ADR-1
et adr set ET-ADR-1 -s superseded -b -         # Name the replacement ADR in the body
```

When `KEY` is omitted inside a git repository, `et` resolves the project named after that repository (from the main checkout or any linked worktree). Inside a tracked repo, `et i ls`, `et i add "Title"`, `et i prune`, `et adr ls`, `et adr add "Title"`, and `et p show` target its project automatically; inside an untracked repo, they fail and print the project name to pass to `et p add`. Outside a git repository, `et i ls` and `et i prune` operate across all projects, as does `et i ls --epic` anywhere.

Pass `-j`/`--json` to any client command to emit the raw JSON response. `--url` overrides `TRACKER_URL`; when neither is set, the CLI auto-detects the server (see [Reaching it from a sandboxed container](install.md#reaching-it-from-a-sandboxed-container)). Errors write to stderr and exit non-zero.

### What's installed

`et status` inspects each installed component and checks whether its version matches the running `et` binary: the systemd service (units, socket, and `PREFIX/bin/et`), whether the sandbox launcher forwards the socket (via `sandbox config --show`), the live server (via `/healthz`, including any available upstream update), and each detected agent's plugin or skills (manifest version and bundled `et`) plus Claude Code's `~/.claude/CLAUDE.md` and Codex's `~/.codex/AGENTS.md` blocks. Querying the server may socket-activate a stopped service without restarting an already running one; otherwise `et status` is read-only. Re-run `et install` to update any stale components.

```sh
et status
```

### Projects and commits

Maintain one project per git repository, named after its `origin` remote rather than the checkout directory name (see [ADR 0004](adr/0004-one-project-per-repo-named-after-origin.md)).

The tracker does not automatically parse git commits—there are no git hooks or per-repository setup, and issue refs never appear in commit messages (see [ADR 0005](adr/0005-issues-record-their-commits.md)). To record a commit on finished issues, pass `--commit` when closing them, which posts `fixed in <hash> <subject>` (resolved in the current git directory) as a comment on each issue; `--where` updates the `where:` line in each issue's agents field:

```sh
et i done ET-12 ET-13 --commit HEAD --where "internal/cli/issue.go"
```

### Labels and epics

A **label** is a lightweight tag grouping related issues within one project (`-l`), such as work on a single feature branch. An **epic** is an issue that groups child issues and tracks their completion progress for efforts with a defined done-when. Epics are standard issues in one of two forms (see [ADR 0007](adr/0007-epics-are-issues-in-an-epic-project.md)):

- **Single-project epic**: mark an issue in a normal project with kind `epic` (`et i add KEY "Title" --kind epic` or `et i set REF --kind epic`). Its children must belong to the same project.
- **Cross-project epic**: create an issue in an **epic project** (a repository-less project of kind `epic` whose issues are all epics; `EPIC` / "Epics" is created by default). Its children may belong to any normal project.

Common rules:

- Link a normal issue to an epic with `--epic REF` on `et i add` or `et i set` (`--epic ""` unlinks). An issue belongs to at most one epic, and epics cannot be children of another epic.
- `et i set REF --kind epic` is rejected if `REF` currently has an epic (clear it first or pass `--epic ""` in the same call). `--kind normal` is rejected for an epic that still has children, or for any issue inside an epic project.
- `et i show REF` displays `kind: epic`, `done/total` progress, and all children (excluding `closed` children from `total` and reporting them separately). Epics appear in standard issue listings; `et i ls` adds a `PROGRESS` column when epics are present, and a child's `et i show` displays its epic.
- Completing or closing an epic does not alter its children's statuses. Pruning skips epics with unfinished children and skips children whose epic is still unfinished.
- `et p set KEY --kind normal` is rejected while any issue still references an epic in that project.

The web UI renders epic progress and child lists (with status filters to hide closed items), provides an Epic selector on issues, and exposes project kind in Settings.

### Glossary, ADRs and notes

Each project tracks where its domain documentation lives so skills know whether to write inside the repository:

- `glossary`: `repo` (`GLOSSARY.md` at repository root) or `off`.
- `adrs`: `et` (stored in the tracker), `repo` (`docs/adr/NNNN-slug.md`), or `off`.
- `notes`: free-text project conventions read by skills.

Both `glossary` and `adrs` start unset (`""`): skills check for existing `GLOSSARY.md` or `docs/adr/` files to default to `repo`, or ask once and store the choice. View settings with `et p show`, and unset a mode with `et p set ET --adrs ""`.

When `adrs` is `et`, decision records live in the tracker as `KEY-ADR-N` (`et adr`). Valid statuses are `accepted` (default), `superseded`, and `deprecated`; when superseding an ADR, set its status to `superseded` and name its replacement in the body. Neither `et adr` nor the HTTP API enforces the `adrs` mode, so check `et p show` before filing an ADR.
