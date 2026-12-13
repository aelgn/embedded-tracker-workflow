package cli

import (
	"cmp"
	"debug/buildinfo"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bysse/embedded-tracker-workflow/internal/update"
	"github.com/bysse/embedded-tracker-workflow/internal/version"
)

type build struct{ version, semver string }

type statusRow struct {
	name, state, detail string
	stale               bool
}

func (e *env) status(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageErr("status: unexpected argument %q", pos[0])
	}

	rows := e.statusRows(build{
		version: version.Current().String(),
		semver:  currentSemver(),
	})
	tw := e.table()
	stale := 0
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.name, r.state, r.detail)
		if r.stale {
			stale++
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if stale > 0 {
		fmt.Fprintf(e.stdout, "\n%d differ from this et; 'et install' updates them to it\n", stale)
	}
	return nil
}

func (e *env) statusRows(self build) []statusRow {
	exe, _ := executable()
	rows := []statusRow{{name: "et", state: self.version, detail: exe}}

	cfg, err := loadInstallConfig()
	if err != nil {
		rows = append(rows, statusRow{name: "settings", state: "unreadable: " + err.Error(), stale: true})
		cfg = installConfig{Prefix: defaultPrefix(), Addr: defaultAddr}
	}

	service := serviceInstalled()
	if service {
		detail := fmt.Sprintf("socket %s, service %s", unitState(socketUnit), unitState(serviceUnit))
		if launchd() {
			detail = "launchd agent " + launchdStatus().String()
		}
		rows = append(rows, statusRow{name: "service", state: "installed", detail: detail})
		sock := cfg.opts().socketPath()
		r := statusRow{name: "socket", state: "present", detail: sock}
		if !fileExists(sock) {
			r.state = "missing"
		}
		rows = append(rows, r)
	} else {
		rows = append(rows, statusRow{name: "service", state: "not installed"})
	}

	rows = append(rows, sandboxRow(cfg.sandboxBin(), sandboxSocketSpec(cfg.Socket), service))

	if bin := filepath.Join(cfg.Prefix, "bin", "et"); fileExists(bin) {
		r := binRow("installed et", bin, self)
		r.detail = cmp.Or(r.detail, bin)
		rows = append(rows, r)
	}

	srvRow, upd := e.serverRow(self)
	rows = append(rows, srvRow)
	if upd != nil && upd.Available {
		rows = append(rows, statusRow{
			name:   "update",
			state:  upd.Latest + " available",
			detail: upd.URL,
		})
	}

	for _, a := range agents {
		p := a.plugin()
		name := a.name + " plugin"
		if p.flatSkills {
			name = a.name + " skills"
		}
		switch {
		case p.installed():
			rows = append(rows, pluginRow(name, p, self))
		case a.name == "Claude Code" && legacyClaudeInstalled():
			rows = append(rows, statusRow{name: name, state: "stale", detail: "the old layout of loose skills", stale: true})
		default:
			rows = append(rows, statusRow{name: name, state: "not installed"})
			continue
		}
		switch a.name {
		case "Claude Code":
			rows = append(rows, instructionsRow("Claude Code instructions", defaultClaudeMD()))
			if claudeSandboxApplies() {
				rows = append(rows, claudeSandboxRow(defaultClaudeSettings(), claudeSandboxSocket()))
			}
		case "Codex":
			rows = append(rows, instructionsRow("Codex instructions", defaultCodexAGENTS()))
		}
	}
	return rows
}

func unitState(unit string) string {
	out, _ := exec.Command("systemctl", "--user", "is-active", unit).Output()
	return cmp.Or(strings.TrimSpace(string(out)), "unknown")
}

func (e *env) serverRow(self build) (statusRow, *update.Status) {
	cf := &clientFlags{url: os.Getenv("TRACKER_URL")}
	c, err := cf.client(e.ctx)
	if err != nil {
		return statusRow{name: "server", state: "not found"}, nil
	}
	h, err := c.HealthzInfo(e.ctx)
	if err != nil {
		return statusRow{name: "server", state: "unhealthy", detail: err.Error()}, nil
	}
	r := statusRow{name: "server", detail: cf.url}
	if h.Version == "" {
		r.state, r.stale = "stale: older than et version", true
		return r, h.Update
	}
	r.state, r.stale = compareVersion(h.Version, self.version)
	return r, h.Update
}

func binRow(name, path string, self build) statusRow {
	v, err := binVersion(path)
	if err != nil {
		return statusRow{name: name, state: "unreadable", detail: err.Error(), stale: true}
	}
	r := statusRow{name: name}
	r.state, r.stale = compareVersion(v, self.version)
	return r
}

func pluginRow(name string, p agentPlugin, self build) statusRow {
	r := statusRow{name: name, state: "current", detail: p.root}
	var m struct{ Version string }
	b, err := os.ReadFile(filepath.Join(p.root, p.manifest))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if err != nil {
		r.state, r.stale = "unreadable manifest", true
		return r
	}
	var why []string
	if m.Version != self.semver {
		why = append(why, "manifest "+cmp.Or(m.Version, "unversioned"))
	}
	if bin := binRow("", p.bin(), self); bin.stale {
		why = append(why, "et "+bin.state)
	}
	if len(why) > 0 {
		r.state, r.stale = "stale", true
		r.detail += " (" + strings.Join(why, ", ") + ")"
	}
	return r
}

func instructionsRow(name, file string) statusRow {
	r := statusRow{name: name, detail: file}
	b, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		r.state, r.stale = "unreadable", true
		return r
	}
	s := string(b)
	block := claudeMDBegin + "\n" + claudeMDSnippet + claudeMDEnd + "\n"
	switch out, found, err := upsertBlock(s, block); {
	case err != nil || !found:
		r.state, r.stale = "missing", true
	case out != s:
		r.state, r.stale = "stale", true
	default:
		r.state = "current"
	}
	return r
}

func compareVersion(v, self string) (string, bool) {
	switch {
	case v == "dev" || self == "dev" || v == "unknown" || self == "unknown":
		return "version unknown", false
	case v == self:
		return "current", false
	}
	return "stale: " + v, true
}

func binVersion(path string) (string, error) {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return "", err
	}
	return versionOf(info), nil
}

// versionOf formats bi using the same layout as version.Info.String().
func versionOf(bi *buildinfo.BuildInfo) string {
	if bi == nil {
		return "dev"
	}
	info := version.Info{
		Version: bi.Main.Version,
		Go:      bi.GoVersion,
	}
	if info.Version == "" || info.Version == "(devel)" {
		info.Version = "dev"
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) > 12 {
				info.Commit = s.Value[:12]
			} else {
				info.Commit = s.Value
			}
		case "vcs.modified":
			info.Dirty = s.Value == "true"
		}
	}
	return info.String()
}
