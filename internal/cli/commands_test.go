package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/server"
	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return server.New(st, server.DefaultAllow, nil, log.New(io.Discard, "", 0))
}

func startTestServer(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	ts := httptest.NewServer(newTestHandler(t))
	t.Cleanup(ts.Close)
	t.Setenv("TRACKER_URL", ts.URL)
	t.Setenv("TRACKER_AUTHOR", "tester")
}

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%q panicked: %v", args, r)
		}
	}()
	code := run(args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

type step struct {
	name    string
	args    []string
	stdin   string
	code    int
	out     []string
	notOut  []string
	errHas  string
	nLines  int
	jsonOut bool
}

func runSteps(t *testing.T, steps []step) {
	t.Helper()
	for _, s := range steps {
		code, out, errOut := runCLI(t, s.stdin, s.args...)
		ctx := s.name + " " + strings.Join(s.args, " ")
		if code != s.code {
			t.Errorf("%s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", ctx, code, s.code, out, errOut)
			continue
		}
		for _, w := range s.out {
			if !strings.Contains(out, w) {
				t.Errorf("%s: stdout missing %q; got:\n%s", ctx, w, out)
			}
		}
		for _, w := range s.notOut {
			if strings.Contains(out, w) {
				t.Errorf("%s: stdout contains %q; got:\n%s", ctx, w, out)
			}
		}
		if s.errHas == "" && errOut != "" {
			t.Errorf("%s: unexpected stderr:\n%s", ctx, errOut)
		}
		if s.errHas != "" && !strings.Contains(errOut, s.errHas) {
			t.Errorf("%s: stderr missing %q; got:\n%s", ctx, s.errHas, errOut)
		}
		if s.code != 0 && out != "" {
			t.Errorf("%s: failed command wrote to stdout:\n%s", ctx, out)
		}
		if s.nLines > 0 {
			if n := strings.Count(out, "\n"); n != s.nLines {
				t.Errorf("%s: %d stdout lines, want %d; got:\n%s", ctx, n, s.nLines, out)
			}
		}
		if s.jsonOut && !json.Valid([]byte(out)) {
			t.Errorf("%s: stdout is not valid JSON:\n%s", ctx, out)
		}
	}
}

func TestProjectCommands(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{name: "empty ls", args: []string{"project", "ls"},
			out: []string{"KEY", "NAME", "DESCRIPTION", "EPIC"}, nLines: 2},
		{name: "add", args: []string{"project", "add", "et", "Tracker", "-d", "the tracker"},
			out: []string{"created project ET (Tracker)"}},
		{name: "add default name", args: []string{"p", "add", "OPS"},
			out: []string{"created project OPS (OPS)"}},
		{name: "add duplicate", args: []string{"project", "add", "ET"},
			code: 1, errHas: "error: conflict: project ET already exists (HTTP 409)"},
		{name: "add bad key", args: []string{"project", "add", "1x"},
			code: 1, errHas: "must be 2-10 chars"},
		{name: "ls", args: []string{"project", "ls"},
			out: []string{"EPIC", "ET", "Tracker", "the tracker", "OPS"}, nLines: 4},
		{name: "show", args: []string{"project", "show", "et"},
			out: []string{"ET  Tracker\ncreated ", "\nthe tracker\n"}},
		{name: "set", args: []string{"project", "set", "ET", "-n", "Embedded Tracker", "--description", "new desc"},
			out: []string{"updated project ET"}},
		{name: "show after set", args: []string{"project", "show", "ET"},
			out: []string{"ET  Embedded Tracker", "new desc"}, notOut: []string{"the tracker"}},
		{name: "set name only keeps description", args: []string{"project", "set", "ET", "--name", "Tracker"},
			out: []string{"updated project ET"}},
		{name: "description kept", args: []string{"project", "show", "ET"},
			out: []string{"ET  Tracker", "new desc"}},
		{name: "set empty name", args: []string{"project", "set", "ET", "-n", " "},
			code: 1, errHas: "name must not be empty"},
		{name: "issue blocks rm", args: []string{"issue", "add", "ET", "First"},
			out: []string{"created ET-1: First"}},
		{name: "rm refused", args: []string{"project", "rm", "ET"},
			code: 1, errHas: "error: conflict: project ET still has 1 issue(s) (HTTP 409)"},
		{name: "rm", args: []string{"project", "rm", "ops"},
			out: []string{"deleted project OPS"}},
		{name: "show removed", args: []string{"project", "show", "OPS"},
			code: 1, errHas: "error: not found: project OPS (HTTP 404)"},
		{name: "rm missing", args: []string{"project", "delete", "OPS"},
			code: 1, errHas: "not found: project OPS"},
		{name: "set missing", args: []string{"project", "set", "NOPE", "-n", "x"},
			code: 1, errHas: "not found: project NOPE"},
		{name: "ls after rm", args: []string{"projects", "list"},
			out: []string{"EPIC", "ET"}, notOut: []string{"OPS"}, nLines: 3},
		{name: "force rm with issues", args: []string{"project", "rm", "ET", "--force"},
			out: []string{"deleted project ET"}},
		{name: "force rm removed issues", args: []string{"issue", "show", "ET-1"},
			code: 1, errHas: "not found"},
	})
}

func TestProjectDocModeCommands(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{name: "show unset", args: []string{"project", "show", "ET"},
			out: []string{"glossary: not set\nadrs: not set\n"}, notOut: []string{"notes:"}},
		{name: "set modes", args: []string{"project", "set", "ET", "--glossary", "repo", "--adrs=et"},
			out: []string{"updated project ET"}},
		{name: "set notes from stdin", args: []string{"project", "set", "ET", "--notes", "-"},
			stdin: "use tabs\nno ADR numbers\n", out: []string{"updated project ET"}},
		{name: "show set", args: []string{"project", "show", "ET"},
			out: []string{"glossary: repo\nadrs: et\n", "\nnotes:\nuse tabs\nno ADR numbers\n"}},
		{name: "json", args: []string{"project", "show", "ET", "-j"},
			out: []string{`"glossary": "repo"`, `"adrs": "et"`}, jsonOut: true},
		{name: "bad glossary", args: []string{"project", "set", "ET", "--glossary", "et"},
			code: 2, errHas: `unknown glossary mode "et"`},
		{name: "bad adrs", args: []string{"project", "set", "ET", "--adrs", "wiki"},
			code: 2, errHas: `unknown adrs mode "wiki"`},
		{name: "clear", args: []string{"project", "set", "ET", "--adrs", "", "--notes", ""},
			out: []string{"updated project ET"}},
		{name: "show cleared", args: []string{"project", "show", "ET"},
			out: []string{"glossary: repo\nadrs: not set\n"}, notOut: []string{"notes:"}},
	})
}

