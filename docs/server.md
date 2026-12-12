# Server and API

## Run the server

```sh
et serve       # Listens on TCP 0.0.0.0:3700 + unix socket; DB at ~/.local/share/embedded-tracker/tracker.db
```

| Flag | Env | Default |
|---|---|---|
| `--addr` | `TRACKER_ADDR` | `0.0.0.0:3700` (`""` disables TCP) |
| `--socket` | `TRACKER_SOCKET` | `$XDG_RUNTIME_DIR/embedded-tracker/tracker.sock`, else `/tmp/embedded-tracker-<uid>/tracker.sock`; on macOS `$XDG_STATE_HOME` (else `~/.local/state`)`/embedded-tracker/tracker.sock` (`""` disables) |
| `--db` | `TRACKER_DB` | `$XDG_DATA_HOME/embedded-tracker/tracker.db` |
| `--allow` | `TRACKER_ALLOW` | none (appends to the built-in allowlist below) |
| `--host` | `TRACKER_HOSTS` | none (appends trusted `Host` names; see below) |
| `--prune-days` | `TRACKER_PRUNE_DAYS` | `90` (`0` disables automatic pruning) |
| `--update-check` | `TRACKER_UPDATE_CHECK` | `24h` (`0` disables periodic GitHub update checks) |

At startup and once every 24 hours, the server prunes `done` and `closed` issues whose last update is older than `--prune-days` days (along with their comments), logging each deletion. Adding a comment counts as an update. A project's highest-numbered issue is always preserved so refs are never reused, and ADRs are never pruned. `et i prune` triggers the same cleanup on demand (`-n` for dry run). Pass `--prune-days` to `et install` to configure the installed service.

When `--update-check` is non-zero, the server checks GitHub (`bysse/embedded-tracker-workflow`) at startup and on that interval for a newer release (falling back to the latest commit on `main` if no releases are published). Update availability is exposed in `/healthz` (`update`), shown as a link in the web UI header, and printed by `et version` and `et status`. Pass `--update-check` to `et install` to configure the installed service.

The server uses no secrets or auth tokens. Instead, the TCP listener responds only to clients whose source IP matches the allowlist and returns `403` to all others. Built-in allowed ranges:

- `127.0.0.0/8`, `::1`: local host loopback
- `172.16.0.0/12`: Docker bridge networks
- `192.168.65.0/24`: Docker Desktop

Use `--allow 10.0.0.0/8,192.168.1.20` to add networks, or `--allow all` to disable IP filtering.

The IP allowlist does not apply to the unix socket, where filesystem permissions govern access. The socket file is created with mode `0666` (matching the openness of local TCP access); restrict its parent directory if tighter permissions are needed. On startup, the server removes stale sockets left by a crash, but refuses to start if another server is actively listening on the socket.

Because local browsers can reach the TCP port, two browser-origin protections guard TCP requests (neither applies to the unix socket):

- **`Host` header validation**: allows IP literals, `localhost` (and `*.localhost`), `host.docker.internal`, and the machine's hostname to prevent DNS rebinding. Add extra trusted hostnames via `--host tracker.lan,devbox.example.com` (or `TRACKER_HOSTS`); matching is exact, case-insensitive, ignores ports, and supports no wildcards. Only add hostnames whose DNS you control.
- **Cross-site write protection**: browser-initiated mutations from another origin (checked via `Sec-Fetch-Site`, falling back to `Origin`) receive `403` to prevent cross-site form posts. `curl` and the `et` CLI omit these headers and are unaffected.

## HTTP API (curl cheat sheet)

