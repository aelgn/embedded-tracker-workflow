package cli

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/client"
)

// port is the default TCP port for serve, service install, and discovery.
const port = "3700"

// defaultAddr is the default TCP listen address.
const defaultAddr = "0.0.0.0:" + port

// socketRel is the default unix socket path relative to the runtime directory.
const socketRel = "embedded-tracker/tracker.sock"

// runtimeSocket keeps $XDG_RUNTIME_DIR unexpanded for help text and sandbox specs.
const runtimeSocket = "$XDG_RUNTIME_DIR/" + socketRel

// socketHelpDefault is the default socket as help text shows it.
func socketHelpDefault() string {
	if goos == "darwin" {
		return "~/.local/state/" + socketRel
	}
	return runtimeSocket
}

// defaultSocketPath returns $XDG_RUNTIME_DIR/embedded-tracker/tracker.sock,
// falling back to /tmp/embedded-tracker-<uid>/tracker.sock, or on macOS
// to $XDG_STATE_HOME (else ~/.local/state)/embedded-tracker/tracker.sock:
// macOS's per-user temp directory is long and pruned of files unused for
// days, which would take a long-running server's socket.
func defaultSocketPath() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, filepath.FromSlash(socketRel))
	}
	if goos == "darwin" {
		return filepath.Join(envOr("XDG_STATE_HOME", filepath.Join(homeDir(), ".local", "state")), filepath.FromSlash(socketRel))
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("embedded-tracker-%d", os.Getuid()), "tracker.sock")
}

// candidateURLs lists server endpoints to probe when TRACKER_URL is unset:
// the unix socket ($TRACKER_SOCKET or default path), loopback, the container
// default gateway, and host.docker.internal.
func candidateURLs() []string {
	var urls []string
	if sock := envOr("TRACKER_SOCKET", defaultSocketPath()); fileExists(sock) {
		urls = append(urls, "unix://"+sock)
	}
	urls = append(urls, "http://127.0.0.1:"+port)
	if gw := defaultGateway(); gw != "" {
		urls = append(urls, "http://"+gw+":"+port)
	}
	return append(urls, "http://host.docker.internal:"+port)
}

const discoverTimeout = 500 * time.Millisecond

// probe checks /healthz at url within timeout.
func probe(ctx context.Context, url string, timeout time.Duration) error {
	c := client.New(url)
	c.HTTP.Timeout = timeout
	return c.Healthz(ctx)
}

// discoverURL returns the first candidate whose /healthz answers 200.
func discoverURL(ctx context.Context, timeout time.Duration) (string, error) {
	cands := candidateURLs()
	for _, u := range cands {
		err := probe(ctx, u, timeout)
		if err == nil {
			return u, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
			return "", fmt.Errorf("tracker at %s refused this client (403); add its network with 'et serve --allow'", u)
		}
	}
	return "", fmt.Errorf("no et server found (tried %s); start one with 'et serve' or set TRACKER_URL",
		strings.Join(cands, ", "))
}

// waitHealthy polls /healthz at url until it returns 200 or timeout expires.
func waitHealthy(url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := probe(context.Background(), url, time.Second)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// defaultGateway reads the IPv4 default gateway from /proc/net/route on Linux.
func defaultGateway() string {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return ""
	}
	defer f.Close()
	return parseDefaultGateway(f)
}

func parseDefaultGateway(r io.Reader) string {
	sc := bufio.NewScanner(r)
	sc.Scan() // skip header
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fields[2])
		if err != nil || len(b) != 4 {
			continue
		}
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, binary.LittleEndian.Uint32(b))
		if !ip.IsUnspecified() {
			return ip.String()
		}
	}
	return ""
}
