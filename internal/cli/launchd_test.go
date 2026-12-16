package cli

import (
	"encoding/xml"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// onMacOS runs the rest of the test as if on macOS, with a fresh HOME.
func onMacOS(t *testing.T) string {
	t.Helper()
	old := goos
	goos = "darwin"
	t.Cleanup(func() { goos = old })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	return home
}

func TestLaunchdDefaults(t *testing.T) {
	home := onMacOS(t)
	sock := filepath.Join(home, ".local", "state", "embedded-tracker", "tracker.sock")
	if got := defaultSocketPath(); got != sock {
		t.Errorf("defaultSocketPath = %q, want %q", got, sock)
	}
	if got := (&serviceOpts{}).socketPath(); got != sock {
		t.Errorf("service socketPath = %q, want the CLI's default %q", got, sock)
	}
	if got, want := sandboxSocketSpec(""), sock+":"+containerSocket+"=TRACKER_SOCKET"; got != want {
		t.Errorf("sandbox spec = %q, want %q", got, want)
	}
	t.Setenv("XDG_STATE_HOME", "/state")
	if got, want := defaultSocketPath(), "/state/embedded-tracker/tracker.sock"; got != want {
		t.Errorf("with XDG_STATE_HOME, defaultSocketPath = %q, want %q", got, want)
	}
	t.Setenv("XDG_RUNTIME_DIR", "/run/x")
	if got, want := defaultSocketPath(), "/run/x/embedded-tracker/tracker.sock"; got != want {
		t.Errorf("with XDG_RUNTIME_DIR, defaultSocketPath = %q, want %q", got, want)
	}
	if got := maxSocketPath(); got != 103 {
		t.Errorf("maxSocketPath on macOS = %d, want 103", got)
	}
	if !strings.Contains(dbHelp(), "(default $XDG_DATA_HOME") || strings.Contains(dbHelp(), "systemd") {
		t.Errorf("--db help on macOS = %q", dbHelp())
	}
	if serviceInstalled() {
		t.Error("serviceInstalled with no plist = true")
	}
	if got, want := plistPath(), filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist"); got != want {
		t.Errorf("plistPath = %q, want %q", got, want)
	}
}

// plistDoc is enough of a property list to read the agent's back.
type plistDoc struct {
	Dict struct {
		Inner []byte `xml:",innerxml"`
	} `xml:"dict"`
}

func TestPlist(t *testing.T) {
	home := onMacOS(t)
	o := &serviceOpts{bin: "/Users/u/my bin/et", addr: "", db: "", allow: []string{"10.0.0.0/8"}, hosts: []string{"a.lan", "b<&>.lan"}, pruneDays: "30", updateCheck: "12h"}
	body, err := o.plist()
	if err != nil {
		t.Fatal(err)
	}
	var doc plistDoc
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("plist is not well-formed XML: %v\n%s", err, body)
	}
	// Reading the <string>s of ProgramArguments back undoes the escaping.
	dec := xml.NewDecoder(strings.NewReader(body))
	var strs []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "string" {
			var s string
			if err := dec.DecodeElement(&s, &se); err != nil {
				t.Fatal(err)
			}
			strs = append(strs, s)
		}
	}
	db := filepath.Join(home, ".local", "share", "embedded-tracker", "tracker.db")
	sock := filepath.Join(home, ".local", "state", "embedded-tracker", "tracker.sock")
	log := filepath.Join(home, "Library", "Logs", "embedded-tracker.log")
	want := []string{
		launchdLabel,
		"/Users/u/my bin/et", "serve", "--addr", "", "--socket", sock, "--db", db,
		"--allow", "10.0.0.0/8", "--host", "a.lan,b<&>.lan", "--prune-days", "30", "--update-check", "12h",
		log, log,
	}
	if !slices.Equal(strs, want) {
		t.Errorf("plist strings =\n%q\nwant\n%q", strs, want)
	}
	for _, s := range []string{"<key>RunAtLoad</key>\n\t<true/>", "<key>SuccessfulExit</key>\n\t\t<false/>", "b&lt;&amp;&gt;.lan"} {
		if !strings.Contains(body, s) {
			t.Errorf("plist lacks %q:\n%s", s, body)
		}
	}

	o = &serviceOpts{bin: "/et", addr: "0.0.0.0:3700", socket: "/s.sock", db: "/d.db"}
	if got, want := o.serveArgs(), []string{"/et", "serve", "--addr", "0.0.0.0:3700", "--socket", "/s.sock", "--db", "/d.db"}; !slices.Equal(got, want) {
		t.Errorf("serveArgs = %q, want %q", got, want)
	}
}

func TestLaunchdStatus(t *testing.T) {
	old := launchdPrint
	t.Cleanup(func() { launchdPrint = old })

	launchdPrint = func() ([]byte, error) { return nil, errors.New("Could not find service") }
	if j := launchdStatus(); j.loaded || j.running() || j.String() != "not loaded" {
		t.Errorf("unloaded job = %+v (%s)", j, j)
	}

	launchdPrint = func() ([]byte, error) {
		return []byte(`gui/501/com.github.bysse.embedded-tracker = {
	active count = 1
	path = /Users/u/Library/LaunchAgents/com.github.bysse.embedded-tracker.plist
	state = running
	program = /Users/u/.local/bin/et
	pid = 4242
	last exit code = (never exited)
	endpoints = {
		state = something else
	}
}
`), nil
	}
	if j := launchdStatus(); !j.running() || j.String() != "running (pid 4242)" {
		t.Errorf("running job = %+v (%s)", j, j)
	}

	launchdPrint = func() ([]byte, error) {
		return []byte("x = {\n\tstate = not running\n\tlast exit code = 1\n}\n"), nil
	}
	if j := launchdStatus(); j.running() || j.String() != "not running (last exit 1)" {
		t.Errorf("exited job = %+v (%s)", j, j)
	}
}

// TestLaunchdServiceNotInstalled checks that `et service` on macOS says
// the agent isn't installed, and still rejects unknown subcommands first.
func TestLaunchdServiceNotInstalled(t *testing.T) {
	onMacOS(t)
	code, _, stderr := runCLI(t, "", "service", "status")
	if code == 0 || !strings.Contains(stderr, "not installed; run 'et install service'") {
		t.Errorf("service status without a plist: exit %d, stderr:\n%s", code, stderr)
	}
	code, _, stderr = runCLI(t, "", "service", "bogus")
	if code != 2 || !strings.Contains(stderr, `unknown subcommand "bogus"`) {
		t.Errorf("service bogus: exit %d, stderr:\n%s", code, stderr)
	}
}
