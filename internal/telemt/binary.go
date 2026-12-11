// Package telemt runs MTProto inbounds and the TG Web Proxy on a bundled telemt
// (github.com/telemt/telemt) instead of mtg-multi and the tproxy-server stack.
package telemt

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/config"
)

// Swappable so tests can exercise the platform gate on any host.
var (
	goos   = runtime.GOOS
	goarch = runtime.GOARCH
)

const versionTimeout = 5 * time.Second

// BinaryPath is where the release archive puts telemt, next to the Xray binary.
func BinaryPath() string {
	return config.GetBinFolderPath() + "/telemt-" + goos + "-" + goarch
}

// Available reports why telemt cannot run here, or nil when the bundled binary starts.
func Available() error {
	if goos != "linux" || (goarch != "amd64" && goarch != "arm64") {
		return fmt.Errorf("telemt runs only on Linux amd64 or arm64, this panel is %s/%s", goos, goarch)
	}
	path := BinaryPath()
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("telemt binary not found at %s: %w", path, err)
	}
	if Version() == "" {
		return fmt.Errorf("telemt binary at %s does not run", path)
	}
	return nil
}

// Version returns the bundled telemt version, or "" when it cannot be read.
func Version() string {
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, BinaryPath(), "--version").Output()
	if err != nil {
		return ""
	}
	if fields := bytes.Fields(out); len(fields) > 1 {
		return string(fields[1])
	}
	return ""
}
