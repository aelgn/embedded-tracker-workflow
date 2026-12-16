package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/server"
	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

const unitName = "embedded-tracker"

// goos is runtime.GOOS; a variable so tests can exercise each backend.
var goos = runtime.GOOS

// launchd reports whether the service is a launchd agent (macOS) rather
// than systemd user units.
func launchd() bool { return goos == "darwin" }

// The systemd units `et install service` writes.
const (
	socketUnit  = unitName + ".socket"
	serviceUnit = unitName + ".service"
)

// serviceOpts configures the service `et install service` writes: systemd
// units, or a launchd agent on macOS.
type serviceOpts struct {
	bin    string // installed et binary the service runs
	addr   string // TCP ListenStream ("" disables TCP)
	socket string // unix ListenStream; "" means the default under %t
	db     string
	allow  []string // extra --allow values, each comma-separated
	hosts  []string // extra trusted Host names
	// pruneDays is --prune-days for et serve; "" leaves serve's default.
	pruneDays string
	// updateCheck is --update-check for et serve; "" leaves serve's default.
	updateCheck string
}

// unitFlags returns the flags that `et install` writes into the units.
func unitFlags() []flagSpec {
	return append([]flagSpec{
		{
			long: "addr", value: true, def: defaultAddr,
			desc: "TCP listen address", help: `TCP listen address ("" disables TCP)`,
		},
		{
			long: "socket", short: "s", value: true, file: true,
			desc: "unix socket path", help: "unix socket path (default " + socketHelpDefault() + ")",
		},
		{
			long: "db", short: "d", value: true, file: true, desc: "SQLite database path",
			help: dbHelp(),
		},
		{
			long: "prune-days", value: true, desc: "prune age in days",
			help: "daily, delete done/closed issues not updated for this many days (0 disables; default " + strconv.Itoa(defaultPruneDays) + ")",
		},
		{
			long: "update-check", value: true, desc: "update check interval",
			help: "check GitHub for newer releases on this interval (0 disables; default " + defaultUpdateCheck + ")",
		},
	}, accessFlags...)
}

// dbHelp is the help for `et install --db`. systemd units resolve the
// default in the user manager's environment; the launchd agent is given
// the path the CLI resolves.
func dbHelp() string {
	if launchd() {
		return "SQLite database path (default $XDG_DATA_HOME (else ~/.local/share)/embedded-tracker/tracker.db)"
	}
	return "SQLite database path (default: the systemd manager's $XDG_DATA_HOME (else ~/.local/share)/embedded-tracker/tracker.db)"
}

// bindFlags registers specs on fs like the package's bindFlags, keeping
// the unit flags in o when specs has them.
func (o *serviceOpts) bindFlags(fs *flag.FlagSet, specs []flagSpec) *flagValues {
	// Only et install takes the unit flags.
	if !hasFlag(specs, "addr") {
		return bindFlags(fs, specs, nil)
	}
	vars := map[string]any{
		"addr":         &o.addr,
		"socket":       &o.socket,
		"db":           &o.db,
		"prune-days":   &o.pruneDays,
		"update-check": &o.updateCheck,
		"allow": func(v string) error {
			o.allow = append(o.allow, v)
			return nil
		},
		"host": appendHosts(&o.hosts),
	}
	return bindFlags(fs, specs, vars)
}

// socketPath is where the unix socket ends up on this host: --socket, or
// the unit's default %t/embedded-tracker/tracker.sock (under launchd, the
// CLI's default socket).
func (o *serviceOpts) socketPath() string {
	if o.socket != "" {
		return o.socket
	}
	if launchd() {
		return defaultSocketPath()
	}
	return filepath.Join(unitRuntimeDir(), filepath.FromSlash(socketRel))
}

// systemdEnv returns the systemd user manager's environment, one VAR=value
// per line. A variable so tests can stub it.
var systemdEnv = func() ([]byte, error) {
	return exec.Command("systemctl", "--user", "show-environment").Output()
}