func TestIssueCommands(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{args: []string{"project", "add", "OPS"}, out: []string{"created project OPS"}},

		{name: "add", args: []string{"issue", "add", "et", "Fix the parser", "-b", "it breaks on tabs"},
			out: []string{"created ET-1: Fix the parser\n"}, nLines: 1},
		{name: "add body from stdin", args: []string{"i", "add", "ET", "Write docs", "-b", "-"},
			stdin: "line one\nline two\n\n", out: []string{"created ET-2: Write docs"}},
		{name: "add no body", args: []string{"issue", "new", "ET", "Ship it"},
			out: []string{"created ET-3: Ship it"}},
		{name: "add other project", args: []string{"issue", "add", "OPS", "Rotate keys"},
			out: []string{"created OPS-1: Rotate keys"}},
		{name: "add empty title", args: []string{"issue", "add", "ET", " "},
			code: 1, errHas: "(HTTP 400)"},

		{name: "show stdin body", args: []string{"issue", "show", "et-2"},
			out:    []string{"ET-2  Write docs\nstatus: open", "\nline one\nline two\n"},
			notOut: []string{"line two\n\n"}},

		{name: "start", args: []string{"issue", "start", "ET-1"},
			out: []string{"ET-1 [in_progress] Fix the parser\n"}},
		{name: "done", args: []string{"issue", "done", "ET-3"},
			out: []string{"ET-3 [done] Ship it"}},
		{name: "close", args: []string{"issue", "close", "OPS-1"},
			out: []string{"OPS-1 [closed] Rotate keys"}},
		{name: "review", args: []string{"issue", "review", "ET-2"},
			out: []string{"ET-2 [review] Write docs"}},
		{name: "ls default shows review", args: []string{"issue", "ls", "ET", "-s", "review"},
			out: []string{"ET-2", "review"}, nLines: 2},
		{name: "reopen review", args: []string{"issue", "reopen", "ET-2"},
			out: []string{"ET-2 [open] Write docs"}},

		{name: "ls default hides done/closed", args: []string{"issue", "ls", "ET"},
			out:    []string{"REF", "STATUS", "UPDATED", "TITLE", "ET-1", "in_progress", "Fix the parser", "ET-2", "open"},
			notOut: []string{"ET-3", "OPS-1"}, nLines: 3},
		{name: "ls --all", args: []string{"issue", "ls", "ET", "--all"},
			out: []string{"ET-1", "ET-2", "ET-3", "done"}, notOut: []string{"OPS-1"}, nLines: 4},
		{name: "ls --status", args: []string{"issue", "ls", "ET", "-s", "done,closed"},
			out: []string{"ET-3"}, notOut: []string{"ET-1", "ET-2"}, nLines: 2},
		{name: "ls --status with spaces", args: []string{"issue", "ls", "ET", "-s", "open, done"},
			out: []string{"ET-2", "ET-3"}, notOut: []string{"ET-1"}, nLines: 3},
		{name: "ls --status empty list", args: []string{"issue", "ls", "ET", "-s", " , "},
			code: 2, errHas: "--status needs at least one status"},
		{name: "ls --status overrides --all", args: []string{"issue", "ls", "ET", "--status", "open", "-a"},
			out: []string{"ET-2"}, notOut: []string{"ET-1", "ET-3"}, nLines: 2},
		{name: "ls bad status", args: []string{"issue", "ls", "-s", "wat"},
			code: 1, errHas: `unknown status "wat"`},
		{name: "ls -q title", args: []string{"issue", "ls", "ET", "-q", "parser"},
			out: []string{"ET-1"}, notOut: []string{"ET-2"}, nLines: 2},
		{name: "ls -q body", args: []string{"issue", "ls", "-q", "line two"},
			out: []string{"ET-2"}, notOut: []string{"ET-1"}, nLines: 2},
		{name: "ls -q no match", args: []string{"issue", "ls", "-q", "zzz"},
			out: []string{"REF"}, nLines: 1},
		{name: "ls all projects", args: []string{"issue", "ls", "--all"},
			out: []string{"ET-1", "ET-2", "ET-3", "OPS-1"}, nLines: 5},
		{name: "ls all projects default filter", args: []string{"issues", "list"},
			out: []string{"ET-1", "ET-2"}, notOut: []string{"ET-3", "OPS-1"}, nLines: 3},

		{name: "reopen", args: []string{"issue", "reopen", "OPS-1"},
			out: []string{"OPS-1 [open] Rotate keys"}},
		{name: "ls after reopen", args: []string{"issue", "ls", "OPS"},
			out: []string{"OPS-1", "open"}, nLines: 2},

		{name: "set title and status", args: []string{"issue", "set", "ET-2", "-t", "Write more docs", "--status", "in_progress"},
			out: []string{"ET-2 [in_progress] Write more docs"}},
		{name: "set body from stdin", args: []string{"issue", "edit", "ET-2", "-b", "-"},
			stdin: "new body\n", out: []string{"ET-2 [in_progress] Write more docs"}},
		{name: "show after set", args: []string{"issue", "view", "ET-2"},
			out: []string{"ET-2  Write more docs", "status: in_progress", "\nnew body\n"}, notOut: []string{"line one"}},
		{name: "set bad status", args: []string{"issue", "set", "ET-2", "-s", "wat"},
			code: 1, errHas: `unknown status "wat"`},
		{name: "set empty title", args: []string{"issue", "set", "ET-2", "-t", ""},
			code: 1, errHas: "title must not be empty"},

		{name: "comment", args: []string{"comment", "ET-1", "looking into it"},
			out: []string{"commented on ET-1 (#"}},
		{name: "comment from stdin with author", args: []string{"c", "et-1", "-", "-a", "alice"},
			stdin: "found it:\ntabs vs spaces\n", out: []string{"commented on ET-1 (#"}},
		{name: "comment no author", args: []string{"comment", "ET-1", "anon note", "--author", ""},
			out: []string{"commented on ET-1"}},
		{name: "comment empty", args: []string{"comment", "ET-1", "-"},
			stdin: "\n", code: 1, errHas: "comment body must not be empty"},
		{name: "show with comments", args: []string{"issue", "show", "ET-1"},
			out: []string{
				"ET-1  Fix the parser\nstatus: in_progress",
				"\nit breaks on tabs\n",
				"\n--- tester at ", "\nlooking into it\n",
				"\n--- alice at ", "\nfound it:\ntabs vs spaces\n",
				"\n--- anonymous at ", "\nanon note\n",
			}},
		{name: "comments in order", args: []string{"issue", "show", "ET-1"},
			out: []string{"looking into it\n\n--- alice"}},
	})

	_, out1, _ := runCLI(t, "", "comment", "ET-2", "one")
	_, out2, _ := runCLI(t, "", "comment", "ET-2", "two")
	if out1 == out2 || !strings.HasPrefix(out2, "commented on ET-2 (#") {
		t.Errorf("comment outputs: %q then %q", out1, out2)
	}
}

