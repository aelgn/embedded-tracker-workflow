package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// installTargets are what `et install` and `et uninstall` take; with none
// given they do both.
var installTargets = []string{"service", "agents"}

// installFlags returns the flags of `et install [target]`: agents takes
// none, since the agents' copies of et come from the running binary.
func installFlags(target string) []flagSpec {
	if target == "agents" {
		return nil
	}
	return append([]flagSpec{prefixFlag(), sandboxBinFlag}, unitFlags()...)
}

// prefixFlag is --prefix (-p).
func prefixFlag() flagSpec {
	return flagSpec{
		long: "prefix", short: "p", value: true, file: true, def: defaultPrefix(),
		desc: "install prefix", help: "install prefix (et goes to PREFIX/bin)",
	}
}

func defaultPrefix() string { return filepath.Join(homeDir(), ".local") }

// target splits an optional leading target off args.
func target(cmd string, args []string) (string, []string, error) {
	if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
		return "", args, nil
	}
	if !slices.Contains(installTargets, args[0]) {
		return "", nil, usageErr("%s: unknown subcommand %q", cmd, args[0])
	}
	return args[0], args[1:], nil
}

// install is `et install [service|agents]`. Whatever it installs, it also
// refreshes the pieces installed before, so none keeps running an old et.
func (e *env) install(args []string) error {
	if len(args) > 0 && args[0] == "help" {
		return helpErr("install")
	}
	tgt, args, err := target("install", args)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet(join("install", tgt), flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	o := &serviceOpts{}
	fv := o.bindFlags(fs, installFlags(tgt))
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageErr("%s: unexpected argument %q", join("install", tgt), pos[0])
	}
	cfg, err := loadInstallConfig()
	if err != nil {
		return err
	}
	if tgt != "agents" {
		cfg.merge(o, fv)
	}
	o = cfg.opts()
	if err := o.validate(); err != nil {
		return err
	}
	src, err := executable()
	if err != nil {
		return err
	}

	service := tgt != "agents" || serviceInstalled()
	if service {
		if src, err = e.installService(cfg, o, src); err != nil {
			return err
		}
	} else if bin := filepath.Join(cfg.Prefix, "bin", "et"); fileExists(bin) {
		if _, err := e.installBinary(cfg.Prefix, src); err != nil {
			return err
		}
	}
	return e.installAgents(src, tgt != "service")
}

// installService copies et to PREFIX/bin, installs or updates the service
// from it, registers the socket with the sandbox launcher if there is one,
// and saves the settings. It returns the installed binary.
func (e *env) installService(cfg installConfig, o *serviceOpts, src string) (string, error) {
	bin, err := e.installBinary(cfg.Prefix, src)
	if err != nil {
		return "", err
	}
	o.bin = bin
	if err := e.serviceInstall(o); err != nil {
		return "", err
	}
	if err := cfg.save(); err != nil {
		return "", err
	}
	sandboxBin := cfg.sandboxBin()
	if _, err := exec.LookPath(sandboxBin); err != nil {
		fmt.Fprintf(e.stdout, "skipped sandbox registration: %s not found on PATH\n", sandboxBin)
	} else if err := e.sandboxInstall(sandboxBin, o.socket); err != nil {
		return "", err
	}
	return bin, nil
}

// installAgents installs et for each agent found (all, or only the ones
// already installed when refresh-only) from the binary at src.
func (e *env) installAgents(src string, all bool) error {
	found := false
	for _, a := range agents {
		switch {
		case a.installed():
		case !all:
			continue
		case !a.detected():
			fmt.Fprintf(e.stdout, "skipped %s: not found\n", a.name)
			continue
		}
		found = true
		if err := a.install(e, src); err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
	}
	if all && !found {
		fmt.Fprintln(e.stdout, "no agent found: install Claude Code, Antigravity, or Codex first")
	}
	return nil
}

// uninstall is `et uninstall [service|agents]`. It keeps the binary in
// PREFIX/bin, the database and the saved settings.
func (e *env) uninstall(args []string) error {
	if len(args) > 0 && args[0] == "help" {
		return helpErr("uninstall")
	}
	tgt, args, err := target("uninstall", args)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet(join("uninstall", tgt), flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageErr("%s: unexpected argument %q", join("uninstall", tgt), pos[0])
	}
	if tgt != "service" {
		for _, a := range agents {
			if err := a.uninstall(e); err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
		}
	}
	if tgt != "agents" && serviceInstalled() {
		if err := e.serviceUninstall(); err != nil {
			return err
		}
		// Unreadable settings don't block an uninstall: the default launcher
		// is asked instead.
		cfg, err := loadInstallConfig()
		if err != nil {
			fmt.Fprintf(e.stderr, "warning: %v\n", err)
			cfg = installConfig{}
		}
		if _, err := exec.LookPath(cfg.sandboxBin()); err == nil {
			e.sandboxUninstall(cfg.sandboxBin())
		}
	}
	fmt.Fprintln(e.stdout, leftInPlaceMsg())
	return nil
}

func join(cmd, tgt string) string {
	if tgt == "" {
		return cmd
	}
	return cmd + " " + tgt
}

// installBinary copies src to PREFIX/bin/et (unless it already is that
// file) and returns the installed path.
func (e *env) installBinary(prefix, src string) (string, error) {
	dst := filepath.Join(prefix, "bin", "et")
	if sameFile(src, dst) {
		return dst, nil
	}
	if err := copyFile(src, dst, 0o755); err != nil {
		return "", err
	}
	fmt.Fprintf(e.stdout, "installed %s\n", dst)
	return dst, nil
}

