# Install

```sh
go build -o et ./cmd/et && ./et install     # or: just setup
```

`et install` configures everything directly from the binary and is safe to run repeatedly. It provides two sub-targets, and running without a target installs both:

- **`et install service`** copies `et` to `~/.local/bin/et` (`--prefix` overrides the prefix) and sets up a **socket-activated systemd user service**: `embedded-tracker.socket` owns the unix socket (and TCP port) and activates `embedded-tracker.service` on demand. Because systemd holds the socket, restarting or upgrading the server preserves the socket so running sandboxes with it mounted keep their connection. It accepts the same `--addr`, `--socket`, `--db`, `--allow`, `--host`, and `--prune-days` flags as [`et serve`](server.md#run-the-server) (`--addr ""` configures a socket-only server), and enables user lingering so the service persists across logouts. On macOS it instead writes a launchd agent, `~/Library/LaunchAgents/com.github.bysse.embedded-tracker.plist`, that runs `et serve` at login and restarts it if it fails, logging to `~/Library/Logs/embedded-tracker.log` (moved to `.log.1` past 10 MB when the service is next started); there is no socket activation, so each restart recreates the socket, which Docker Desktop's socket forwarding tolerates (see [ADR 0009](adr/0009-launchd-agent-on-macos.md)). The agent runs only while you are logged in. If `sandbox` is on `PATH`, it also runs `sandbox config --add-socket` so new sandbox sessions mount the socket at `/run/sandbox/embedded-tracker.sock` with `TRACKER_SOCKET` pointing to it.
- **`et install agents`** installs the skills, instructions, and (where supported) session hooks for each detected agent: [Claude Code](#claude-code) when `~/.claude` exists or `claude` is on `PATH`, [Antigravity](#antigravity) when `~/.gemini` exists or `agy` is on `PATH`, and [Codex](#codex) when `~/.codex` exists or `codex` is on `PATH`.

The install prefix, service flags, and `--sandbox-bin` are saved in `~/.config/embedded-tracker/install.json`, so subsequent runs modify only the flags you explicitly pass. Whichever target you install, `et` also refreshes the other target if already installed, keeping binaries and plugins aligned after a rebuild (`et install` or `just update`).

Builds identify themselves by git commit hash and commit date (for example, `89f34d8 (2026-11-26)`, plus `-dirty` when uncommitted changes exist); there are no numbered releases. Plugin manifests embed this as a Go pseudo-version semver string so agent plugin lists display which build is active.

```sh
et version                      # Print this binary's version and the running server's version
et service status               # Also: start, stop, restart, logs
et uninstall [service|agents]   # Keeps the binary, database, and saved settings
just update                     # Rebuild and refresh everything installed (socket stays up)
```

On WSL2, enable systemd before installing the service: add `[boot]` / `systemd=true` to `/etc/wsl.conf`, then run `wsl --shutdown`. On macOS, `et service stop` unloads the agent (it starts again at the next login or with `et service start`) and `et service logs` follows the log file.

## Claude Code

All Claude Code assets live inside a single plugin directory, `~/.claude/skills/et`. Claude Code loads plugins from that location in place as `et@skills-dir` without needing a marketplace or extra settings, and sandboxes inherit it automatically via the read-only mount of `~/.claude/skills` (see [ADR 0008](adr/0008-self-contained-agent-plugins.md)). The directory contains the skills (invoked as `/et:NAME`), the [session reporting](#session-reporting) hooks, and a static `bin/et` binary invoked by the skills. Any legacy loose `et-*` skills or older `et-session` plugin are cleaned up during installation.

- `et` teaches agents the tracker commands and workflow. It reads the project's glossary mode, ADR mode, and notes, resolving unset modes from an existing `GLOSSARY.md` or `docs/adr/` directory or asking the user once. It organizes work via labels (loose tags) and epics (efforts with a done-when whose progress is tracked within or across projects). Issue refs never appear in commits, PRs, or code: finishing an issue records the commit hash as a comment on the issue instead (see [ADR 0005](adr/0005-issues-record-their-commits.md)). It defines standard issue structure (title rules and body sections), alongside `writing-issues.md` for filing procedures and `writing-adrs.md` for ADRs and glossary entries.
- `/et:dispatch [label|epic ref]` partitions open issues (all, one label's, or an epic's children in the current repository—whether the epic is of kind `epic` in this project or in an epic project) into batches of subagents operating on non-overlapping files, each in its own git worktree; epics themselves are never dispatched, only their children. A reviewer subagent verifies each branch against its issue, repository conventions, and ADRs (small diffs are reviewed directly), and finished branches are merged into the home branch. Implementers use medium effort and reviewers use low effort; the coordinator reads project docs once and passes each subagent a tailored digest for its files.
- `/et:grill <topic>` interviews the user to settle design decisions, asking at most four questions per round via Claude Code's question picker, then files approved work as issues while updating the glossary and ADRs. If a label is given, it applies to every filed issue (`/et:cleanup` accepts a label too). When presenting two or more issues not already linked to an epic, it asks whether to create an epic in the project for them and links them as its children.
- `/et:cleanup [paths or git range]` reviews a bounded scope (defaulting to changes on the current branch) for behavior-preserving refactors using low-effort reviewer subagents, then files the items you select.
- `/et:groom [KEY] [label]` inspects open issues: a script pre-filters them from git history (commit hashes in comments, historical commits mentioning the ref, and modifications to files named in the issue since creation or last grooming), low-effort subagents verify only issues whose referenced code changed, and after confirmation fixed issues are closed while each remaining checked issue records `groomed: <commit>` in its agents field so later runs skip unchanged code.

Alongside the plugin, a short marked block is added to `~/.claude/CLAUDE.md` (because plugins cannot register always-on instructions) telling Claude *when* to use the tracker—check or create an issue before non-trivial work, keep status current, file follow-ups—and to keep refs out of commits, PRs, and code since the tracker is local. The skill supplies *how*. Re-running updates the block in place, and uninstalling removes it.

On macOS, it also adds the tracker's socket to `sandbox.network.allowUnixSockets` in `~/.claude/settings.json`. With [Claude Code's sandbox](#claude-codes-sandbox) on, Bash commands cannot otherwise connect to the tracker. See that section for details.

## Antigravity

The Antigravity plugin installs to `~/.gemini/config/plugins/et`, where the Antigravity app, IDE, and `agy` CLI discover it. It bundles:

- The same skills listed above, invoked without the `et:` prefix (for example `/grill`), adapted for Antigravity tools (`ask_question`, subagents, and model tiers). `/dispatch` manages implementer worktrees directly under `.worktrees/`, adding `.worktrees/` to `.git/info/exclude`.
- Always-on tracker rules in `rules/AGENTS.md`.
- Its own static copy of `bin/et` invoked by the skills.
- Hooks for [session reporting](#session-reporting). Antigravity hooks run synchronously, so an unreachable tracker delays each hook by up to one second, and hooks must output JSON—`et __hook antigravity` prints `{}` so it never alters behavior. Because Antigravity has no `PreToolUse` hook (which would have to gate every tool call), a session waiting on user input appears as working. There is also no session-end hook and subagents appear as separate conversations, so idle Antigravity sessions expire after 30 minutes and reappear on their next prompt.

Disable with `agy plugin disable et` or remove with `et uninstall agents`. Validate the installed plugin with `agy plugin validate --strict ~/.gemini/config/plugins/et`.

## Codex

Codex discovers user skills directly under `~/.codex/skills/` and loads global instructions from `~/.codex/AGENTS.md`. `et install agents` installs:

- The same five skills (`et`, `grill`, `cleanup`, `groom`, `dispatch`) directly under `~/.codex/skills/<name>/`, invoked with a `$` prefix (for example `$grill`, `$dispatch`). Reinstalling and uninstalling touch only those five directories so any unrelated user skills in `~/.codex/skills/` are preserved.
- A static copy of `bin/et` at `~/.codex/skills/et/bin/et` and an ownership manifest at `~/.codex/skills/et/plugin.json` (used by `et status` and `et uninstall agents` to verify ownership).
- The marked `<!-- et:begin --> ... <!-- et:end -->` instructions block in `~/.codex/AGENTS.md` (updated in place on reinstall and removed cleanly on `et uninstall agents`).

Codex does not currently have one-way session reporting hooks wired—only skills and `AGENTS.md` instructions are installed—so Codex sessions do not appear in the web UI's session list. `$dispatch` manages implementer worktrees under `.worktrees/` (excluded in `.git/info/exclude`), and `$grill` uses `request_user_input` when available or plain-text questions otherwise.

## Shell completion

```sh
source <(et completion bash)     # in ~/.bashrc
source <(et completion zsh)      # in ~/.zshrc, after compinit
et completion fish | source      # in ~/.config/fish/config.fish
```

Completion covers subcommands, flags, and statuses, as well as live project keys and open issue refs with titles fetched from the server (such as `et i show ET-<TAB>`).

## Session reporting

Plugin hooks let the web UI display active agent sessions, their current activity, and the issue they are working on. Sandboxes sharing the skills directory inherit session reporting automatically.

Hooks invoke `et __hook` on session start and end, user prompts, before and after tool calls, notifications, and turn stops. Each report sends only:

- The session ID and hook event name
- The repository name (resolved the same way as the `et` skill) and the working directory basename
- The hostname
- The tool name and notification type
- Issue refs passed to `et i start|reopen|review|done|close` or `et c` / `et comment`

A session tracks a single active issue: the last ref passed to `start` or `reopen`, or the ref passed to `comment`. Calling `review`, `done`, or `close` on that ref clears it from the session. The web UI displays an issue badge on a session only while that issue remains active (`open`, `in_progress`, or `review`), even if a finishing hook was missed.

Prompts, tool arguments, tool outputs, and conversation transcripts are never transmitted. The [Antigravity plugin](#antigravity) sends the same metadata using its conversation ID as the session ID.

Reporting is strictly one-way. `et __hook` produces no output (for Claude Code) and always exits `0`, so the tracker cannot block, steer, or inject context into a session. Sessions are held in memory only: restarting the server clears them until their next event arrives. A working session with no events for 15 minutes is marked quiet, and sessions silent for 6 hours are removed (30 minutes for idle Antigravity sessions). The web UI labels each session with its agent name.

To disable session reporting while keeping the skills, set `ET_SESSION_REPORT=off` (for instance in `~/.claude/settings.json` under `env`). Run `claude plugin disable et@skills-dir` to disable the entire plugin. Set `ET_HOOK_DEBUG=1` to log reporting failures.

## Reaching it from a sandboxed container

After running `et install service` with `sandbox` on `PATH`, containers work out of the box (`et status` reports whether the socket is registered). The sandbox launcher bind-mounts the socket and sets `TRACKER_SOCKET`, CLI auto-discovery picks it up, and the mounted plugin provides the static binary at `~/.claude/skills/et/bin/et`. The sandbox requires `share-skills` (enabled by default) to see `~/.claude/skills` and `share-claude-md` for the instructions block. Both mounts are read-only, so run `et install` on the host and running sandboxes pick up updates immediately. Updating restarts only the service, leaving the socket unit untouched unless `--addr` or `--socket` changed, so active sandboxes keep their connection. On macOS the restart recreates the socket, but Docker Desktop forwards a mounted socket by path, so running containers reconnect to the new server.

For other container setups, bind-mount the unix socket and set `TRACKER_URL=unix:///path` or `TRACKER_SOCKET`. Over **TCP**, no configuration is needed when `TRACKER_URL` is unset; the CLI probes endpoints in order and uses the first whose `/healthz` responds:

1. The unix socket at `$TRACKER_SOCKET` or the default socket path, if present
2. `http://127.0.0.1:3700` on the host
3. `http://<default gateway>:3700` inside a container, read from `/proc/net/route` (for example `172.28.0.1`)
4. `http://host.docker.internal:3700` when started with `--add-host=host.docker.internal:host-gateway` or on Docker Desktop

With `curl`, query the default gateway directly: `curl http://$(ip route | awk '/default/{print $3}'):3700/healthz`.

## Claude Code's sandbox

Claude Code can run Bash in its own sandbox (Seatbelt on macOS, bubblewrap on Linux). The sandbox refuses unix socket connections and routes network traffic through a proxy, so by default `et` cannot reach the tracker from inside it. Session reporting is unaffected, because hooks run outside the sandbox.

On macOS, `et install agents` lists the socket in `sandbox.network.allowUnixSockets` in `~/.claude/settings.json`. It uses the saved `--socket` or else the default path. The file is edited in place, so other settings and their order are kept. Any older entry for a default et socket is replaced, so a moved socket leaves nothing stale. `et uninstall agents` removes the entry, along with any objects that removal leaves empty. `et status` reports whether the socket is allowed. If the file is not valid JSON, it is left alone and you get a warning.

On Linux, Claude Code's sandbox cannot allow a socket by path, so et writes nothing there. To use et from a sandboxed session on Linux, add it to `sandbox.excludedCommands` or turn the sandbox off for that session.

A `403 ... not in allowlist` response means the container's source IP falls outside the [built-in allowlist](server.md#run-the-server). The error includes the client IP; add its subnet with `--allow`.