func TestEpicCommands(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{name: "EPIC is an epic project", args: []string{"project", "show", "EPIC"},
			out: []string{"kind: epic\n"}},
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{name: "normal by default", args: []string{"project", "show", "ET"}, out: []string{"kind: normal\n"}},
		{name: "add epic project", args: []string{"project", "add", "ROAD", "--kind", "epic"},
			out: []string{"created project ROAD"}},
		{name: "add bad kind", args: []string{"project", "add", "X", "--kind", "big"},
			code: 2, errHas: `unknown project kind "big"`},
		{name: "set bad kind", args: []string{"project", "set", "ET", "--kind", ""},
			code: 2, errHas: `unknown project kind ""`},

		{args: []string{"issue", "add", "EPIC", "Epics in the CLI"}, out: []string{"created EPIC-1"}},
		{name: "add child", args: []string{"issue", "add", "ET", "Flags", "--epic", "epic-1"},
			out: []string{"created ET-1: Flags"}},
		{args: []string{"issue", "add", "ET", "Output"}, out: []string{"created ET-2"}},
		{args: []string{"issue", "add", "ET", "Docs", "--epic", "EPIC-1"}, out: []string{"created ET-3"}},
		{name: "set epic", args: []string{"issue", "set", "ET-2", "--epic", "EPIC-1"},
			out: []string{"ET-2 [open] Output"}},
		{name: "epic not in an epic project", args: []string{"issue", "set", "ET-2", "--epic", "ET-1"},
			code: 1, errHas: "ET-1 is not an epic"},
		{args: []string{"issue", "done", "ET-1"}, out: []string{"ET-1 [done]"}},
		{args: []string{"issue", "close", "ET-3"}, out: []string{"ET-3 [closed]"}},

		{name: "show child", args: []string{"issue", "show", "ET-2"},
			out: []string{"epic: EPIC-1  Epics in the CLI\n"}, notOut: []string{"progress:", "children"}},
		{name: "show epic", args: []string{"issue", "show", "EPIC-1"},
			out: []string{"progress: 1/2 done (1 closed)\n", "\n--- children\n", "ET-1  done    Flags\n",
				"ET-2  open    Output\n", "ET-3  closed  Docs\n"},
			notOut: []string{"epic: "}},
		{name: "ls epic project", args: []string{"issue", "ls", "EPIC"},
			out: []string{"PROGRESS", "1/2"}, nLines: 2},
		{name: "ls normal project", args: []string{"issue", "ls", "ET"},
			notOut: []string{"PROGRESS"}, nLines: 2},
		{name: "ls children", args: []string{"issue", "ls", "--epic", "EPIC-1", "-a"},
			out: []string{"ET-1", "ET-2", "ET-3"}, notOut: []string{"EPIC-1", "PROGRESS"}, nLines: 4},
		{name: "ls bad epic", args: []string{"issue", "ls", "--epic", "EPIC-9"},
			code: 1, errHas: "not found"},

		{name: "kind switch refused", args: []string{"project", "set", "EPIC", "--kind", "normal"},
			code: 1, errHas: "(HTTP 409)"},
		{name: "clear epic", args: []string{"issue", "set", "ET-2", "--epic", ""},
			out: []string{"ET-2 [open] Output"}},
		{name: "show cleared", args: []string{"issue", "show", "ET-2"}, notOut: []string{"epic:"}},
		{name: "kind switch", args: []string{"project", "set", "ROAD", "--kind", "normal"},
			out: []string{"updated project ROAD"}},
		{name: "show switched", args: []string{"project", "show", "ROAD"}, out: []string{"kind: normal\n"}},
	})
}