// serviceInstalled reports whether the service's units (or agent) are installed.
func serviceInstalled() bool {
	if launchd() {
		return fileExists(plistPath())
	}
	return fileExists(filepath.Join(unitDir(), serviceUnit))
}

// installConfig is what `et install` saves of a service install, so the
// next run (an update) keeps it.
type installConfig struct {
	Prefix      string   `json:"prefix"`
	Addr        string   `json:"addr"`
	Socket      string   `json:"socket,omitempty"`
	DB          string   `json:"db,omitempty"`
	Allow       []string `json:"allow,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	PruneDays   string   `json:"prune_days,omitempty"`
	UpdateCheck string   `json:"update_check,omitempty"`
	// SandboxBin is empty in files saved before it existed.
	SandboxBin string `json:"sandbox_bin,omitempty"`
}

func installConfigPath() string {
	return filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(homeDir(), ".config")), "embedded-tracker", "install.json")
}

// loadInstallConfig returns the saved settings, or the defaults.
func loadInstallConfig() (installConfig, error) {
	cfg := installConfig{Prefix: defaultPrefix(), Addr: defaultAddr}
	b, err := os.ReadFile(installConfigPath())
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	}
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", installConfigPath(), err)
	}
	return cfg, nil
}

func (c installConfig) save() error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(installConfigPath(), append(b, '\n'), 0o644)
}

// merge overrides c with the flags given on the command line, which o and
// fv hold.
func (c *installConfig) merge(o *serviceOpts, fv *flagValues) {
	set := setFlags(fv.fs)
	if set["prefix"] {
		c.Prefix = fv.str("prefix")
	}
	if set["addr"] {
		c.Addr = o.addr
	}
	if set["socket"] {
		c.Socket = o.socket
	}
	if set["db"] {
		c.DB = o.db
	}
	if set["allow"] {
		c.Allow = o.allow
	}
	if set["host"] {
		c.Hosts = o.hosts
	}
	if set["prune-days"] {
		c.PruneDays = o.pruneDays
	}
	if set["update-check"] {
		c.UpdateCheck = o.updateCheck
	}
	if set["sandbox-bin"] {
		c.SandboxBin = fv.str("sandbox-bin")
	}
}

// sandboxBin is the sandbox launcher the socket is registered with.
func (c installConfig) sandboxBin() string {
	return cmp.Or(c.SandboxBin, sandboxBinFlag.def)
}

func (c installConfig) opts() *serviceOpts {
	return &serviceOpts{addr: c.Addr, socket: c.Socket, db: c.DB, allow: c.Allow, hosts: c.Hosts, pruneDays: c.PruneDays, updateCheck: c.UpdateCheck}
}

// agent is a coding agent et installs its skills, instructions and session
// hooks for.
type agent struct {
	name      string
	detected  func() bool // the agent is on this machine
	installed func() bool // et is installed for it
	plugin    func() agentPlugin
	install   func(e *env, src string) error
	uninstall func(e *env) error
}

var agents = []agent{
	{
		name:      "Claude Code",
		detected:  func() bool { return onMachine(".claude", "claude") },
		installed: func() bool { return claudePlugin().installed() || legacyClaudeInstalled() },
		plugin:    claudePlugin,
		install: func(e *env, src string) error {
			// The old layout's et skill sits in the plugin's root, so it goes
			// first.
			if err := e.removeLegacyClaude(); err != nil {
				return err
			}
			if err := e.pluginInstall(claudePlugin(), src); err != nil {
				return err
			}
			if err := e.claudeMDInstall(defaultClaudeMD()); err != nil {
				return err
			}
			if !claudeSandboxApplies() {
				return nil
			}
			return e.claudeSandboxInstall(defaultClaudeSettings(), claudeSandboxSocket())
		},
		uninstall: func(e *env) error {
			if err := e.removeLegacyClaude(); err != nil {
				return err
			}
			if err := e.pluginUninstall(claudePlugin()); err != nil {
				return err
			}
			if claudeSandboxApplies() {
				if err := e.claudeSandboxUninstall(defaultClaudeSettings(), claudeSandboxSocket()); err != nil {
					return err
				}
			}
			if !fileExists(defaultClaudeMD()) {
				return nil
			}
			return e.claudeMDUninstall(defaultClaudeMD())
		},
	},
	{
		name:      "Antigravity",
		detected:  func() bool { return onMachine(".gemini", "agy") },
		installed: func() bool { return antigravityPlugin().installed() },
		plugin:    antigravityPlugin,
		install:   func(e *env, src string) error { return e.pluginInstall(antigravityPlugin(), src) },
		uninstall: func(e *env) error { return e.pluginUninstall(antigravityPlugin()) },
	},
	{
		name:      "Codex",
		detected:  func() bool { return onMachine(".codex", "codex") },
		installed: func() bool { return codexPlugin().installed() },
		plugin:    codexPlugin,
		install: func(e *env, src string) error {
			if err := e.pluginInstall(codexPlugin(), src); err != nil {
				return err
			}
			return e.claudeMDInstall(defaultCodexAGENTS())
		},
		uninstall: func(e *env) error {
			if err := e.pluginUninstall(codexPlugin()); err != nil {
				return err
			}
			if !fileExists(defaultCodexAGENTS()) {
				return nil
			}
			return e.claudeMDUninstall(defaultCodexAGENTS())
		},
	},
}

// onMachine reports whether ~/dir exists or bin is on PATH.
func onMachine(dir, bin string) bool {
	if fileExists(filepath.Join(homeDir(), dir)) {
		return true
	}
	_, err := exec.LookPath(bin)
	return err == nil
}
