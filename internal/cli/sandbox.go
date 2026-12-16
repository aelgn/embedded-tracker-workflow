package cli

import (
	"fmt"
	"os/exec"
	"strings"
)

// containerSocket is where the sandbox mounts the socket. The default
// (/run/sandbox/<basename>) would be the too-generic tracker.sock.
const containerSocket = "/run/sandbox/embedded-tracker.sock"

// sandboxBinFlag is --sandbox-bin of `et install`.
var sandboxBinFlag = flagSpec{long: "sandbox-bin", value: true, def: "sandbox", desc: "sandbox launcher binary"}

// sandboxSocketSpec is the `sandbox config --add-socket` spec. The default
// path keeps $XDG_RUNTIME_DIR unexpanded so the sandbox expands it at each
// session start. TRACKER_SOCKET is what et's server discovery reads, so the
// client inside the container finds the server with no other setup.
func sandboxSocketSpec(hostSocket string) string {
	if hostSocket == "" {
		hostSocket = runtimeSocket
		// No XDG_RUNTIME_DIR on macOS: name the socket the agent serves.
		if launchd() {
			hostSocket = defaultSocketPath()
		}
	}
	return hostSocket + ":" + containerSocket + "=TRACKER_SOCKET"
}

// sandboxRow says whether the launcher bin forwards the socket as spec,
// asking it with the read-only `config --show`. A missing registration is
// stale only when the service is installed, since installing it registers.
func sandboxRow(bin, spec string, service bool) statusRow {
	r := statusRow{name: "sandbox"}
	path, err := exec.LookPath(bin)
	if err != nil {
		r.state = "not installed"
		return r
	}
	out, err := exec.Command(path, "config", "--show").Output()
	if err != nil {
		r.state, r.detail = "unreadable", fmt.Sprintf("%s config --show: %v", bin, err)
		return r
	}
	var other string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		// Sections ([repos."<path>"]) hold per-repo overrides; only the
		// global sockets reach every session.
		if strings.HasPrefix(line, "[") {
			break
		}
		s, ok := strings.CutPrefix(line, "socket ")
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == spec {
			r.state, r.detail = "registered", containerSocket
			return r
		}
		if strings.Contains(s, ":"+containerSocket) {
			other = s
		}
	}
	if other != "" {
		r.state, r.detail = "stale: "+other, "want "+spec
	} else {
		r.state = "not registered"
	}
	r.stale = service
	return r
}

func (e *env) sandboxInstall(bin, hostSocket string) error {
	if err := e.run(bin, "config", "--add-socket", sandboxSocketSpec(hostSocket)); err != nil {
		return fmt.Errorf("%s config --add-socket: %w", bin, err)
	}
	fmt.Fprintf(e.stdout, "registered the et socket with %s; new sandbox sessions get it at %s\n", bin, containerSocket)
	return nil
}

// sandboxUninstall unregisters the socket, warning rather than failing,
// since it may never have been registered.
func (e *env) sandboxUninstall(bin string) {
	if err := e.run(bin, "config", "--rm-socket", containerSocket); err != nil {
		fmt.Fprintf(e.stderr, "warning: %s config --rm-socket: %v\n", bin, err)
	}
}
