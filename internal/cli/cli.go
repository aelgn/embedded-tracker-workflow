// Package cli implements the et command line interface.
package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/client"
)

const usage = `et - a tiny local issue tracker

Server:
  et serve [--addr 0.0.0.0:3700] [-s|--socket PATH] [-d|--db PATH] [--allow CIDR,...]
           [--host NAME,...] [--prune-days 90] [--update-check 24h]
    Serves on TCP and on a unix socket (default $XDG_RUNTIME_DIR/embedded-tracker/
    tracker.sock, else /tmp/embedded-tracker-<uid>/tracker.sock, or on macOS
    ~/.local/state/embedded-tracker/tracker.sock). Pass "" to disable either.
    The database defaults to $TRACKER_DB, else $XDG_DATA_HOME (else
    ~/.local/share)/embedded-tracker/tracker.db.
    Accepts loopback and Docker networks (172.16.0.0/12, 192.168.65.0/24) by
    default; --allow adds more ("all" disables filtering). Over TCP the Host
    header must be an IP, localhost, host.docker.internal or this machine's
    hostname; --host trusts more names. Under systemd socket activation it
    serves the sockets it's given and ignores --addr/--socket.
    At startup and daily it prunes done/closed issues not updated for
    --prune-days days (0 disables), like 'et issue prune'.
    Checks GitHub for newer releases on --update-check (0 disables) and
    reports availability via /healthz, the web UI, 'et version', and 'et status'.

Setup:
  et install [service|agents] [-p|--prefix ~/.local] [service flags] [--sandbox-bin sandbox]
    With no target, both; either also updates the other if it's installed.
    service: copies et to PREFIX/bin, installs or updates the
    socket-activated systemd user service (restarts keep the socket), or on
    macOS a launchd agent, and registers the socket with the sandbox
    launcher, if it's on PATH.
    agents (takes no flags): the skills, instructions and session hooks (where
    supported) for each agent found: Claude Code (~/.claude or claude on PATH),
    Antigravity (~/.gemini or agy on PATH), and Codex (~/.codex or codex on
    PATH, skills and AGENTS.md only), each with a copy of et. On macOS it
    also allows the socket in Claude Code's sandbox (~/.claude/settings.json).
    The prefix and service flags are saved in ~/.config/embedded-tracker/
    install.json; a re-run changes only the flags given. Service flags:
      [--addr 0.0.0.0:3700] [-s|--socket PATH] [-d|--db PATH]
      [--allow CIDR,...] [--host NAME,...] [--prune-days 90]
      [--update-check 24h]
  et uninstall [service|agents]
    Removes them (with no target, both). Keeps et in PREFIX/bin, the
    database and the saved settings.
  et service status|start|stop|restart|logs
  et status
    What is installed (the service, its socket, each agent's plugin and
    instructions), whether each copy of et matches this one, and whether
    the server answers. Asking the server its version can socket-activate a
    stopped service (it starts it, never restarts it); otherwise it only
    reads. 'et install' updates what is stale.
  et completion bash|zsh|fish                  shell completion script
  et version                                   this et's version, and the server's

` + clientUsage