func TestIssueKindCommands(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{args: []string{"project", "add", "OPS"}, out: []string{"created project OPS"}},
		{name: "add epic", args: []string{"issue", "add", "ET", "Auth", "--kind", "epic"},
			out: []string{"created ET-1: Auth"}},
		{name: "add normal", args: []string{"issue", "add", "ET", "Login", "--kind", "normal", "--epic", "ET-1"},
			out: []string{"created ET-2"}},
		{args: []string{"issue", "add", "ET", "Logout"}, out: []string{"created ET-3"}},
		{args: []string{"issue", "add", "OPS", "Backups"}, out: []string{"created OPS-1"}},
		{name: "add bad kind", args: []string{"issue", "add", "ET", "x", "--kind", "big"},
			code: 2, errHas: `unknown issue kind "big"`},
		{name: "normal in an epic project", args: []string{"issue", "add", "EPIC", "x", "--kind", "normal"},
			code: 1, errHas: "(HTTP 400)"},
		{name: "other project's epic", args: []string{"issue", "set", "OPS-1", "--epic", "ET-1"},
			code: 1, errHas: "own project only"},
		{name: "child can't become an epic", args: []string{"issue", "set", "ET-2", "--kind", "epic"},
			code: 1, errHas: "(HTTP 409)"},
		{name: "epic with children can't go normal", args: []string{"issue", "set", "ET-1", "--kind", "normal"},
			code: 1, errHas: "(HTTP 409)"},
		{name: "set kind", args: []string{"issue", "set", "ET-3", "--kind", "epic"},
			out: []string{"ET-3 [open] Logout"}},
		{args: []string{"issue", "done", "ET-2"}, out: []string{"ET-2 [done]"}},

		{name: "show epic", args: []string{"issue", "show", "ET-1"},
			out: []string{"\nkind: epic\n", "progress: 1/1 done\n", "ET-2  done  Login\n"}},
		{name: "show child", args: []string{"issue", "show", "ET-2"},
			out: []string{"epic: ET-1  Auth\n"}, notOut: []string{"kind:"}},
		{name: "show epic project issue", args: []string{"issue", "add", "EPIC", "Roadmap"}, out: []string{"created EPIC-1"}},
		{args: []string{"issue", "show", "EPIC-1"}, out: []string{"kind: epic\n"}},
		{name: "ls progress", args: []string{"issue", "ls", "ET", "-a"},
			out: []string{"PROGRESS", "1/1", "0/0"}, nLines: 4},
		{name: "set back", args: []string{"issue", "set", "ET-3", "--kind", "normal"},
			out: []string{"ET-3 [open] Logout"}},
		{args: []string{"issue", "show", "ET-3"}, notOut: []string{"kind:", "progress:"}},
	})
}

func TestADRCommands(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{args: []string{"project", "add", "OPS"}, out: []string{"created project OPS"}},

		{name: "empty ls", args: []string{"adr", "ls", "ET"},
			out: []string{"REF", "STATUS", "UPDATED", "TITLE"}, nLines: 1},
		{name: "add", args: []string{"adr", "add", "et", "Use SQLite", "-b", "no cgo"},
			out: []string{"created ET-ADR-1: Use SQLite\n"}, nLines: 1},
		{name: "add body from stdin", args: []string{"adrs", "new", "ET", "IP allowlist", "-b", "-"},
			stdin: "no tokens\nloopback only\n\n", out: []string{"created ET-ADR-2: IP allowlist"}},
		{name: "add with status", args: []string{"adr", "add", "ET", "Old setup", "-s", "deprecated"},
			out: []string{"created ET-ADR-3: Old setup"}},
		{name: "add other project", args: []string{"adr", "add", "OPS", "Rotate weekly"},
			out: []string{"created OPS-ADR-1: Rotate weekly"}},
		{name: "add bad status", args: []string{"adr", "add", "ET", "x", "--status", "open"},
			code: 1, errHas: `unknown ADR status "open"`},
		{name: "add empty title", args: []string{"adr", "add", "ET", " "},
			code: 1, errHas: "(HTTP 400)"},

		{name: "show", args: []string{"adr", "show", "et-adr-2"},
			out:    []string{"ET-ADR-2  IP allowlist\nstatus: accepted   created: ", "\nno tokens\nloopback only\n"},
			notOut: []string{"loopback only\n\n", "---"}},

		{name: "ls hides superseded/deprecated", args: []string{"adr", "ls", "ET"},
			out:    []string{"ET-ADR-1", "accepted", "Use SQLite", "ET-ADR-2"},
			notOut: []string{"ET-ADR-3", "OPS-ADR-1"}, nLines: 3},
		{name: "ls --all", args: []string{"adr", "list", "ET", "--all"},
			out: []string{"ET-ADR-1", "ET-ADR-2", "ET-ADR-3", "deprecated"}, notOut: []string{"OPS-ADR-1"}, nLines: 4},
		{name: "ls -q title", args: []string{"adr", "ls", "ET", "-q", "sqlite"},
			out: []string{"ET-ADR-1"}, notOut: []string{"ET-ADR-2"}, nLines: 2},
		{name: "ls -q body", args: []string{"adr", "ls", "ET", "-q", "loopback"},
			out: []string{"ET-ADR-2"}, notOut: []string{"ET-ADR-1"}, nLines: 2},
		{name: "ls -q with --all", args: []string{"adr", "ls", "ET", "-q", "old", "-a"},
			out: []string{"ET-ADR-3"}, nLines: 2},
		{name: "ls unknown project", args: []string{"adr", "ls", "NOPE"},
			code: 1, errHas: "not found: project NOPE"},

		{name: "supersede", args: []string{"adr", "set", "ET-ADR-1", "-s", "superseded", "-b", "-"},
			stdin: "no cgo\nSuperseded by ET-ADR-4.\n", out: []string{"ET-ADR-1 [superseded] Use SQLite\n"}},
		{name: "set title", args: []string{"adr", "edit", "ET-ADR-2", "-t", "Allow by IP"},
			out: []string{"ET-ADR-2 [accepted] Allow by IP"}},
		{name: "show after set", args: []string{"adr", "view", "ET-ADR-1"},
			out: []string{"ET-ADR-1  Use SQLite", "status: superseded", "\nno cgo\nSuperseded by ET-ADR-4.\n"}},
		{name: "body kept", args: []string{"adr", "show", "ET-ADR-2"},
			out: []string{"ET-ADR-2  Allow by IP", "\nno tokens\n"}},
		{name: "ls after supersede", args: []string{"adr", "ls", "ET"},
			out: []string{"ET-ADR-2"}, notOut: []string{"ET-ADR-1"}, nLines: 2},
		{name: "set bad status", args: []string{"adr", "set", "ET-ADR-2", "-s", "done"},
			code: 1, errHas: `unknown ADR status "done"`},
		{name: "set empty title", args: []string{"adr", "set", "ET-ADR-2", "-t", ""},
			code: 1, errHas: "title must not be empty"},

		{name: "show issue ref", args: []string{"adr", "show", "ET-1"},
			code: 1, errHas: `bad ADR ref "ET-1"`},
		{name: "show missing", args: []string{"adr", "show", "ET-ADR-99"},
			code: 1, errHas: "not found"},
		{name: "set missing", args: []string{"adr", "set", "ET-ADR-99", "-t", "x"},
			code: 1, errHas: "not found"},
		{name: "ADRs block project rm", args: []string{"project", "rm", "OPS"},
			code: 1, errHas: "still has 1 ADR(s)"},
		{name: "force rm with ADRs", args: []string{"project", "rm", "OPS", "-f"},
			out: []string{"deleted project OPS"}},
		{name: "force rm removed ADRs", args: []string{"adr", "show", "OPS-ADR-1"},
			code: 1, errHas: "not found"},
	})
}

func chdirGitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Chdir(t.TempDir())
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "First commit")
	return git("rev-parse", "--short", "HEAD")
}

func TestFinishCommands(t *testing.T) {
	startTestServer(t)
	hash := chdirGitRepo(t)
	fixed := "fixed in " + hash + " First commit\n"
	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{args: []string{"issue", "add", "ET", "One", "--agents", "where: old.go\nverify: go test"}, out: []string{"created ET-1"}},
		{args: []string{"issue", "add", "ET", "Two"}, out: []string{"created ET-2"}},
		{args: []string{"issue", "add", "ET", "Three"}, out: []string{"created ET-3"}},

		{name: "several refs", args: []string{"issue", "start", "ET-1", "ET-2"},
			out: []string{"ET-1 [in_progress] One\nET-2 [in_progress] Two\n"}, nLines: 2},
		{name: "done several", args: []string{"issue", "done", "ET-1", "ET-2", "--commit", "HEAD", "--where", "x.go", "-a", "bot"},
			out: []string{"ET-1 [done] One\nET-2 [done] Two\n"}, nLines: 2},
		{args: []string{"issue", "show", "ET-1"},
			out: []string{"status: done", "--- agents\nwhere: x.go\nverify: go test\n", "--- bot at ", fixed}},
		{args: []string{"issue", "show", "ET-2"},
			out: []string{"status: done", "--- agents\nwhere: x.go\n", "--- bot at ", fixed}},

		{name: "bad rev", args: []string{"issue", "close", "ET-3", "--commit", "nope"},
			code: 1, errHas: "--commit nope"},
		{name: "missing ref", args: []string{"issue", "review", "ET-3", "ET-99", "--commit", "HEAD", "--where", "y.go"},
			code: 1, errHas: "not found: issue ET-99"},
		{name: "unchanged after failures", args: []string{"issue", "show", "ET-3"},
			out: []string{"status: open"}, notOut: []string{"fixed in", "where:"}},

		{name: "review", args: []string{"issue", "review", "ET-3", "--where", "z.go"},
			out: []string{"ET-3 [review] Three"}},
		{args: []string{"issue", "show", "ET-3"},
			out: []string{"status: review", "--- agents\nwhere: z.go\n"}, notOut: []string{"fixed in"}},
		{name: "json", args: []string{"issue", "done", "ET-3", "-j"}, out: []string{`"status": "done"`}, jsonOut: true},
	})
}