```sh
T=${TRACKER_URL:-http://127.0.0.1:3700}
# Or over the unix socket: curl --unix-socket /path/to/tracker.sock http://x/projects

curl $T/healthz                                          # {"status":"ok","version":"89f34d8 (2026-11-26)","update":{...}}
curl $T/projects
curl $T/projects -d '{"key":"ET","name":"Embedded Tracker","description":""}'
curl $T/projects/ET
curl -X PATCH $T/projects/ET -d '{"description":"new"}'
curl -X PATCH $T/projects/ET -d '{"glossary":"repo","adrs":"et","notes":"..."}'   # "" unsets a mode
curl -X DELETE $T/projects/ET                             # 409 if project has issues or ADRs
curl -X DELETE "$T/projects/ET?force=1"                   # Deletes project with all issues and ADRs

curl "$T/projects/ET/issues?status=open,in_progress&q=login&label=auth"
curl $T/projects/ET/labels                                # Labels in use for ET
curl "$T/issues?status=open"                              # Across every project
curl $T/labels                                            # Labels in use across every project
curl "$T/projects/ET/stats?label=ui&weeks=13"            # Counts, weekly histogram, lead/cycle time
curl $T/stats                                             # Same across every project (weeks: 1-52, default 13)
curl $T/projects/ET/issues -d '{"title":"Fix login","body":"...","labels":["auth"]}'
curl $T/projects -d '{"key":"ROAD","name":"Roadmap","kind":"epic"}'   # kind: normal (default) or epic
curl $T/projects/ET/issues -d '{"title":"Docs","epic":"EPIC-1"}'      # Child of EPIC-1
curl $T/projects/ET/issues -d '{"title":"Search","kind":"epic"}'      # kind: normal (default) or epic
curl -X PATCH $T/issues/ET-2 -d '{"epic":"ET-5"}'         # Child of ET-5 (an epic in ET)
curl -X PATCH $T/issues/ET-1 -d '{"epic":""}'             # Unlink from epic
curl "$T/issues?epic=EPIC-1"                              # Epic's children across every project
curl $T/issues/ET-1                                      # Includes comments
curl -X PATCH $T/issues/ET-1 -d '{"status":"in_progress"}'
curl -X PATCH $T/issues/ET-1 -d '{"labels":["auth","ui"]}'      # Replaces labels
curl $T/projects/ET/issues/prune -d '{"days":90,"dry_run":true}'  # Preview prunable finished issues
curl $T/issues/prune -d '{"days":90}'                     # Prune across every project

curl "$T/projects/ET/adrs?status=accepted&q=sqlite"       # All statuses when omitted
curl $T/projects/ET/adrs -d '{"title":"Use SQLite","body":"...","status":""}'   # "" = accepted
curl $T/adrs/ET-ADR-1
curl -X PATCH $T/adrs/ET-ADR-1 -d '{"status":"superseded"}'

curl $T/issues/ET-1/comments
curl "$T/issues/ET-1/comments?author=agent" --data-binary 'plain text works'
curl $T/issues/ET-1/comments -H 'Content-Type: application/json' -d '{"author":"agent","body":"json works too"}'
```

Sessions (see [Session reporting](install.md#session-reporting)) are stored only in memory:

```sh
curl $T/sessions                                          # Active sessions (?project=ET filters to one project)
curl $T/sessions/events -d '{"session_id":"s1","event":"Stop","repo":"embedded-tracker"}'   # Payload sent by et __hook
```

Each issue carries `kind` (`normal` or `epic`): an issue counts as an epic if its own `kind` is `epic` or if it belongs to an epic project. Child issues carry `epic` (their epic's ref). Epics carry `progress` (`{"done":1,"total":3,"closed":0}`, excluding `closed` children from `total`), and `GET /issues/REF` includes `children` (`ref`, `status`, `title`).

`400` is returned for: an unknown `kind`; `"kind":"normal"` inside an epic project; an `epic` ref that is not an epic or is a normal-project epic in a different project; or setting `epic` on an epic. `409` is returned for: switching a project that has linked children to `"kind":"normal"`; promoting a child to `"kind":"epic"` without clearing `epic` in the same request; or changing an epic with children to `"kind":"normal"`.

Error responses have the form `{"error": "..."}` with status `400` (invalid input), `403` (IP, `Host`, or cross-origin browser check rejected), `404` (not found), or `409` (conflict). Unknown JSON fields are rejected.