// clientUsage documents the client commands; the agent skill embeds it.
const clientUsage = `A KEY left out means the project of the git repository you're in: the one
named after it (see 'et project ls'). Outside a repository, 'issue ls' and
'issue prune' then cover every project.

Projects (alias p):
  et project ls
  et project add KEY ["Name"] [-d|--description D] [--kind normal|epic]
  et project show [KEY]              (also prints the kind, glossary/adrs modes and notes)
  et project set KEY [-n|--name N] [-d|--description D]
                 [--glossary repo|off] [--adrs et|repo|off] [--notes NOTES] [--kind normal|epic]
                                     (--notes - reads stdin; "" unsets a mode)
                                     (an epic project's issues are epics; it can't go
                                     back to normal while any child points at them)
  et project rm KEY [-f|--force]     (only if it has no issues or ADRs;
                                     -f deletes them too)

Issues (alias i; referenced as KEY-N, e.g. ET-12):
  et issue ls [KEY] [-s|--status open,in_progress] [-q|--query TEXT] [-l|--label L] [--epic REF] [-a|--all]
                                     (--epic lists the epic's children, in any project;
                                     epics get a PROGRESS column: done/total)
  et issue add [KEY] "Title" [-b|--body BODY] [--agents TEXT] [-l|--label L,L] [--epic REF]
                 [--kind normal|epic]
                                     (-b - / --agents - read stdin)
  et issue show REF                  (an epic also prints its kind, progress and children,
                                     closed ones left out of the total; a child its epic)
  et issue set REF [-s|--status S] [-t|--title T] [-b|--body BODY] [--agents TEXT] [-l|--label L,L]
                 [--epic REF] [--kind normal|epic]
                                     (-l replaces the labels; "" clears them)
                                     (--epic links the issue to an epic: one in an epic
                                     project, or one of kind epic in the issue's own
                                     project; "" clears it)
                                     (--kind epic makes it an epic for issues of its own
                                     project; a child must also pass --epic "". An epic
                                     with children can't go back to normal)
                                     (--agents: notes for agents, hidden in the web UI;
                                     setting only it keeps the issue's updated time)
  et issue start|review|done|close|reopen REF...
  et issue review|done|close REF... [--commit REV] [--where TEXT] [-a|--author NAME]
                                     (--commit comments "fixed in <hash> <subject>" of
                                     git revision REV, resolved in the current directory,
                                     on each issue; --where replaces the agents field's
                                     where: line and keeps the others)
  et issue claim REF... --as NAME [--ttl 2h] [--renew]
                                     (acquires or renews a lease and sets in_progress;
                                     fails if another owner holds a live lease; --renew
                                     requires an existing live lease held by NAME)
  et issue release REF [--as NAME] [-f|--force] [-s|--status open]
                                     (drops the lease and sets status, default open;
                                     --force overrides another owner's live lease)
  et issue prune [KEY] [--days N] [-n|--dry-run]
                                     (deletes done/closed issues not updated for N days,
                                     default 90; never a project's highest-numbered issue)
  et comment REF "text" [-a|--author NAME]    (alias c; "-" reads text from stdin)

Statuses: open, in_progress, review, done, closed. 'issue ls' hides done/closed unless --all or --status.
'review' is work an agent finished that awaits the user's check.

ADRs (decision records; referenced as KEY-ADR-N, e.g. ET-ADR-3):
  et adr ls [KEY] [-q|--query TEXT] [-a|--all]
  et adr add [KEY] "Title" [-b|--body BODY] [-s|--status S]   (-b - reads stdin)
  et adr show KEY-ADR-N
  et adr set KEY-ADR-N [-s|--status S] [-t|--title T] [-b|--body BODY]

ADR statuses: accepted, superseded, deprecated. 'adr ls' shows only accepted unless --all.
To supersede an ADR, set it to superseded and name its replacement in the body.
et adr ignores the project's adrs mode: check 'et project show' before writing one.

Client flags (any command except serve):
  -u, --url URL   server URL, http://HOST:PORT or unix:///path/to/tracker.sock
                  (env TRACKER_URL). If unset, the first of the socket
                  ($TRACKER_SOCKET or the default path), 127.0.0.1:3700,
                  <default gateway>:3700 and host.docker.internal:3700
                  that answers is used.
  -j, --json      print raw API JSON instead of tables
`

// timeFormat is the local timestamp format printed by client commands.
const timeFormat = "2006-01-02 15:04"

type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	ctx            context.Context
}

// Run executes the CLI with standard I/O and returns the process exit code.
func Run(args []string) int {
	return run(args, os.Stdin, os.Stdout, os.Stderr)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Cancel ctx on the first interrupt/SIGTERM so pending requests or serve
	// shut down cleanly, then restore default signal handling so a second
	// signal aborts blocking reads (such as stdin).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)

	e := &env{stdin: stdin, stdout: stdout, stderr: stderr, ctx: ctx}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}

	var err error
	switch args[0] {
	case "serve":
		err = e.serve(args[1:])
	case "project", "projects", "p":
		err = e.project(args[1:])
	case "issue", "issues", "i":
		err = e.issue(args[1:])
	case "comment", "c":
		err = e.comment(args[1:])
	case "adr", "adrs":
		err = e.adr(args[1:])
	case "install":
		err = e.install(args[1:])
	case "uninstall":
		err = e.uninstall(args[1:])
	case "service":
		err = e.service(args[1:])
	case "completion":
		err = e.completion(args[1:])
	case "__complete":
		e.complete(args[1:])
		return 0
	case "__hook":
		e.hook(args[1:])
		return 0
	case "status":
		err = e.status(args[1:])
	case "version", "--version":
		err = e.version(args[1:])
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		err = usageErr("unknown command %q", args[0])
	}
	if err == nil {
		return 0
	}
	if cmd, ok := isHelpErr(err); ok {
		fmt.Fprint(stdout, helpFor(cmd))
		return 0
	}
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.Cause(ctx))) {
		fmt.Fprintln(stderr, "interrupted")
		return 130
	}
	fmt.Fprintln(stderr, "error:", err)
	var ue *usageError
	if errors.As(err, &ue) {
		fmt.Fprintf(stderr, "run '%s' for usage\n", usageHint(args))
		return 2
	}
	return 1
}

type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usageErr(format string, a ...any) error {
	return &usageError{fmt.Sprintf(format, a...)}
}

// clientFlags holds flags shared by all client subcommands.
type clientFlags struct {
	url  string
	json bool
}

func newFlagSet(name string, stderr io.Writer) (*flag.FlagSet, *clientFlags) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cf := &clientFlags{}
	bindFlags(fs, clientFlagSpecs(), map[string]any{
		"url":  &cf.url,
		"json": &cf.json,
	})
	return fs, cf
}

// clientFlagSpecs returns the flags shared by every client subcommand.
func clientFlagSpecs() []flagSpec {
	return []flagSpec{
		{long: "url", short: "u", value: true, def: os.Getenv("TRACKER_URL"), desc: "server URL", help: "server URL (default: auto-detect)"},
		{long: "json", short: "j", desc: "print raw API JSON", help: "print raw JSON"},
	}
}

