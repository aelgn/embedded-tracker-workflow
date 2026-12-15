package cli

import (
	"context"
	"embed"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/client"
	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

//go:embed completion/et.*
var completionScripts embed.FS

func (e *env) completion(args []string) error {
	if len(args) != 1 {
		return usageErr("usage: et completion bash|zsh|fish")
	}
	if isHelp(args[0]) {
		return helpErr("completion")
	}
	b, err := completionScripts.ReadFile("completion/et." + args[0])
	if err != nil {
		return usageErr("completion: unsupported shell %q (bash, zsh, fish)", args[0])
	}
	e.stdout.Write(b)
	return nil
}

// fileCompletion tells the shell scripts to complete file names instead.
const fileCompletion = ":file"

// flagSpec is a flag as both the command (addFlags) and its completion see
// it.
type flagSpec struct {
	long, short string
	value       bool     // takes a value
	file        bool     // the value is a path
	values      []string // fixed values, if any
	labels      bool     // the value is a project's labels
	epics       bool     // the value is an epic's ref
	def         string   // default of a value flag
	desc        string   // for completion
	help        string   // for -h, if longer than desc
}

type cmdSpec struct {
	name    string
	aliases []string
	desc    string
	subs    []string // subcommands, if any
	optSub  bool     // the subcommand may be left out, but only goes first
	// subFlags, if set, returns the flags of subcommand sub ("" if none),
	// besides the client flags.
	subFlags func(sub string) []flagSpec
	client   bool // also takes the client flags
	// args returns what positional argument n (0-based, after any
	// subcommand) is: "key", "ref", "adr", "shell" or "".
	args func(sub string, n int) string
}

var cmdSpecs = []cmdSpec{
	{
		name: "project", aliases: []string{"projects", "p"}, desc: "manage projects",
		subs:     []string{"ls", "add", "show", "set", "rm"},
		subFlags: projectFlags, client: true,
		args: func(sub string, n int) string {
			if n == 0 && projectSubs[sub] != "ls" && projectSubs[sub] != "add" {
				return "key"
			}
			return ""
		},
	},
	{
		name: "issue", aliases: []string{"issues", "i"}, desc: "manage issues",
		subs:     []string{"ls", "add", "show", "set", "start", "review", "done", "close", "reopen", "claim", "release", "prune"},
		subFlags: issueFlags, client: true,
		args: func(sub string, n int) string {
			switch {
			case statusShortcuts[sub] != "" || issueSubs[sub] == "claim": // REF...
				return "ref"
			case n != 0:
				return ""
			case issueSubs[sub] == "ls" || issueSubs[sub] == "add" || issueSubs[sub] == "prune":
				return "key"
			}
			return "ref"
		},
	},
	{
		name: "adr", aliases: []string{"adrs"}, desc: "manage decision records",
		subs:     []string{"ls", "add", "show", "set"},
		subFlags: adrFlags, client: true,
		args: func(sub string, n int) string {
			switch {
			case n != 0:
				return ""
			case adrSubs[sub] == "ls" || adrSubs[sub] == "add":
				return "key"
			}
			return "adr"
		},
	},
	{
		name: "comment", aliases: []string{"c"}, desc: "comment on an issue",
		subFlags: func(string) []flagSpec { return commentFlags() },
		client:   true,
		args: func(_ string, n int) string {
			if n == 0 {
				return "ref"
			}
			return ""
		},
	},
	{name: "serve", desc: "run the server", subFlags: func(string) []flagSpec { return serveFlags() }},
	{
		name: "install", desc: "install or update the service and the agents' skills",
		subs: installTargets, optSub: true,
		subFlags: installFlags,
	},
	{
		name: "uninstall", desc: "remove the service or the agents' skills",
		subs: installTargets, optSub: true,
	},
	{
		name: "service", desc: "the systemd user service",
		subs: []string{"status", "restart", "logs"},
	},
	{
		name: "completion", desc: "shell completion script",
		args: func(_ string, n int) string {
			if n == 0 {
				return "shell"
			}
			return ""
		},
	},
	{name: "status", desc: "show what's installed and whether it's current"},
	{name: "version", desc: "show the version"},
	{name: "help", desc: "show usage"},
}

func lookupCmd(name string) *cmdSpec {
	for i, c := range cmdSpecs {
		if c.name == name {
			return &cmdSpecs[i]
		}
		for _, a := range c.aliases {
			if a == name {
				return &cmdSpecs[i]
			}
		}
	}
	return nil
}

// missingSub is the usage error for command name run without a
// subcommand; it names the subcommands completion offers.
func missingSub(name string) error {
	return usageErr("%s: missing subcommand (%s)", name, strings.Join(lookupCmd(name).subs, ", "))
}

// flagsFor returns the flags c accepts after subcommand sub ("" if none).
func (c *cmdSpec) flagsFor(sub string) []flagSpec {
	var fs []flagSpec
	if c.subFlags != nil {
		fs = c.subFlags(sub)
	}
	if c.client {
		fs = append(slices.Clip(fs), clientFlagSpecs()...)
	}
	return fs
}

func lookupFlag(flags []flagSpec, arg string) *flagSpec {
	name := strings.TrimLeft(arg, "-")
	for i, f := range flags {
		if name == f.long || (f.short != "" && name == f.short) {
			return &flags[i]
		}
	}
	return nil
}

// completionData is where completions of project keys, issue refs, ADR
// refs and labels come from.
type completionData interface {
	projects() []*store.Project
	issues(key string) []*store.Issue
	adrs(key string) []*store.ADR
	labels(key string) []string
}

// completions returns the candidates ("value" or "value\tdescription") for
// the last of words, which are the command line after "et" up to the cursor.
func completions(words []string, data completionData) []string {
	if len(words) == 0 {
		words = []string{""}
	}
	cur, prev := words[len(words)-1], words[:len(words)-1]
	if len(prev) == 0 {
		var out []string
		for _, c := range cmdSpecs {
			out = append(out, c.name+"\t"+c.desc)
		}
		return out
	}
	cmd := lookupCmd(prev[0])
	if cmd == nil {
		return nil
	}

	// Walk the words so far: the subcommand, positionals, and whether the
	// word before the cursor is a flag waiting for its value.
	sub, npos, first := "", 0, ""
	flagged := false // a flag came before any subcommand
	var pending *flagSpec
	for _, w := range prev[1:] {
		if pending != nil {
			pending = nil
			continue
		}
		if strings.HasPrefix(w, "-") && w != "-" {
			flagged = flagged || sub == ""
			if f := lookupFlag(cmd.flagsFor(sub), w); f != nil && f.value && !strings.Contains(w, "=") {
				pending = f
			}
			continue
		}
		if len(cmd.subs) > 0 && sub == "" && !(cmd.optSub && flagged) {
			sub = w
			continue
		}
		if npos == 0 {
			first = w
		}
		npos++
	}

	if pending != nil {
		switch {
		case pending.file:
			return []string{fileCompletion}
		case pending.values != nil:
			return pending.values
		case pending.labels:
			// The project is the key or ref given first, else every project.
			var out []string
			for _, k := range refKeys(first+"-", data) {
				out = append(out, data.labels(k)...)
			}
			slices.Sort(out)
			return slices.Compact(out)
		case pending.epics:
			// Every epic project's issues, and the epics of the project
			// given first (else of every project).
			own := refKeys(first+"-", data)
			var out []string
			for _, p := range data.projects() {
				if p.Kind != store.EpicKind && !slices.Contains(own, p.Key) {
					continue
				}
				for _, is := range data.issues(p.Key) {
					if is.Kind == store.EpicKind || p.Kind == store.EpicKind {
						out = append(out, is.Ref+"\t"+oneLine(is.Title, 60))
					}
				}
			}
			return out
		}
		return nil
	}
	if strings.HasPrefix(cur, "-") {
		var out []string
		for _, f := range cmd.flagsFor(sub) {
			out = append(out, "--"+f.long+"\t"+f.desc)
			if f.short != "" && !strings.HasPrefix(cur, "--") {
				out = append(out, "-"+f.short+"\t"+f.desc)
			}
		}
		return out
	}
	if len(cmd.subs) > 0 && sub == "" && !(cmd.optSub && flagged) {
		return cmd.subs
	}
	if cmd.args == nil {
		return nil
	}
	switch cmd.args(sub, npos) {
	case "shell":
		return []string{"bash", "zsh", "fish"}
	case "key":
		var out []string
		for _, p := range data.projects() {
			out = append(out, p.Key+"\t"+p.Name)
		}
		return out
	case "ref":
		var out []string
		for _, k := range refKeys(cur, data) {
			for _, is := range data.issues(k) {
				out = append(out, is.Ref+"\t"+oneLine(is.Title, 60))
			}
		}
		return out
	case "adr":
		var out []string
		for _, k := range refKeys(cur, data) {
			for _, a := range data.adrs(k) {
				out = append(out, a.Ref+"\t"+oneLine(a.Title, 60))
			}
		}
		return out
	}
	return nil
}

// refKeys returns the projects whose refs may complete cur: the one cur
// names before its first dash, or else every project.
func refKeys(cur string, data completionData) []string {
	if key, _, ok := strings.Cut(cur, "-"); ok && key != "" {
		return []string{strings.ToUpper(key)}
	}
	var keys []string
	for _, p := range data.projects() {
		keys = append(keys, p.Key)
	}
	return keys
}

func (e *env) complete(words []string) {
	for _, c := range completions(words, &serverData{}) {
		fmt.Fprintln(e.stdout, c)
	}
}

// serverData fetches completion data from the server with short timeouts,
// and yields nothing (rather than errors) when it isn't reachable.
type serverData struct {
	c       *client.Client
	tried   bool
	cache   []*store.Project
	fetched bool
}

const completionTimeout = 300 * time.Millisecond

func (d *serverData) client() *client.Client {
	if d.tried {
		return d.c
	}
	d.tried = true
	ctx := context.Background()
	u := os.Getenv("TRACKER_URL")
	if u == "" {
		u, _ = discoverURL(ctx, completionTimeout)
	} else if probe(ctx, u, completionTimeout) != nil {
		u = ""
	}
	if u != "" {
		d.c = client.New(u)
		d.c.HTTP.Timeout = completionTimeout
	}
	return d.c
}

func (d *serverData) projects() []*store.Project {
	if d.fetched {
		return d.cache
	}
	d.fetched = true
	if c := d.client(); c != nil {
		d.cache, _, _ = c.ListProjects(context.Background())
	}
	return d.cache
}

func (d *serverData) issues(key string) []*store.Issue {
	c := d.client()
	if c == nil {
		return nil
	}
	is, _, _ := c.ListIssues(context.Background(), key, store.IssueFilter{Statuses: store.ActiveStatuses})
	return is
}

func (d *serverData) labels(key string) []string {
	c := d.client()
	if c == nil {
		return nil
	}
	ls, _, _ := c.ListLabels(context.Background(), key)
	return ls
}

// adrs completes every ADR, not just accepted ones: a superseded one is
// still worth reading, and there are few.
func (d *serverData) adrs(key string) []*store.ADR {
	c := d.client()
	if c == nil {
		return nil
	}
	as, _, _ := c.ListADRs(context.Background(), key, store.ADRFilter{})
	return as
}
