package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Claude Code's sandbox runs Bash under macOS Seatbelt, which refuses unix
// socket connections unless settings list the path under
// sandbox.network.allowUnixSockets. et talks to the tracker over its socket,
// so `et install agents` lists it in ~/.claude/settings.json. Linux's sandbox
// can't allow a socket by path (Claude Code reports such entries as
// ignored), so only macOS gets the entry.

// claudeSandboxKey is the path to the socket list in settings.json.
var claudeSandboxKey = []string{"sandbox", "network", "allowUnixSockets"}

func claudeSandboxApplies() bool { return goos == "darwin" }

func defaultClaudeSettings() string {
	return filepath.Join(homeDir(), ".claude", "settings.json")
}

// claudeSandboxSocket is the socket the service listens on. Unreadable
// settings fall back to the defaults, as in `et status`.
func claudeSandboxSocket() string {
	cfg, _ := loadInstallConfig()
	return cfg.opts().socketPath()
}

// isEtSocket reports whether entry is et's socket: sock itself, or a default
// socket path of any et (…/embedded-tracker…/tracker.sock), so a socket that
// moved doesn't leave its old entry behind.
func isEtSocket(entry, sock string) bool {
	return entry == sock || filepath.Base(entry) == "tracker.sock" &&
		strings.HasPrefix(filepath.Base(filepath.Dir(entry)), "embedded-tracker")
}

func (e *env) claudeSandboxInstall(file, sock string) error {
	return e.claudeSandboxEdit(file, sock, true,
		fmt.Sprintf("allowed the et socket in Claude Code's sandbox (%s)", file))
}

func (e *env) claudeSandboxUninstall(file, sock string) error {
	return e.claudeSandboxEdit(file, sock, false,
		fmt.Sprintf("removed the et socket from Claude Code's sandbox (%s)", file))
}

// claudeSandboxEdit adds (or removes) sock in file and prints msg if that
// changed anything. A settings file it can't parse is left alone with a
// warning: it isn't et's, and the rest of the install shouldn't fail on it.
func (e *env) claudeSandboxEdit(file, sock string, add bool, msg string) error {
	old, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if os.IsNotExist(err) && !add {
		return nil
	}
	updated, err := editSandboxSockets(old, sock, add)
	if err != nil {
		fmt.Fprintf(e.stderr, "warning: left %s alone: %v\n", file, err)
		return nil
	}
	if bytes.Equal(updated, old) {
		if add {
			fmt.Fprintf(e.stdout, "%s is up to date\n", file)
		}
		return nil
	}
	if err := writeFileAtomic(file, updated, 0o644); err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, msg)
	return nil
}

// claudeSandboxRow says whether settings.json allows the socket.
func claudeSandboxRow(file, sock string) statusRow {
	r := statusRow{name: "Claude Code sandbox", detail: sock}
	b, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		r.state, r.stale = "unreadable", true
		return r
	}
	switch out, err := editSandboxSockets(b, sock, true); {
	case err != nil:
		r.state, r.stale, r.detail = "unreadable", true, err.Error()
	case !bytes.Equal(out, b):
		r.state, r.stale = "socket not allowed", true
	default:
		r.state = "socket allowed"
	}
	return r
}

// editSandboxSockets returns settings JSON s with et's entries in the socket
// list replaced by sock (when add) or removed. It returns s itself when the
// list needs no change, and otherwise keeps every other key in its place.
// Objects it empties by removing are dropped.
func editSandboxSockets(s []byte, sock string, add bool) ([]byte, error) {
	if len(bytes.TrimSpace(s)) == 0 {
		if !add {
			return s, nil
		}
		s = []byte("{}")
	}
	root, err := parseObject(s)
	if err != nil {
		return nil, err
	}
	// Walk down to the list, keeping each object on the way.
	objs := []object{root}
	for i, k := range claudeSandboxKey[:len(claudeSandboxKey)-1] {
		o := object(nil)
		if raw, ok := objs[i].get(k); ok {
			if o, err = parseObject(raw); err != nil {
				return nil, fmt.Errorf("%s: %w", strings.Join(claudeSandboxKey[:i+1], "."), err)
			}
		}
		objs = append(objs, o)
	}
	last := claudeSandboxKey[len(claudeSandboxKey)-1]
	parent := objs[len(objs)-1]
	var list []string
	raw, had := parent.get(last)
	if had {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("%s: not a list of paths", strings.Join(claudeSandboxKey, "."))
		}
	}

	var out []string
	seen := false
	for _, p := range list {
		switch {
		case p == sock && add && !seen:
			seen = true
			out = append(out, p)
		case isEtSocket(p, sock):
		default:
			out = append(out, p)
		}
	}
	if add && !seen {
		out = append(out, sock)
	}
	if slices.Equal(out, list) && (had || len(out) == 0) {
		return s, nil
	}

	// Write the list, then each object back into its parent, dropping the
	// ones this emptied.
	var val []byte
	if len(out) > 0 {
		val = marshalNoEscape(out)
	}
	for i := len(objs) - 1; i >= 0; i-- {
		k := claudeSandboxKey[i]
		if val == nil {
			objs[i] = objs[i].del(k)
		} else {
			objs[i] = objs[i].set(k, val)
		}
		val = nil
		if i == 0 || len(objs[i]) > 0 {
			val = objs[i].marshal()
		}
	}
	var compact, indented bytes.Buffer
	if err := json.Compact(&compact, val); err != nil {
		return nil, err
	}
	if err := json.Indent(&indented, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	indented.WriteByte('\n')
	return indented.Bytes(), nil
}

// object is a JSON object that keeps its keys in order and its values as
// written, so rewriting settings.json moves nothing but what et changed.
type object []member

type member struct {
	key string
	val json.RawMessage
}

func parseObject(b []byte) (object, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil {
		return nil, err
	} else if t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	o := object{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		o = append(o, member{t.(string), v})
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON object")
	}
	return o, nil
}

func (o object) get(k string) (json.RawMessage, bool) {
	for _, m := range o {
		if m.key == k {
			return m.val, true
		}
	}
	return nil, false
}

// set replaces k's value in place, or appends k.
func (o object) set(k string, v json.RawMessage) object {
	for i, m := range o {
		if m.key == k {
			o[i].val = v
			return o
		}
	}
	return append(o, member{k, v})
}

func (o object) del(k string) object {
	return slices.DeleteFunc(o, func(m member) bool { return m.key == k })
}

func (o object) marshal() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(marshalNoEscape(m.key))
		b.WriteByte(':')
		b.Write(m.val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// marshalNoEscape encodes v without escaping <, > and &, which settings
// files hold as written.
func marshalNoEscape(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}
