package cli

import (
	"bytes"
	"flag"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

type fakeData struct{}

func (fakeData) projects() []*store.Project {
	return []*store.Project{
		{Key: "ET", Name: "Tracker", Kind: "normal"},
		{Key: "OPS", Name: "Ops", Kind: "normal"},
		{Key: "EPIC", Name: "Epics", Kind: "epic"},
	}
}

func (fakeData) issues(key string) []*store.Issue {
	switch key {
	case "ET":
		return []*store.Issue{{Ref: "ET-1", Title: "Fix login"}, {Ref: "ET-2", Title: "Docs"},
			{Ref: "ET-3", Title: "Auth", Kind: "epic"}}
	case "OPS":
		return []*store.Issue{{Ref: "OPS-1", Title: "Backups", Kind: "epic"}}
	case "EPIC":
		return []*store.Issue{{Ref: "EPIC-1", Title: "Epics"}}
	}
	return nil
}

func (fakeData) adrs(key string) []*store.ADR {
	if key != "ET" {
		return nil
	}
	return []*store.ADR{{Ref: "ET-ADR-1", Title: "Use SQLite"}, {Ref: "ET-ADR-2", Title: "No tokens"}}
}

func (fakeData) labels(key string) []string {
	if key != "ET" {
		return []string{"infra"}
	}
	return []string{"auth", "ui"}
}

func TestCompletions(t *testing.T) {
	values := func(words ...string) []string {
		var out []string
		for _, c := range completions(words, fakeData{}) {
			v, _, _ := strings.Cut(c, "\t")
			out = append(out, v)
		}
		return out
	}
	tests := []struct {
		words []string
		has   []string
		not   []string
	}{
		{[]string{""}, []string{"project", "issue", "comment", "install", "completion", "status"}, nil},
		{[]string{"i", ""}, []string{"ls", "show", "start"}, nil},
		{[]string{"issue", "ls", ""}, []string{"ET", "OPS"}, []string{"ET-1"}},
		{[]string{"i", "show", ""}, []string{"ET-1", "ET-2"}, []string{"ET"}},
		{[]string{"i", "done", "et-"}, []string{"ET-1"}, nil},
		{[]string{"i", "ls", "ET", "-s", ""}, []string{"open", "in_progress", "review", "done", "closed"}, nil},
		{[]string{"i", ""}, []string{"review", "done", "close"}, nil},
		{[]string{"i", "review", ""}, []string{"ET-1"}, []string{"ET"}},
		{[]string{"i", "done", "ET-1", ""}, []string{"ET-2"}, nil},
		{[]string{"i", "done", "ET-1", "--"}, []string{"--commit", "--where", "--author"}, []string{"--status"}},
		{[]string{"i", "close", "ET-1", "-"}, []string{"-a"}, []string{"-s"}},
		{[]string{"i", "start", "ET-1", "--"}, nil, []string{"--commit", "--where"}},
		{[]string{"i", "ls", "ET", "--"}, []string{"--status", "--all", "--json"}, []string{"-s"}},
		{[]string{"i", "ls", "ET", "-"}, []string{"-s", "-a", "--query"}, []string{"-b", "-t"}},
		{[]string{"i", "show", "ET-1", "-"}, []string{"-u", "--json"}, []string{"-t", "-s", "-b", "-a"}},
		{[]string{"i", "start", "ET-1", "-"}, []string{"-j"}, []string{"-s"}},
		{[]string{"i", "add", "ET", "-"}, []string{"-b"}, []string{"-t", "-s", "-q"}},
		{[]string{"i", "edit", "ET-1", "-"}, []string{"-b", "-t", "-s"}, []string{"-q", "-a"}},
		{[]string{"i", "set", "ET-1", "--status", ""}, []string{"done"}, nil},
		{[]string{"i", "ls", "ET", "-l", ""}, []string{"auth", "ui"}, []string{"infra"}},
		{[]string{"i", "set", "OPS-1", "--label", ""}, []string{"infra"}, []string{"auth"}},
		{[]string{"i", "ls", "--label", ""}, []string{"auth", "infra"}, nil},
		{[]string{"i", "show", "-s", ""}, []string{"ET-1"}, []string{"done"}},
		{[]string{"p", "show", "ET", "-"}, []string{"-u"}, []string{"-d", "-n"}},
		{[]string{"p", "add", "OPS", "-"}, []string{"-d"}, []string{"-n"}},
		{[]string{"p", "set", "ET", "-"}, []string{"-d", "-n"}, nil},
		{[]string{"p", "set", "ET", "--"}, []string{"--glossary", "--adrs", "--notes"}, nil},
		{[]string{"p", "add", "ET", "--"}, nil, []string{"--glossary", "--adrs", "--notes"}},
		{[]string{"p", "set", "ET", "--glossary", ""}, []string{"repo", "off"}, []string{"et", "ET"}},
		{[]string{"p", "set", "ET", "--adrs", ""}, []string{"et", "repo", "off"}, []string{"ET"}},
		{[]string{"p", "add", "ROAD", "--kind", ""}, []string{"normal", "epic"}, []string{"ET"}},
		{[]string{"p", "set", "ET", "--"}, []string{"--kind"}, nil},
		{[]string{"p", "show", "ET", "--"}, nil, []string{"--kind"}},
		{[]string{"i", "set", "ET-1", "--epic", ""}, []string{"EPIC-1", "ET-3"}, []string{"ET-1", "EPIC", "OPS-1"}},
		{[]string{"i", "add", "ET", "x", "--epic", ""}, []string{"EPIC-1", "ET-3"}, []string{"ET-1", "OPS-1"}},
		{[]string{"i", "add", "OPS", "x", "--epic", ""}, []string{"EPIC-1", "OPS-1"}, []string{"ET-3"}},
		{[]string{"i", "ls", "--epic", ""}, []string{"EPIC-1", "ET-3", "OPS-1"}, []string{"ET-1"}},
		{[]string{"i", "add", "ET", "x", "--kind", ""}, store.IssueKinds, []string{"ET"}},
		{[]string{"i", "set", "ET-1", "--kind", ""}, store.IssueKinds, nil},
		{[]string{"i", "set", "ET-1", "--"}, []string{"--kind"}, nil},
		{[]string{"i", "ls", "--"}, nil, []string{"--kind"}},
		{[]string{"i", "ls", "--"}, []string{"--epic"}, nil},
		{[]string{"i", "show", "ET-1", "--"}, nil, []string{"--epic"}},
		{[]string{""}, []string{"adr"}, nil},
		{[]string{"adr", ""}, []string{"ls", "add", "show", "set"}, []string{"start"}},
		{[]string{"adr", "ls", ""}, []string{"ET", "OPS"}, []string{"ET-ADR-1"}},
		{[]string{"adrs", "add", ""}, []string{"ET"}, []string{"ET-ADR-1"}},
		{[]string{"adr", "show", ""}, []string{"ET-ADR-1", "ET-ADR-2"}, []string{"ET", "ET-1"}},
		{[]string{"adr", "set", "et-"}, []string{"ET-ADR-1"}, []string{"ET-1"}},
		{[]string{"adr", "show", "ET-ADR-1", ""}, nil, []string{"ET-ADR-2"}},
		{[]string{"adr", "ls", "ET", "-"}, []string{"-q", "-a", "--json"}, []string{"-s", "-b", "-t"}},
		{[]string{"adr", "add", "ET", "-"}, []string{"-b", "-s"}, []string{"-t", "-q", "-a"}},
		{[]string{"adr", "edit", "ET-ADR-1", "-"}, []string{"-b", "-t", "-s"}, []string{"-q", "-a"}},
		{[]string{"adr", "show", "ET-ADR-1", "-"}, []string{"-u", "-j"}, []string{"-b", "-t", "-s"}},
		{[]string{"adr", "set", "ET-ADR-1", "-s", ""}, []string{"accepted", "superseded", "deprecated"}, []string{"open"}},
		{[]string{"adr", "add", "ET", "x", "--status", ""}, []string{"accepted"}, []string{"done"}},
		{[]string{"c", "-a", "me", ""}, []string{"ET-1"}, nil},
		{[]string{"c", "ET-1", ""}, nil, []string{"ET-1"}},
		{[]string{"p", "show", ""}, []string{"ET"}, nil},
		{[]string{"p", "add", ""}, nil, []string{"ET"}},
		{[]string{"install", ""}, []string{"service", "agents"}, nil},
		{[]string{"install", "--"}, []string{"--prefix", "--addr", "--socket", "--db", "--allow", "--host", "--update-check", "--sandbox-bin"}, nil},
		{[]string{"install", "service", "--"}, []string{"--prefix", "--addr", "--db"}, nil},
		{[]string{"install", "service", "--db", ""}, []string{fileCompletion}, nil},
		{[]string{"install", "agents", "--"}, nil, []string{"--prefix", "--addr"}},
		// A target goes first.
		{[]string{"install", "--prefix", "x", ""}, nil, []string{"service", "agents"}},
		{[]string{"uninstall", ""}, []string{"service", "agents"}, nil},
		{[]string{"service", ""}, []string{"status", "start", "stop", "restart", "logs"}, []string{"install"}},
		{[]string{"service", "status", "--"}, nil, []string{"--prefix", "--addr", "--socket", "--db", "--allow", "--host"}},
		{[]string{"service", "logs", "-"}, nil, []string{"-p", "-s", "-d"}},
		{[]string{"completion", ""}, []string{"bash", "zsh", "fish"}, nil},
		{[]string{"nope", ""}, nil, []string{"ls"}},
	}
	for _, tt := range tests {
		got := values(tt.words...)
		for _, h := range tt.has {
			if !slices.Contains(got, h) {
				t.Errorf("%q: missing %q in %q", tt.words, h, got)
			}
		}
		for _, n := range tt.not {
			if slices.Contains(got, n) {
				t.Errorf("%q: unexpected %q in %q", tt.words, n, got)
			}
		}
	}
}

// TestCompletionSubsMatchCLI checks that every command with subcommands
// accepts each one completion offers, and names exactly those in its
// missing-subcommand error.
func TestCompletionSubsMatchCLI(t *testing.T) {
	// The subcommands really run: keep their files in a temp home and make
	// every external command (systemctl, journalctl, sandbox) fail to start.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PATH", "")
	e := &env{stdout: io.Discard, stderr: io.Discard}
	commands := map[string]struct {
		run func(e *env, args []string) error
		// known, if set, says whether sub is a subcommand without running
		// it, for commands whose subcommands would send requests.
		known func(sub string) bool
	}{
		"service": {run: (*env).service},
		// Each target really installs, so only check it's one.
		"install":   {known: func(sub string) bool { return slices.Contains(installTargets, sub) }},
		"uninstall": {known: func(sub string) bool { return slices.Contains(installTargets, sub) }},
		"adr":       {run: (*env).adr, known: func(sub string) bool { return adrSubs[sub] != "" }},
		"issue": {run: (*env).issue, known: func(sub string) bool {
			_, short := statusShortcuts[sub]
			return issueSubs[sub] != "" || short
		}},
		"project": {run: (*env).project, known: func(sub string) bool { return projectSubs[sub] != "" }},
	}
	for _, spec := range cmdSpecs {
		if len(spec.subs) == 0 {
			continue
		}
		c, ok := commands[spec.name]
		if !ok {
			t.Errorf("%s: has subcommands but no case here", spec.name)
			continue
		}
		for _, sub := range append(slices.Clone(spec.subs), "bogus") {
			var unknown bool
			if c.known != nil {
				unknown = !c.known(sub)
			} else {
				err := c.run(e, []string{sub})
				unknown = err != nil && strings.Contains(err.Error(), "unknown subcommand")
			}
			if want := sub == "bogus"; unknown != want {
				t.Errorf("%s %s: unknown subcommand = %v, want %v", spec.name, sub, unknown, want)
			}
		}
		if spec.optSub {
			continue
		}
		err := c.run(e, nil)
		want := spec.name + ": missing subcommand (" + strings.Join(spec.subs, ", ") + ")"
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", spec.name, err, want)
		}
	}
}

