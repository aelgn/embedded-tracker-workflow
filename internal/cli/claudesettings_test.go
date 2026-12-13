package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditSandboxSockets(t *testing.T) {
	const sock = "/Users/u/.local/state/embedded-tracker/tracker.sock"
	for _, c := range []struct {
		name, in string
		add      bool
		want     string // "" means unchanged
	}{
		{"missing file", "", true, `{
  "sandbox": {
    "network": {
      "allowUnixSockets": [
        "` + sock + `"
      ]
    }
  }
}
`},
		{"remove from missing file", "", false, ""},
		{"keeps other keys in order", `{"model": "opus", "sandbox": {"enabled": true}, "theme": "dark"}`, true, `{
  "model": "opus",
  "sandbox": {
    "enabled": true,
    "network": {
      "allowUnixSockets": [
        "` + sock + `"
      ]
    }
  },
  "theme": "dark"
}
`},
		{"already there", `{"sandbox":{"network":{"allowUnixSockets":["/other.sock","` + sock + `"]}}}`, true, ""},
		{"replaces an old default", `{"sandbox":{"network":{"allowUnixSockets":["/a.sock","/var/folders/x/T/embedded-tracker-501/tracker.sock"]}}}`, true, `{
  "sandbox": {
    "network": {
      "allowUnixSockets": [
        "/a.sock",
        "` + sock + `"
      ]
    }
  }
}
`},
		{"duplicate", `{"sandbox":{"network":{"allowUnixSockets":["` + sock + `","` + sock + `"]}}}`, true, `{
  "sandbox": {
    "network": {
      "allowUnixSockets": [
        "` + sock + `"
      ]
    }
  }
}
`},
		{"remove keeps others", `{"sandbox":{"network":{"allowUnixSockets":["/a.sock","` + sock + `"]}}}`, false, `{
  "sandbox": {
    "network": {
      "allowUnixSockets": [
        "/a.sock"
      ]
    }
  }
}
`},
		{"remove drops emptied objects", `{"model":"opus","sandbox":{"network":{"allowUnixSockets":["` + sock + `"]}}}`, false, `{
  "model": "opus"
}
`},
		{"remove keeps objects with other keys", `{"sandbox":{"enabled":true,"network":{"allowUnixSockets":["` + sock + `"]}}}`, false, `{
  "sandbox": {
    "enabled": true
  }
}
`},
		{"remove when absent", `{"sandbox": {}}`, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := editSandboxSockets([]byte(c.in), sock, c.add)
			if err != nil {
				t.Fatal(err)
			}
			want := c.want
			if want == "" {
				want = c.in
			}
			if string(got) != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}

	for _, in := range []string{`{not json`, `[]`, `{"a":1} {}`, `{"sandbox": 3}`, `{"sandbox":{"network":{"allowUnixSockets":"x"}}}`} {
		if _, err := editSandboxSockets([]byte(in), sock, true); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
}

func TestClaudeSandboxInstall(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".claude", "settings.json")
	const sock = "/s/embedded-tracker/tracker.sock"
	var out, errOut bytes.Buffer
	e := &env{stdout: &out, stderr: &errOut}

	if err := e.claudeSandboxUninstall(file, sock); err != nil || fileExists(file) {
		t.Fatalf("uninstall without a file: %v, exists %v", err, fileExists(file))
	}
	if err := e.claudeSandboxInstall(file, sock); err != nil {
		t.Fatal(err)
	}
	if r := claudeSandboxRow(file, sock); r.state != "socket allowed" || r.stale {
		t.Errorf("row after install: %+v", r)
	}
	if err := e.claudeSandboxInstall(file, sock); err != nil {
		t.Fatal(err)
	}
	if err := e.claudeSandboxUninstall(file, sock); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "{}\n" {
		t.Errorf("after uninstall: %q", b)
	}
	if r := claudeSandboxRow(file, sock); r.state != "socket not allowed" || !r.stale {
		t.Errorf("row after uninstall: %+v", r)
	}
	want := "allowed the et socket in Claude Code's sandbox (" + file + ")\n" +
		file + " is up to date\n" +
		"removed the et socket from Claude Code's sandbox (" + file + ")\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}

	// A file it can't parse is left alone with a warning.
	writeFile(t, file, "{broken")
	if err := e.claudeSandboxInstall(file, sock); err != nil || !strings.Contains(errOut.String(), "left "+file+" alone") {
		t.Errorf("broken file: %v, stderr %q", err, errOut.String())
	}
	if b, _ := os.ReadFile(file); string(b) != "{broken" {
		t.Errorf("broken file rewritten: %q", b)
	}
}

// TestInstallAgentsClaudeSandbox checks that only macOS gets the entry.
func TestInstallAgentsClaudeSandbox(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			old := goos
			goos = platform
			t.Cleanup(func() { goos = old })
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("PATH", "")
			if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, installConfigPath(), `{"socket": "/run/et/tracker.sock"}`)
			if code, out, errOut := runCLI(t, "", "install", "agents"); code != 0 {
				t.Fatalf("install: exit %d\n%s\n%s", code, out, errOut)
			}
			b, _ := os.ReadFile(defaultClaudeSettings())
			if got := strings.Contains(string(b), `"/run/et/tracker.sock"`); got != (platform == "darwin") {
				t.Errorf("settings.json:\n%s", b)
			}
			if code, out, errOut := runCLI(t, "", "uninstall", "agents"); code != 0 {
				t.Fatalf("uninstall: exit %d\n%s\n%s", code, out, errOut)
			}
			if b, _ := os.ReadFile(defaultClaudeSettings()); strings.Contains(string(b), "tracker.sock") {
				t.Errorf("after uninstall:\n%s", b)
			}
		})
	}
}