func TestReplaceWhere(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", "where: new"},
		{"where: old", "where: new"},
		{"where: old\nverify: v\ngroomed: abc", "where: new\nverify: v\ngroomed: abc"},
		{"verify: v", "where: new\nverify: v"},
		{"verify: v\nwhere: old", "verify: v\nwhere: new"},
	} {
		if got := replaceWhere(tt.in, "new"); got != tt.want {
			t.Errorf("replaceWhere(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestFlagReads(t *testing.T) {
	startTestServer(t)
	chdirGitRepo(t)
	steps := []step{
		{args: []string{"project", "ls"}, out: []string{"KEY"}},
		{args: []string{"project", "add", "ET", "Tracker", "--description", "the tracker"},
			out: []string{"created project ET (Tracker)"}},
		{args: []string{"project", "add", "TMP"}, out: []string{"created project TMP"}},
		{args: []string{"project", "show", "ET"}, out: []string{"the tracker"}},
		{args: []string{"project", "set", "ET", "--name", "Et", "--description", "d",
			"--glossary", "repo", "--adrs", "et", "--notes", "-"},
			stdin: "n\n", out: []string{"updated project ET"}},
		{args: []string{"project", "show", "ET"},
			out: []string{"ET  Et", "glossary: repo\nadrs: et\n", "\nd\n", "notes:\nn\n"}},
		{args: []string{"project", "rm", "TMP", "--force"}, out: []string{"deleted project TMP"}},

		{args: []string{"issue", "add", "ET", "One", "--body", "-", "--label", "ui,cli"},
			stdin: "b\n", out: []string{"created ET-1: One"}},
		{args: []string{"issue", "add", "ET", "Two", "--agents", "a1"}, out: []string{"created ET-2: Two"}},
		{name: "two stdin flags", args: []string{"issue", "add", "ET", "Bad", "-b", "-", "--agents", "-"},
			code: 2, errHas: "only one of -b and --agents"},
		{args: []string{"issue", "show", "ET-1"}, out: []string{"labels: cli, ui", "\nb\n"}},
		{args: []string{"issue", "ls", "ET"}, out: []string{"ET-1", "ET-2"}, nLines: 3},
		{args: []string{"issue", "ls", "ET", "--all"}, out: []string{"ET-1", "ET-2"}, nLines: 3},
		{args: []string{"issue", "ls", "ET", "--status", "open", "--query", "one", "--label", "ui", "--all"},
			out: []string{"ET-1"}, notOut: []string{"ET-2"}, nLines: 2},
		{args: []string{"issue", "show", "ET-2"}, out: []string{"\n--- agents\na1\n"}},
		{args: []string{"issue", "set", "ET-2", "--title", "Deux", "--status", "in_progress", "--body", "x", "--label", "api", "--agents", "-"},
			stdin: "a2\n", out: []string{"ET-2 [in_progress] Deux"}},
		{args: []string{"issue", "show", "ET-2"}, out: []string{"labels: api", "\nx\n", "--- agents\na2\n"}},
		{name: "set -l", args: []string{"issue", "set", "ET-1", "-l", "docs"},
			out: []string{"ET-1 [open] One"}},
		{args: []string{"issue", "show", "ET-1"}, out: []string{"labels: docs\n"}, notOut: []string{"ui"}},
		{name: "set -l empty clears", args: []string{"issue", "set", "ET-1", "-l", ""},
			out: []string{"ET-1 [open] One"}},
		{args: []string{"issue", "show", "ET-1"}, notOut: []string{"labels:"}},
		{args: []string{"issue", "start", "ET-1"}, out: []string{"ET-1 [in_progress]"}},
		{args: []string{"issue", "review", "ET-1", "--commit", "HEAD", "--where", "a.go", "--author", "bot"},
			out: []string{"ET-1 [review]"}},
		{args: []string{"issue", "done", "ET-1", "--where", "b.go", "-a", "bot", "--commit", "HEAD"},
			out: []string{"ET-1 [done]"}},
		{args: []string{"issue", "close", "ET-1", "--author", "bot", "--commit", "HEAD", "--where", "c.go"},
			out: []string{"ET-1 [closed]"}},
		{args: []string{"issue", "show", "ET-1"}, out: []string{"--- agents\nwhere: c.go\n", "--- bot at ", "fixed in "}},
		{args: []string{"issue", "reopen", "ET-1"}, out: []string{"ET-1 [open]"}},
		{args: []string{"issue", "claim", "ET-1", "--as", "alice", "--ttl", "1h"},
			out: []string{"ET-1 [in_progress] claimed by alice until"}},
		{args: []string{"issue", "claim", "ET-1", "--as", "alice", "--renew", "--ttl", "2h"},
			out: []string{"ET-1 [in_progress] claimed by alice until"}},
		{args: []string{"issue", "claim", "ET-1", "--as", "bob"},
			code: 1, errHas: "leased by alice"},
		{args: []string{"issue", "ls", "ET"}, out: []string{"LEASE", "alice (until"}},
		{args: []string{"issue", "show", "ET-1"}, out: []string{"lease: alice (until"}},
		{args: []string{"issue", "release", "ET-1", "--as", "bob"},
			code: 1, errHas: "leased by alice"},
		{args: []string{"issue", "release", "ET-1", "--force", "--status", "open"},
			out: []string{"ET-1 [open] One"}},
		{args: []string{"issue", "done", "ET-1"}, out: []string{"ET-1 [done]"}},
		{args: []string{"issue", "prune", "ET"}, out: []string{"nothing to prune", "for 90 days"}},
		{args: []string{"issue", "prune", "ET", "--days", "0", "--dry-run"},
			out: []string{"would prune ET-1 [done] One\n"}, nLines: 1},
		{args: []string{"issue", "show", "ET-1"}, out: []string{"ET-1  One"}},
		{args: []string{"issue", "prune", "ET", "--days", "0", "-n"}, out: []string{"would prune ET-1"}, nLines: 1},
		{args: []string{"issue", "prune", "ET", "--days", "0"}, out: []string{"pruned ET-1 [done] One\n"}, nLines: 1},
		{args: []string{"issue", "show", "ET-1"}, code: 1, errHas: "not found: issue ET-1"},
		{name: "prune bad days", args: []string{"issue", "prune", "--days", "-1"},
			code: 2, errHas: "--days needs a whole number"},

		{args: []string{"project", "add", "EP", "--kind", "epic"}, out: []string{"created project EP"}},
		{args: []string{"issue", "add", "EP", "Big"}, out: []string{"created EP-1: Big"}},
		{args: []string{"issue", "add", "ET", "Three", "--epic", "EP-1"}, out: []string{"created ET-3: Three"}},
		{args: []string{"issue", "set", "ET-2", "--epic", "EP-1"}, out: []string{"ET-2 [in_progress] Deux"}},
		{args: []string{"issue", "ls", "--epic", "EP-1"}, out: []string{"ET-2", "ET-3"}, nLines: 3},
		{args: []string{"project", "set", "EP", "--kind", "normal"}, code: 1, errHas: "(HTTP 409)"},
		{args: []string{"issue", "add", "ET", "Four", "--kind", "epic"}, out: []string{"created ET-4: Four"}},
		{args: []string{"issue", "set", "ET-4", "--kind", "normal"}, out: []string{"ET-4 [open] Four"}},

		{args: []string{"adr", "add", "ET", "Decide", "--body", "-", "--status", "deprecated"},
			stdin: "why\n", out: []string{"created ET-ADR-1: Decide"}},
		{args: []string{"adr", "add", "ET", "Plain"}, out: []string{"created ET-ADR-2: Plain"}},
		{args: []string{"adr", "ls", "ET"}, out: []string{"ET-ADR-2"}, notOut: []string{"ET-ADR-1"}, nLines: 2},
		{args: []string{"adr", "ls", "ET", "--query", "decide", "--all"},
			out: []string{"ET-ADR-1"}, notOut: []string{"ET-ADR-2"}, nLines: 2},
		{args: []string{"adr", "set", "ET-ADR-1", "--title", "Decided", "--status", "accepted", "--body", "because"},
			out: []string{"ET-ADR-1 [accepted] Decided"}},
		{args: []string{"adr", "show", "ET-ADR-1"}, out: []string{"ET-ADR-1  Decided", "\nbecause\n"}},
	}
	runSteps(t, steps)

	issueVerbs := map[string]string{}
	for alias, sub := range issueSubs {
		issueVerbs[alias] = sub
	}
	for verb := range statusShortcuts {
		issueVerbs[verb] = verb
	}
	cmds := []struct {
		name  string
		subs  map[string]string
		flags func(string) []flagSpec
	}{
		{"issue", issueVerbs, issueFlags},
		{"adr", adrSubs, adrFlags},
		{"project", projectSubs, projectFlags},
	}
	for _, c := range cmds {
		for _, sub := range c.subs {
			used := map[string]bool{}
			ran := false
			for _, s := range steps {
				if s.args[0] != c.name || s.args[1] != sub {
					continue
				}
				ran = true
				for _, a := range s.args[2:] {
					for _, f := range c.flags(sub) {
						if a == "--"+f.long || (f.short != "" && a == "-"+f.short) {
							used[f.long] = true
						}
					}
				}
			}
			if !ran {
				t.Errorf("no step runs %s %s", c.name, sub)
			}
			for _, f := range c.flags(sub) {
				if !used[f.long] {
					t.Errorf("no step runs %s %s --%s", c.name, sub, f.long)
				}
			}
		}
	}
}

func TestAPIErrors(t *testing.T) {
	startTestServer(t)
	runCLI(t, "", "project", "add", "ET")
	runCLI(t, "", "issue", "add", "ET", "First")
	runSteps(t, []step{
		{name: "ls unknown project", args: []string{"issue", "ls", "NOPE"},
			code: 1, errHas: "error: not found: project NOPE (HTTP 404)"},
		{name: "add unknown project", args: []string{"issue", "add", "NOPE", "x"},
			code: 1, errHas: "error: not found: project NOPE (HTTP 404)"},
		{name: "show unknown project", args: []string{"project", "show", "NOPE"},
			code: 1, errHas: "error: not found: project NOPE (HTTP 404)"},
		{name: "show bad ref", args: []string{"issue", "show", "nope"},
			code: 1, errHas: `error: invalid: bad issue ref "nope" (want KEY-N, e.g. ET-12) (HTTP 400)`},
		{name: "set bad ref", args: []string{"issue", "set", "ET1", "-t", "x"},
			code: 1, errHas: `bad issue ref "ET1"`},
		{name: "start bad ref", args: []string{"issue", "start", "ET-x"},
			code: 1, errHas: `bad issue ref "ET-x"`},
		{name: "comment bad ref", args: []string{"comment", "x", "hi"},
			code: 1, errHas: `bad issue ref "x"`},
		{name: "show missing issue", args: []string{"issue", "show", "ET-99"},
			code: 1, errHas: "error: not found: issue ET-99 (HTTP 404)"},
		{name: "done missing issue", args: []string{"issue", "done", "ET-99"},
			code: 1, errHas: "not found: issue ET-99"},
		{name: "comment missing issue", args: []string{"comment", "NOPE-1", "hi"},
			code: 1, errHas: "not found: issue NOPE-1"},
		{name: "json error", args: []string{"issue", "show", "ET-99", "-j"},
			code: 1, errHas: "not found: issue ET-99"},
	})

	_, _, errOut := runCLI(t, "", "issue", "show", "ET-99")
	if strings.Count(errOut, "\n") != 1 || strings.Contains(errOut, "for usage") {
		t.Errorf("API error should be one line without usage hint; got:\n%s", errOut)
	}
}

func TestJSONOutput(t *testing.T) {
	startTestServer(t)
	steps := []step{
		{args: []string{"project", "add", "ET", "Tracker", "-j"}},
		{args: []string{"project", "ls", "--json"}},
		{args: []string{"project", "show", "ET", "-j"}},
		{args: []string{"project", "set", "ET", "-d", "desc", "-j"}},
		{args: []string{"issue", "add", "ET", "First", "-b", "-", "-j"}, stdin: "body\n"},
		{args: []string{"issue", "ls", "ET", "-j"}},
		{args: []string{"issue", "ls", "-j", "--all"}},
		{args: []string{"issue", "ls", "ET", "-q", "nothing", "-j"}},
		{args: []string{"issue", "start", "ET-1", "-j"}},
		{args: []string{"issue", "set", "ET-1", "-t", "Renamed", "-j"}},
		{args: []string{"comment", "ET-1", "hi", "-a", "bob", "-j"}},
		{args: []string{"issue", "show", "ET-1", "-j"}},
		{args: []string{"adr", "add", "ET", "Decide", "-b", "-", "-j"}, stdin: "why\n"},
		{args: []string{"adr", "ls", "ET", "-j"}},
		{args: []string{"adr", "ls", "ET", "-a", "-q", "nothing", "-j"}},
		{args: []string{"adr", "set", "ET-ADR-1", "-s", "superseded", "-j"}},
		{args: []string{"adr", "show", "ET-ADR-1", "-j"}},
	}
	for i := range steps {
		steps[i].jsonOut = true
		steps[i].notOut = []string{"created project", "created ET-", "updated project", "commented on", "REF ", "KEY ", "created ET-ADR", "ET-ADR-1 ["}
	}
	runSteps(t, steps)

	decode := func(v any, args ...string) {
		t.Helper()
		code, out, errOut := runCLI(t, "", args...)
		if code != 0 {
			t.Fatalf("%q: exit %d: %s", args, code, errOut)
		}
		if err := json.Unmarshal([]byte(out), v); err != nil {
			t.Fatalf("%q: %v\n%s", args, err, out)
		}
	}
	var is store.Issue
	decode(&is, "issue", "show", "ET-1", "-j")
	if is.Ref != "ET-1" || is.Title != "Renamed" || is.Status != "in_progress" || is.Body != "body" ||
		len(is.Comments) != 1 || is.Comments[0].Author != "bob" || is.Comments[0].Body != "hi" {
		t.Errorf("issue show -j = %+v", is)
	}
	var list []store.Issue
	decode(&list, "issue", "ls", "ET", "-q", "nothing", "-j")
	if list == nil || len(list) != 0 {
		t.Errorf("empty issue ls -j = %#v, want []", list)
	}
	var a store.ADR
	decode(&a, "adr", "show", "ET-ADR-1", "-j")
	if a.Ref != "ET-ADR-1" || a.Project != "ET" || a.Title != "Decide" || a.Status != "superseded" || a.Body != "why" {
		t.Errorf("adr show -j = %+v", a)
	}
	var adrs []store.ADR
	decode(&adrs, "adr", "ls", "ET", "-j")
	if adrs == nil || len(adrs) != 0 {
		t.Errorf("adr ls -j with only a superseded ADR = %#v, want []", adrs)
	}
	var ps []store.Project
	decode(&ps, "project", "ls", "-j")
	if len(ps) != 2 || ps[0].Key != "EPIC" || ps[1].Key != "ET" || ps[1].Name != "Tracker" || ps[1].Description != "desc" {
		t.Errorf("project ls -j = %+v", ps)
	}

	runCLI(t, "", "project", "add", "TMP")
	if code, out, errOut := runCLI(t, "", "project", "rm", "TMP", "-j"); code != 0 || errOut != "" || out != "{}\n" {
		t.Errorf("project rm -j: exit %d, stdout %q, stderr %q; want stdout \"{}\\n\"", code, out, errOut)
	}
}

func TestUnixSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "t.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: newTestHandler(t), ConnContext: server.ConnContext}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	t.Setenv("TRACKER_URL", "unix://"+sock)
	t.Setenv("TRACKER_AUTHOR", "tester")

	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{args: []string{"issue", "add", "ET", "Over a socket"}, out: []string{"created ET-1: Over a socket"}},
		{args: []string{"comment", "ET-1", "hi"}, out: []string{"commented on ET-1"}},
		{args: []string{"issue", "show", "ET-1"}, out: []string{"Over a socket", "--- tester at ", "hi"}},
		{args: []string{"issue", "show", "ET-2"}, code: 1, errHas: "not found: issue ET-2"},
	})
}