// TestCompletionFlagsMatchCLI runs every command and subcommand with -h and
// checks that the flags it registers are exactly those completion offers,
// so each cmdSpec's client and subFlags agree with the command.
func TestCompletionFlagsMatchCLI(t *testing.T) {
	// -h stops in parse, before anything runs; isolate it all the same.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PATH", "")
	var got []string
	var parsed bool
	parsing = func(fs *flag.FlagSet) {
		parsed = true
		fs.VisitAll(func(f *flag.Flag) { got = append(got, f.Name) })
	}
	// These take no flags and answer -h themselves, without parse.
	noParse := map[string]bool{"help": true, "completion": true}
	t.Cleanup(func() { parsing = nil })
	for _, spec := range cmdSpecs {
		subs := spec.subs
		if len(subs) == 0 || spec.optSub {
			subs = append([]string{""}, subs...)
		}
		for _, sub := range subs {
			args := []string{spec.name, sub, "-h"}
			if sub == "" {
				args = []string{spec.name, "-h"}
			}
			got, parsed = nil, false
			_, stdout, _ := runCLI(t, "", args...)
			if !parsed && !noParse[spec.name] {
				t.Errorf("%q never reached parse, so its flags went unchecked", args)
			}
			// Each command completion offers has its own help.
			if spec.name != "help" && (!strings.Contains(stdout, "  et "+spec.name) || stdout == usage) {
				t.Errorf("%q prints no help of its own:\n%s", args, stdout)
			}
			var want []string
			for _, f := range spec.flagsFor(sub) {
				want = append(want, f.long)
				if f.short != "" {
					want = append(want, f.short)
				}
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%q registers %q, completion offers %q", args, got, want)
			}
		}
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish"} {
		var out bytes.Buffer
		e := &env{stdout: &out}
		if err := e.completion([]string{sh}); err != nil || !strings.Contains(out.String(), "__complete") {
			t.Errorf("%s: err %v, script:\n%s", sh, err, out.String())
		}
	}
	if err := (&env{}).completion([]string{"tcsh"}); err == nil {
		t.Error("expected error for unsupported shell")
	}
}
