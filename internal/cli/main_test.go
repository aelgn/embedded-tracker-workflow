package cli

import (
	"os"
	"testing"
)

// TestMain runs the tests as on Linux, where CI runs them, so the systemd
// backend's tests pass on a Mac too; launchd tests set goos themselves.
func TestMain(m *testing.M) {
	goos = "linux"
	os.Exit(m.Run())
}
