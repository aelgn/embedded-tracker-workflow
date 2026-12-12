package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestServiceInstallValidatesFirst checks that `et install` and
// `et install service` reject bad service flags before copying et to
// PREFIX/bin, so a typo doesn't leave a half-done install.
func TestServiceInstallValidatesFirst(t *testing.T) {
	bad := []struct {
		flags []string
		want  string
	}{
		{[]string{"--socket", "relative.sock"}, "must be absolute"},
		{[]string{"--socket", "/tmp/a\nb.sock"}, "cannot be written"},
		{[]string{"--allow", "10.0.0.0/99"}, "--allow"},
		{[]string{"--allow", "127.0.0.1, nope"}, `allow entry "nope"`},
		{[]string{"--prune-days", "-1"}, "--prune-days"},
		{[]string{"--prune-days", "soon"}, "--prune-days"},
		{[]string{"--update-check", "-1h"}, "--update-check"},
		{[]string{"--update-check", "daily"}, "--update-check"},
	}
	for _, cmd := range [][]string{{"install"}, {"install", "service"}} {
		for _, b := range bad {
			prefix := t.TempDir()
			args := append(append(append([]string{}, cmd...), "--prefix", prefix), b.flags...)
			code, _, stderr := runCLI(t, "", args...)
			if code != 2 || !strings.Contains(stderr, b.want) {
				t.Errorf("%q: exit %d, want 2 with %q; stderr:\n%s", args, code, b.want, stderr)
			}
			if _, err := os.Stat(filepath.Join(prefix, "bin", "et")); !os.IsNotExist(err) {
				t.Errorf("%q: et was installed despite the bad flag (stat: %v)", args, err)
			}
		}
	}
}

