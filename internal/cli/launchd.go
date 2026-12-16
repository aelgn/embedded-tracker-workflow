package cli

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

// On macOS the service is a launchd agent that runs `et serve` itself
// rather than a socket-activated pair of units: Docker Desktop forwards a
// bind-mounted socket by path, so a restart that recreates the socket
// doesn't strand running sandboxes (see ADR 0009).

// launchdLabel names the agent's job; its plist is launchdLabel.plist.
const launchdLabel = "com.github.bysse.embedded-tracker"

// maxLogSize is how large the agent's log may grow before et starts or
// restarts the service, which then moves it to <log>.1.
const maxLogSize = 10 << 20

func launchAgentsDir() string { return filepath.Join(homeDir(), "Library", "LaunchAgents") }

func plistPath() string { return filepath.Join(launchAgentsDir(), launchdLabel+".plist") }

func launchdLogPath() string { return filepath.Join(homeDir(), "Library", "Logs", unitName+".log") }

// launchdDomain is the per-user GUI domain agents run in.
func launchdDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func launchdTarget() string { return launchdDomain() + "/" + launchdLabel }

var plistTmpl = template.Must(template.New("plist").Funcs(template.FuncMap{"x": xmlEscape}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by et; re-run 'et install service' instead of editing. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>{{x .Label}}</string>
	<key>ProgramArguments</key>
	<array>
{{- range .Args}}
		<string>{{x .}}</string>
{{- end}}
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>StandardOutPath</key>
	<string>{{x .Log}}</string>
	<key>StandardErrorPath</key>
	<string>{{x .Log}}</string>
</dict>
</plist>
`))

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// serveArgs is the agent's command line. Unlike the systemd units, it
// spells out the socket and database: launchd agents don't see the
// shell's XDG variables, so the defaults are resolved here, where the CLI
// resolves them too.
func (o *serviceOpts) serveArgs() []string {
	args := []string{o.bin, "serve", "--addr", o.addr, "--socket", o.socketPath(), "--db", cmp.Or(o.db, store.DefaultPath())}
	if allow := o.allowSpec(); allow != "" {
		args = append(args, "--allow", allow)
	}
	if len(o.hosts) > 0 {
		args = append(args, "--host", strings.Join(o.hosts, ","))
	}
	if o.pruneDays != "" {
		args = append(args, "--prune-days", o.pruneDays)
	}
	if o.updateCheck != "" {
		args = append(args, "--update-check", o.updateCheck)
	}
	return args
}

// plist renders the agent's property list.
func (o *serviceOpts) plist() (string, error) {
	var b bytes.Buffer
	err := plistTmpl.Execute(&b, map[string]any{"Label": launchdLabel, "Args": o.serveArgs(), "Log": launchdLogPath()})
	return b.String(), err
}

// launchctl runs `launchctl ARGS` and includes its output in the error.
func launchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

// launchdJob is what `launchctl print` says of the agent.
type launchdJob struct {
	loaded   bool
	state    string // e.g. running, not running
	pid      string
	lastExit string
}

// launchdPrint asks launchd about the agent. A variable so tests can stub it.
var launchdPrint = func() ([]byte, error) {
	return exec.Command("launchctl", "print", launchdTarget()).Output()
}

func launchdStatus() launchdJob {
	out, err := launchdPrint()
	if err != nil {
		return launchdJob{}
	}
	j := launchdJob{loaded: true}
	for line := range strings.Lines(string(out)) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok {
			continue
		}
		// Nested blocks repeat some keys; the job's own come first.
		switch k {
		case "state":
			j.state = cmp.Or(j.state, v)
		case "pid":
			j.pid = cmp.Or(j.pid, v)
		case "last exit code":
			j.lastExit = cmp.Or(j.lastExit, v)
		}
	}
	return j
}

func (j launchdJob) String() string {
	switch {
	case !j.loaded:
		return "not loaded"
	case j.pid != "":
		return fmt.Sprintf("%s (pid %s)", cmp.Or(j.state, "unknown"), j.pid)
	case j.lastExit != "":
		return fmt.Sprintf("%s (last exit %s)", cmp.Or(j.state, "unknown"), j.lastExit)
	}
	return cmp.Or(j.state, "unknown")
}

func (j launchdJob) running() bool { return j.loaded && j.state == "running" }

// rotateLog moves the agent's log to <log>.1 once it outgrows maxLogSize.
// launchd reopens the log only when it starts the job, so this runs just
// before a (re)start.
func rotateLog() {
	path := launchdLogPath()
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLogSize {
		_ = os.Rename(path, path+".1")
	}
}

func (e *env) launchdInstall(o *serviceOpts) error {
	body, err := o.plist()
	if err != nil {
		return err
	}
	sock := o.socketPath()
	job := launchdStatus()
	// A server started by hand holds the socket (and port); the agent
	// couldn't bind them and the health check would reach the wrong server.
	if !job.loaded && waitHealthy("unix://"+sock, 0) == nil {
		return fmt.Errorf("an et server is already running on %s; stop it, then re-run 'et install service'", sock)
	}
	if err := os.MkdirAll(launchAgentsDir(), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(launchdLogPath()), 0o755); err != nil {
		return err
	}
	path := plistPath()
	old, err := os.ReadFile(path)
	changed := err != nil || string(old) != body
	if changed {
		if err := writeFileAtomic(path, []byte(body), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(e.stdout, "wrote %s\n", path)
	}

	rotateLog()
	switch {
	case job.loaded && !changed:
		// Same job: restart it to pick up a new binary.
		err = launchctl("kickstart", "-k", launchdTarget())
	default:
		if job.loaded {
			if err := launchctl("bootout", launchdTarget()); err != nil {
				return err
			}
		}
		err = launchdBootstrap()
	}
	if err != nil {
		return err
	}

	if err := waitHealthy("unix://"+sock, 5*time.Second); err != nil {
		return fmt.Errorf("%s did not answer its health check (%v); check: et service logs", unitName, err)
	}
	if j := launchdStatus(); !j.running() {
		return fmt.Errorf("%s is %s; check: et service logs", unitName, j)
	}
	fmt.Fprintf(e.stdout, "%s is running (launchd agent %s)\n", unitName, launchdLabel)
	fmt.Fprintf(e.stdout, "  socket:  %s\n", sock)
	fmt.Fprintf(e.stdout, "  tcp:     %s\n", orOff(o.addr))
	fmt.Fprintf(e.stdout, "  logs:    et service logs\n")
	fmt.Fprintf(e.stdout, "  status:  et service status\n")
	return nil
}

// launchdBootstrap loads the agent, which starts it (RunAtLoad). launchd
// may still be tearing down a job just booted out, so a busy domain is
// retried briefly.
func launchdBootstrap() error {
	var err error
	for range 10 {
		if err = launchctl("bootstrap", launchdDomain(), plistPath()); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

func (e *env) launchdUninstall() error {
	// Best effort: the agent may already be unloaded.
	_ = launchctl("bootout", launchdTarget())
	path := plistPath()
	if err := os.Remove(path); err == nil {
		fmt.Fprintf(e.stdout, "removed %s\n", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

// launchdService is `et service SUB` on macOS.
func (e *env) launchdService(sub string) error {
	if !fileExists(plistPath()) {
		return errors.New(unitName + " is not installed; run 'et install service'")
	}
	switch sub {
	case "status":
		cfg, err := loadInstallConfig()
		if err != nil {
			return err
		}
		job := launchdStatus()
		sock := cfg.opts().socketPath()
		sockState := "present"
		if !fileExists(sock) {
			sockState = "missing"
		}
		fmt.Fprintf(e.stdout, "%s (launchd agent %s)\n", unitName, launchdLabel)
		fmt.Fprintf(e.stdout, "  state:   %s\n", job)
		fmt.Fprintf(e.stdout, "  socket:  %s (%s)\n", sock, sockState)
		fmt.Fprintf(e.stdout, "  plist:   %s\n", plistPath())
		fmt.Fprintf(e.stdout, "  logs:    %s\n", launchdLogPath())
		if !job.running() {
			return fmt.Errorf("%s is not running", unitName)
		}
		return nil
	case "start":
		rotateLog()
		if launchdStatus().loaded {
			return launchctl("kickstart", launchdTarget())
		}
		return launchdBootstrap()
	case "stop":
		// Unloading is the only way to stop a KeepAlive job; the plist
		// stays, so the next login (or 'et service start') starts it again.
		if !launchdStatus().loaded {
			return nil
		}
		return launchctl("bootout", launchdTarget())
	case "restart":
		if !launchdStatus().loaded {
			return fmt.Errorf("%s is not loaded; run 'et service start'", unitName)
		}
		rotateLog()
		return launchctl("kickstart", "-k", launchdTarget())
	case "logs":
		return e.run("tail", "-n", "50", "-F", launchdLogPath())
	}
	return usageErr("service: unknown subcommand %q", sub)
}