// client returns a Client targeting --url or the auto-discovered server.
func (cf *clientFlags) client(ctx context.Context) (*client.Client, error) {
	if cf.url == "" {
		u, err := discoverURL(ctx, discoverTimeout)
		if err != nil {
			return nil, err
		}
		cf.url = u
	}
	return client.New(cf.url), nil
}

// parsing, if set, observes each FlagSet passed to parse so tests can verify
// registered flags against shell completion specs.
var parsing func(*flag.FlagSet)

// parse parses flags that may be interspersed with positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	if parsing != nil {
		parsing(fs)
	}
	out := fs.Output()
	fs.Usage = func() {}
	fs.SetOutput(io.Discard)
	defer fs.SetOutput(out)

	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, helpErr(fs.Name())
			}
			return nil, usageErr("%s: %v", fs.Name(), err)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		if rest[0] == "--" {
			return append(pos, rest[1:]...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// alias registers short as an alias for the already-defined flag long.
func alias(fs *flag.FlagSet, short, long string) {
	f := fs.Lookup(long)
	fs.Var(f.Value, short, f.Usage)
}

// flagValues stores values for flags registered via addFlags or bindFlags.
type flagValues struct {
	fs    *flag.FlagSet
	strs  map[string]*string
	bools map[string]*bool
}

// addFlags registers specs and their short aliases on fs.
func addFlags(fs *flag.FlagSet, specs []flagSpec) *flagValues {
	return bindFlags(fs, specs, nil)
}

// bindFlags registers specs on fs, binding any entries in vars (*string,
// *bool, or func(string) error) directly and storing the rest in flagValues.
func bindFlags(fs *flag.FlagSet, specs []flagSpec, vars map[string]any) *flagValues {
	for name := range vars {
		if !hasFlag(specs, name) {
			panic("flag --" + name + " is bound but has no flagSpec")
		}
	}
	v := &flagValues{
		fs:    fs,
		strs:  map[string]*string{},
		bools: map[string]*bool{},
	}
	for _, f := range specs {
		help := cmp.Or(f.help, f.desc)
		switch target := vars[f.long].(type) {
		case nil:
			if f.value {
				v.strs[f.long] = fs.String(f.long, f.def, help)
			} else {
				v.bools[f.long] = fs.Bool(f.long, false, help)
			}
		case *string:
			fs.StringVar(target, f.long, f.def, help)
		case *bool:
			fs.BoolVar(target, f.long, false, help)
		case func(string) error:
			fs.Func(f.long, help, target)
		default:
			panic(fmt.Sprintf("flag --%s: cannot bind to %T", f.long, target))
		}
		if f.short != "" {
			alias(fs, f.short, f.long)
		}
	}
	return v
}

// hasFlag reports whether specs contains a flag with long name.
func hasFlag(specs []flagSpec, name string) bool {
	return slices.ContainsFunc(specs, func(f flagSpec) bool { return f.long == name })
}

func (v *flagValues) str(name string) string {
	p, ok := v.strs[name]
	if !ok {
		panic("flag --" + name + " is not registered")
	}
	return *p
}

func (v *flagValues) bool(name string) bool {
	p, ok := v.bools[name]
	if !ok {
		panic("flag --" + name + " is not registered")
	}
	return *p
}

func (v *flagValues) given(name string) (string, bool) {
	return v.str(name), setFlags(v.fs)[name]
}

// setFlags returns a set of long flag names explicitly provided on fs.
func setFlags(fs *flag.FlagSet) map[string]bool {
	// Aliases share the same underlying flag.Value pointer, so identify each
	// logical flag by its Value pointer and map it to its longest name.
	key := func(f *flag.Flag) string { return fmt.Sprintf("%p", f.Value) }
	longName := map[string]string{}
	fs.VisitAll(func(f *flag.Flag) {
		k := key(f)
		if len(f.Name) > len(longName[k]) {
			longName[k] = f.Name
		}
	})
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		set[longName[key(f)]] = true
	})
	return set
}

// isHelp reports whether arg is a help request token.
func isHelp(arg string) bool {
	return arg == "help" || arg == "-h" || arg == "--help"
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

// readArg returns s, or reads all of stdin with trailing newlines stripped when s is "-".
func (e *env) readArg(s string) (string, error) {
	if s != "-" {
		return s, nil
	}
	b, err := io.ReadAll(e.stdin)
	return strings.TrimRight(string(b), "\n"), err
}

func (e *env) table() *tabwriter.Writer {
	return tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
}

func (e *env) printRaw(raw []byte) {
	_, _ = e.stdout.Write(raw)
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		fmt.Fprintln(e.stdout)
	}
}

// printHeader prints the shared two-line header for issue show and adr show.
func (e *env) printHeader(ref, title, status string, created, updated time.Time) {
	fmt.Fprintf(e.stdout, "%s  %s\nstatus: %s   created: %s   updated: %s\n",
		ref, title, status, created.Local().Format(timeFormat), updated.Local().Format(timeFormat))
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}