func TestServiceOptsValidateAccepts(t *testing.T) {
	for _, o := range []serviceOpts{
		{},
		{socket: "/run/user/1000/et.sock", allow: []string{"10.9.0.0/16, 192.168.1.50", "10.1.2.3"}},
		{allow: []string{"all"}},
	} {
		if err := o.validate(); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// TestServiceAllowRepeatable checks that --allow can be given more than
// once, like on `et serve`, and that every value reaches ExecStart.
func TestServiceAllowRepeatable(t *testing.T) {
	fs := flag.NewFlagSet("service install", flag.ContinueOnError)
	o := &serviceOpts{bin: "/usr/bin/et"}
	o.bindFlags(fs, unitFlags())
	if err := fs.Parse([]string{"--allow", "10.0.0.0/8", "--allow", "192.168.1.5,10.9.0.0/16"}); err != nil {
		t.Fatal(err)
	}
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	_, svc, err := o.units()
	if err != nil {
		t.Fatal(err)
	}
	if want := "ExecStart=/usr/bin/et serve --allow 10.0.0.0/8,192.168.1.5,10.9.0.0/16\n"; !strings.Contains(svc, want) {
		t.Errorf("service unit lacks %q:\n%s", want, svc)
	}

	// A bad value is caught even when an earlier one is fine.
	o.allow = append(o.allow, "nope")
	if err := o.validate(); err == nil || !strings.Contains(err.Error(), `allow entry "nope"`) {
		t.Errorf("validate with a bad second --allow: %v", err)
	}
}

// TestServiceSocketPath checks that install health-checks the socket the
// unit listens on (%t, the systemd manager's runtime directory) even when
// our own XDG_RUNTIME_DIR is unset, as under sudo or a bare ssh session.
func TestServiceSocketPath(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	stub := func(out string, err error) {
		old := systemdEnv
		systemdEnv = func() ([]byte, error) { return []byte(out), err }
		t.Cleanup(func() { systemdEnv = old })
	}

	o := &serviceOpts{bin: "/et"}
	sockUnit, _, err := o.units()
	if err != nil {
		t.Fatal(err)
	}
	stub("HOME=/home/u\nXDG_RUNTIME_DIR=/run/user/1234\nPATH=/usr/bin\n", nil)
	want := strings.ReplaceAll("%t/"+socketRel, "%t", "/run/user/1234")
	if !strings.Contains(sockUnit, "ListenStream=%t/"+socketRel+"\n") {
		t.Fatalf("socket unit does not listen at %%t/%s:\n%s", socketRel, sockUnit)
	}
	if got := o.socketPath(); got != want {
		t.Errorf("socketPath = %q, want the unit's %q", got, want)
	}

	stub("", os.ErrNotExist)
	if got, want := o.socketPath(), fmt.Sprintf("/run/user/%d/%s", os.Getuid(), socketRel); got != want {
		t.Errorf("socketPath without the manager's env = %q, want %q", got, want)
	}

	o.socket = "/srv/et.sock"
	if got := o.socketPath(); got != o.socket {
		t.Errorf("socketPath with --socket = %q, want %q", got, o.socket)
	}
}

// TestServiceDataDir checks that the uninstall message names the database
// the unit opens: the default under the systemd manager's XDG_DATA_HOME
// (else its HOME), not ours, falling back to ours only when the manager
// doesn't answer. The --db help says so statically, without asking the
// manager, since flags are registered on every parse.
func TestServiceDataDir(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/data/ours")
	old := systemdEnv
	t.Cleanup(func() { systemdEnv = old })
	check := func(name, wantDir string) {
		t.Helper()
		if got, want := leftInPlaceMsg(), "(default "+wantDir+"/)"; !strings.Contains(got, want) {
			t.Errorf("%s: uninstall message = %q, want it to contain %q", name, got, want)
		}
	}

	systemdEnv = func() ([]byte, error) {
		t.Error("flag registration asked the systemd manager")
		return nil, os.ErrNotExist
	}
	fs := flag.NewFlagSet("service install", flag.ContinueOnError)
	(&serviceOpts{}).bindFlags(fs, unitFlags())
	if got, want := fs.Lookup("db").Usage, "the systemd manager's $XDG_DATA_HOME"; !strings.Contains(got, want) {
		t.Errorf("--db help = %q, want it to contain %q", got, want)
	}

	systemdEnv = func() ([]byte, error) {
		return []byte("HOME=/home/u\nXDG_DATA_HOME=/data/manager\n"), nil
	}
	check("manager's XDG_DATA_HOME", "/data/manager/embedded-tracker")

	systemdEnv = func() ([]byte, error) { return []byte("HOME=/home/u\n"), nil }
	check("manager's HOME", "/home/u/.local/share/embedded-tracker")

	systemdEnv = func() ([]byte, error) { return nil, os.ErrNotExist }
	check("no manager", "/data/ours/embedded-tracker")
}

// TestRequireSystemd checks that the systemd check goes through the
// stubbable systemdEnv, so tests never ask the real user manager.
func TestRequireSystemd(t *testing.T) {
	old := systemdEnv
	t.Cleanup(func() { systemdEnv = old })

	systemdEnv = func() ([]byte, error) { return nil, os.ErrNotExist }
	if err := requireSystemd(); err == nil || err.Error() != noSystemdMsg {
		t.Errorf("requireSystemd without a manager = %v, want noSystemdMsg", err)
	}
	systemdEnv = func() ([]byte, error) { return []byte("HOME=/home/u\n"), nil }
	if err := requireSystemd(); err != nil {
		t.Errorf("requireSystemd with a manager = %v", err)
	}
}

// TestServicePrefixOnlyForInstall checks that only `et install` takes
// --prefix; the other setup commands reject it rather than ignore it.
func TestServicePrefixOnlyForInstall(t *testing.T) {
	for _, args := range [][]string{{"install", "agents"}, {"uninstall"}, {"service", "status"}, {"service", "start"}, {"service", "stop"}, {"service", "restart"}, {"service", "logs"}} {
		args := append(args, "--prefix", "x")
		code, _, stderr := runCLI(t, "", args...)
		if code != 2 || !strings.Contains(stderr, "flag provided but not defined: -prefix") {
			t.Errorf("%q: exit %d, want 2 with an undefined flag; stderr:\n%s", args, code, stderr)
		}
	}
}

func TestUnits(t *testing.T) {
	o := &serviceOpts{bin: "/home/u/my bin/et", addr: "0.0.0.0:7878", db: "/data/t.db", allow: []string{"10.0.0.0/8"}, hosts: []string{"tracker.lan", "devbox.lan"}, pruneDays: "30", updateCheck: "12h"}
	sock, svc, err := o.units()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ListenStream=%t/embedded-tracker/tracker.sock\n",
		"ListenStream=0.0.0.0:7878\n",
		"SocketMode=0666\n",
		"WantedBy=sockets.target\n",
	} {
		if !strings.Contains(sock, want) {
			t.Errorf("socket unit lacks %q:\n%s", want, sock)
		}
	}
	for _, want := range []string{
		`ExecStart="/home/u/my bin/et" serve --db /data/t.db --allow 10.0.0.0/8 --host tracker.lan,devbox.lan --prune-days 30 --update-check 12h` + "\n",
		"Requires=embedded-tracker.socket\n",
	} {
		if !strings.Contains(svc, want) {
			t.Errorf("service unit lacks %q:\n%s", want, svc)
		}
	}

	o = &serviceOpts{bin: "/et", socket: "/run/x.sock"}
	sock, _, _ = o.units()
	if strings.Count(sock, "ListenStream=") != 1 || !strings.Contains(sock, "ListenStream=/run/x.sock\n") {
		t.Errorf("socket-only unit:\n%s", sock)
	}

	// ListenStream= expands specifiers but takes quotes and backslashes
	// literally, so only '%' is escaped.
	o = &serviceOpts{bin: "/et", socket: `/run/100%t "my" \dir/x.sock`}
	sock, _, err = o.units()
	if want := `ListenStream=/run/100%%t "my" \dir/x.sock` + "\n"; err != nil || !strings.Contains(sock, want) {
		t.Errorf("escaped socket path: err %v, want %q in:\n%s", err, want, sock)
	}
	long := "/" + strings.Repeat("d", maxSocketPath()-1)
	o = &serviceOpts{bin: "/et", socket: long}
	if _, _, err := o.units(); err != nil {
		t.Errorf("socket path of %d bytes: %v", len(long), err)
	}
	for _, bad := range []string{"/run/a\nb.sock", "/run/x.sock ", `/run/x\`, "run/x.sock", "7878", long + "x"} {
		o = &serviceOpts{bin: "/et", socket: bad}
		if _, _, err := o.units(); err == nil {
			t.Errorf("socket %q: expected error", bad)
		}
	}
}

// Only a change outside comments restarts the socket, which would strand
// the sandboxes that have it mounted.
func TestUnitSettings(t *testing.T) {
	a := "# Written by old et\n[Socket]\nListenStream=x\n"
	b := "# Written by et; re-run it\n  ; note\n[Socket]\nListenStream=x\n"
	if unitSettings(a) != unitSettings(b) {
		t.Error("a comment-only change counts as a change")
	}
	if unitSettings(a) == unitSettings(a+"ListenStream=y\n") {
		t.Error("a new listener doesn't count as a change")
	}
}