func TestRepoKey(t *testing.T) {
	startTestServer(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main", ".git", "config"),
		"[remote \"origin\"]\n\turl = git@github.com:org/Embedded-Tracker.git\n")
	wtGit := filepath.Join(root, "main", ".git", "worktrees", "wt")
	writeFile(t, filepath.Join(wtGit, "commondir"), "../..\n")
	writeFile(t, filepath.Join(root, "wt", ".git"), "gitdir: "+wtGit+"\n")
	writeFile(t, filepath.Join(root, "other", ".git", "config"), "[core]\n")

	runSteps(t, []step{
		{args: []string{"project", "add", "ROAD", "embedded-tracker", "--kind", "epic"}, out: []string{"created project ROAD"}},
		{args: []string{"project", "add", "ET", "embedded-tracker"}, out: []string{"created project ET"}},
		{args: []string{"project", "add", "OPS"}, out: []string{"created project OPS"}},
		{args: []string{"issue", "add", "OPS", "Elsewhere"}, out: []string{"created OPS-1"}},
		{name: "outside a repo ls lists every project", args: []string{"issue", "ls"},
			out: []string{"OPS-1"}},
		{args: []string{"issue", "done", "OPS-1"}, out: []string{"OPS-1 [done]"}},
		{args: []string{"issue", "add", "OPS", "Newest"}, out: []string{"created OPS-2"}},
		{name: "outside a repo prune covers every project", args: []string{"issue", "prune", "--days", "0", "-n"},
			out: []string{"would prune OPS-1"}, nLines: 1},
		{args: []string{"issue", "reopen", "OPS-1"}, out: []string{"OPS-1 [open]"}},
		{name: "outside a repo add needs KEY", args: []string{"issue", "add", "Title"},
			code: 2, errHas: "issue add: no KEY given, and not in a git repository"},
	})

	t.Chdir(filepath.Join(root, "main"))
	runSteps(t, []step{
		{name: "add in checkout", args: []string{"issue", "add", "In the checkout"}, out: []string{"created ET-1: In the checkout"}},
		{name: "ls in checkout", args: []string{"issue", "ls"}, out: []string{"ET-1"}, notOut: []string{"OPS-1"}, nLines: 2},
		{name: "explicit KEY", args: []string{"issue", "ls", "OPS"}, out: []string{"OPS-1", "OPS-2"}, nLines: 3},
		{name: "adr add", args: []string{"adr", "add", "Use SQLite"}, out: []string{"created ET-ADR-1"}},
		{name: "project show", args: []string{"project", "show"}, out: []string{"ET  embedded-tracker"}},
		{args: []string{"issue", "add", "EPIC", "Big", "-j"}, jsonOut: true},
		{args: []string{"issue", "set", "OPS-1", "--epic", "EPIC-1"}, out: []string{"OPS-1"}},
		{name: "--epic spans projects", args: []string{"issue", "ls", "--epic", "EPIC-1"}, out: []string{"OPS-1"}, nLines: 2},
	})

	t.Chdir(filepath.Join(root, "wt"))
	runSteps(t, []step{
		{name: "add in worktree", args: []string{"i", "add", "In a worktree"}, out: []string{"created ET-2: In a worktree"}},
		{name: "ls in worktree", args: []string{"i", "ls"}, out: []string{"ET-1", "ET-2"}, nLines: 3},
		{name: "adr ls", args: []string{"adr", "ls"}, out: []string{"ET-ADR-1"}, nLines: 2},
		{name: "prune", args: []string{"i", "prune", "-n"}, out: []string{"nothing to prune"}},
	})

	t.Chdir(filepath.Join(root, "other"))
	noProject := `no project for repository "other"; add one with: et project add KEY "other"`
	runSteps(t, []step{
		{name: "ls without project", args: []string{"issue", "ls"}, code: 2, errHas: noProject},
		{name: "add without project", args: []string{"issue", "add", "x"}, code: 2, errHas: noProject},
		{name: "show without project", args: []string{"project", "show"}, code: 2, errHas: noProject},
		{name: "explicit KEY still works", args: []string{"issue", "ls", "OPS"}, out: []string{"OPS-1"}},
	})
}

func TestLeaseStaleDisplay(t *testing.T) {
	startTestServer(t)
	runSteps(t, []step{
		{args: []string{"project", "add", "ET"}, out: []string{"created project ET"}},
		{args: []string{"issue", "add", "ET", "Stale task"}, out: []string{"created ET-1"}},
		{args: []string{"issue", "claim", "ET-1", "--as", "alice", "--ttl", "10ms"},
			out: []string{"ET-1 [in_progress] claimed by alice"}},
	})
	time.Sleep(25 * time.Millisecond)
	runSteps(t, []step{
		{name: "ls marks stale", args: []string{"issue", "ls", "ET"},
			out: []string{"in_progress (stale)", "alice (expired"}},
		{name: "show marks stale", args: []string{"issue", "show", "ET-1"},
			out: []string{"status: in_progress (stale)", "lease: alice (expired"}},
		{name: "reclaim after expiry", args: []string{"issue", "claim", "ET-1", "--as", "bob", "--ttl", "1h"},
			out: []string{"ET-1 [in_progress] claimed by bob"}},
	})
}