// managerEnv returns the systemd user manager's environment, which the
// units run in, and false if the manager doesn't answer.
func managerEnv() (map[string]string, bool) {
	out, err := systemdEnv()
	if err != nil {
		return nil, false
	}
	vars := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			vars[k] = v
		}
	}
	return vars, true
}

// unitRuntimeDir is what systemd expands %t to in user units: the
// manager's XDG_RUNTIME_DIR, which can differ from ours (it is unset under
// sudo or a bare ssh session), or /run/user/<uid> if the manager doesn't
// say.
func unitRuntimeDir() string {
	if vars, _ := managerEnv(); vars["XDG_RUNTIME_DIR"] != "" {
		return vars["XDG_RUNTIME_DIR"]
	}
	return fmt.Sprintf("/run/user/%d", os.Getuid())
}

// unitDBPath is the database the service opens without --db:
// store.DefaultPath() as resolved in the manager's environment, whose
// XDG_DATA_HOME can differ from ours (set in a shell rc only, or the
// reverse). If the manager doesn't answer, it falls back to ours.
func unitDBPath() string {
	if launchd() {
		return store.DefaultPath()
	}
	vars, ok := managerEnv()
	if !ok {
		return store.DefaultPath()
	}
	dir := vars["XDG_DATA_HOME"]
	if dir == "" {
		home := vars["HOME"]
		if home == "" {
			home = homeDir()
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return store.PathIn(dir)
}

var socketUnitTmpl = template.Must(template.New("socket").Parse(`# Written by et; re-run 'et install service' instead of editing.
[Unit]
Description=embedded-tracker local issue tracker (sockets)

[Socket]
ListenStream={{.Socket}}
{{- if .Addr}}
ListenStream={{.Addr}}
{{- end}}
SocketMode=0666
DirectoryMode=0755

[Install]
WantedBy=sockets.target
`))

var serviceUnitTmpl = template.Must(template.New("service").Parse(`# Written by et; re-run 'et install service' instead of editing.
[Unit]
Description=embedded-tracker local issue tracker
Requires={{.Name}}.socket
After={{.Name}}.socket

[Service]
ExecStart={{.ExecStart}}
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`))

// validate checks the flags that units() would otherwise only reject after
// installBinary has copied et into place, and --allow, which only `et serve`
// parses, so a bad value would crash-loop the service. --host is already
// checked as it is parsed.
func (o *serviceOpts) validate() error {
	if o.socket != "" {
		if _, err := listenPath(o.socket); err != nil {
			return usageErr("--socket: %v", err)
		}
	}
	if _, err := server.ParseAllow(o.allowSpec()); err != nil {
		return usageErr("--allow: %v", err)
	}
	if o.pruneDays != "" {
		if _, err := parsePruneDays(o.pruneDays); err != nil {
			return usageErr("%v", err)
		}
	}
	if o.updateCheck != "" {
		if _, err := parseUpdateCheck(o.updateCheck); err != nil {
			return usageErr("%v", err)
		}
	}
	return nil
}

// allowSpec joins the --allow values into the one comma-separated list
// `et serve --allow` takes.
func (o *serviceOpts) allowSpec() string {
	return strings.Join(o.allow, ",")
}

// units renders the .socket and .service unit files.
func (o *serviceOpts) units() (socket, service string, err error) {
	sockPath := "%t/" + socketRel
	if o.socket != "" {
		if sockPath, err = listenPath(o.socket); err != nil {
			return "", "", err
		}
	}
	execStart := []string{systemdQuote(o.bin), "serve"}
	if o.db != "" {
		execStart = append(execStart, "--db", systemdQuote(o.db))
	}
	if allow := o.allowSpec(); allow != "" {
		execStart = append(execStart, "--allow", systemdQuote(allow))
	}
	if len(o.hosts) > 0 {
		execStart = append(execStart, "--host", systemdQuote(strings.Join(o.hosts, ",")))
	}
	if o.pruneDays != "" {
		execStart = append(execStart, "--prune-days", o.pruneDays)
	}
	if o.updateCheck != "" {
		execStart = append(execStart, "--update-check", systemdQuote(o.updateCheck))
	}
	var sb, vb strings.Builder
	if err := socketUnitTmpl.Execute(&sb, map[string]string{"Socket": sockPath, "Addr": o.addr}); err != nil {
		return "", "", err
	}
	if err := serviceUnitTmpl.Execute(&vb, map[string]string{"Name": unitName, "ExecStart": strings.Join(execStart, " ")}); err != nil {
		return "", "", err
	}
	return sb.String(), vb.String(), nil
}

// systemdQuote quotes s for an ExecStart= line if it needs it.
func systemdQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\$%;") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`, `%`, `%%`)
	return `"` + r.Replace(s) + `"`
}

// listenPath escapes a user-supplied socket path for a ListenStream= line.
// systemd expands specifiers there but applies no quoting or backslash
// escapes, so only '%' needs doubling; characters the unit file syntax
// can't carry (newlines, edge whitespace, a trailing line-continuation
// backslash) are rejected. So are relative paths, which systemd would read
// as a port or address, and paths too long for a unix socket address.
func listenPath(p string) (string, error) {
	if strings.ContainsAny(p, "\n\r") || strings.TrimSpace(p) != p || strings.HasSuffix(p, `\`) {
		return "", fmt.Errorf("socket path %q cannot be written to a systemd unit", p)
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("socket path %q must be absolute", p)
	}
	if max := maxSocketPath(); len(p) > max {
		return "", fmt.Errorf("socket path %q is %d bytes; unix sockets allow at most %d", p, len(p), max)
	}
	return strings.ReplaceAll(p, "%", "%%"), nil
}

// maxSocketPath is the longest unix socket path the OS accepts: sun_path
// is 108 bytes on Linux and 104 on macOS, including the terminating NUL.
func maxSocketPath() int {
	if goos == "darwin" {
		return 103
	}
	return 107
}

func unitDir() string {
	return filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(homeDir(), ".config")), "systemd", "user")
}

// serviceSubs are the subcommands of `et service`.
var serviceSubs = []string{"status", "start", "stop", "restart", "logs"}

func (e *env) service(args []string) error {
	if len(args) == 0 {
		return missingSub("service")
	}
	if isHelp(args[0]) {
		return helpErr("service")
	}
	fs := flag.NewFlagSet("service "+args[0], flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageErr("service %s: unexpected argument %q", args[0], pos[0])
	}

	if !slices.Contains(serviceSubs, args[0]) {
		return usageErr("service: unknown subcommand %q", args[0])
	}
	if launchd() {
		return e.launchdService(args[0])
	}
	switch args[0] {
	case "status":
		return e.run("systemctl", "--user", "status", "--no-pager", socketUnit, serviceUnit)
	case "start":
		return e.run("systemctl", "--user", "start", socketUnit, serviceUnit)
	case "stop":
		return e.run("systemctl", "--user", "stop", socketUnit, serviceUnit)
	case "restart":
		return e.run("systemctl", "--user", "restart", serviceUnit)
	case "logs":
		return e.run("journalctl", "--user", "-u", unitName, "-f")
	}
	return usageErr("service: unknown subcommand %q", args[0])
}

// run runs a command with the CLI's stdout/stderr.
func (e *env) run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = e.stdin, e.stdout, e.stderr
	return cmd.Run()
}

// systemctl runs `systemctl --user ARGS` and includes its output in the error.
func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

const noSystemdMsg = `systemd user session not available ('systemctl --user' failed).
On WSL2, enable systemd: add the following to /etc/wsl.conf, then run
'wsl --shutdown' from Windows and reopen the distro:

  [boot]
  systemd=true

Without systemd, 'et install agents' still installs the skills`

// requireSystemd fails with noSystemdMsg unless a systemd user session
// answers.
func requireSystemd() error {
	if _, err := systemdEnv(); err != nil {
		return errors.New(noSystemdMsg)
	}
	return nil
}

func (e *env) serviceInstall(o *serviceOpts) error {
	if launchd() {
		return e.launchdInstall(o)
	}
	if err := requireSystemd(); err != nil {
		return err
	}
	socket, service, err := o.units()
	if err != nil {
		return err
	}
	dir := unitDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	socketChanged := false
	for _, u := range []struct{ name, body string }{
		{socketUnit, socket},
		{serviceUnit, service},
	} {
		path := filepath.Join(dir, u.name)
		old, err := os.ReadFile(path)
		if err == nil && string(old) == u.body {
			continue
		}
		if err := writeFileAtomic(path, []byte(u.body), 0o644); err != nil {
			return err
		}
		// A comment-only change mustn't restart the socket.
		if u.name == socketUnit && (err != nil || unitSettings(string(old)) != unitSettings(u.body)) {
			socketChanged = true
		}
		fmt.Fprintf(e.stdout, "wrote %s\n", path)
	}

	// Recreating the socket would strand sandboxes that have it bind-mounted,
	// so the socket unit is only (re)started when it's new or changed;
	// otherwise restarting the service is enough to pick up a new binary.
	steps := [][]string{{"daemon-reload"}}
	if socketChanged || systemctl("is-active", "--quiet", socketUnit) != nil {
		// A server started by hand (or by an older, non-activated unit)
		// may hold the socket path; stop it so systemd can bind it.
		steps = append(steps,
			[]string{"stop", serviceUnit},
			[]string{"enable", socketUnit},
			[]string{"restart", socketUnit},
			[]string{"start", serviceUnit})
	} else {
		steps = append(steps,
			[]string{"enable", socketUnit},
			[]string{"restart", serviceUnit})
	}
	for _, s := range steps {
		if err := systemctl(s...); err != nil {
			return err
		}
	}
	if err := exec.Command("loginctl", "enable-linger", os.Getenv("USER")).Run(); err != nil {
		fmt.Fprintf(e.stderr, "warning: 'loginctl enable-linger' failed; the service only runs while you're logged in\n")
	}

	sock := o.socketPath()
	if err := waitHealthy("unix://"+sock, 5*time.Second); err != nil {
		return fmt.Errorf("%s did not answer its health check (%v); check: journalctl --user -u %s", unitName, err, unitName)
	}
	fmt.Fprintf(e.stdout, "%s is running (socket-activated; restarts keep the socket)\n", unitName)
	fmt.Fprintf(e.stdout, "  socket:  %s\n", sock)
	fmt.Fprintf(e.stdout, "  tcp:     %s\n", orOff(o.addr))
	fmt.Fprintf(e.stdout, "  logs:    et service logs\n")
	fmt.Fprintf(e.stdout, "  status:  et service status\n")
	return nil
}

func (e *env) serviceUninstall() error {
	if launchd() {
		return e.launchdUninstall()
	}
	if err := requireSystemd(); err != nil {
		return err
	}
	// Best effort: the units may already be stopped, disabled or gone.
	_ = systemctl("disable", "--now", socketUnit, serviceUnit)
	for _, name := range []string{socketUnit, serviceUnit} {
		path := filepath.Join(unitDir(), name)
		if err := os.Remove(path); err == nil {
			fmt.Fprintf(e.stdout, "removed %s\n", path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	return nil
}

// unitSettings is unit without its comment lines.
func unitSettings(unit string) string {
	var b strings.Builder
	for line := range strings.Lines(unit) {
		if t := strings.TrimSpace(line); !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, ";") {
			b.WriteString(line)
		}
	}
	return b.String()
}

// leftInPlaceMsg names what `et uninstall` keeps.
func leftInPlaceMsg() string {
	return "left in place: the et binary, the database (default " + filepath.Dir(unitDBPath()) + "/) and the settings in " + installConfigPath()
}

func orOff(s string) string {
	if s == "" {
		return "off"
	}
	return s
}
