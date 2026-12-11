package telemt

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func withPlatform(t *testing.T, os, arch string) {
	t.Helper()
	prevOS, prevArch := goos, goarch
	goos, goarch = os, arch
	t.Cleanup(func() { goos, goarch = prevOS, prevArch })
}

// telemt publishes Linux builds for x86_64 and aarch64 only; anywhere else the switch must say so.
func TestAvailableRefusesUnsupportedArch(t *testing.T) {
	withPlatform(t, "linux", "386")
	t.Setenv("XUI_BIN_FOLDER", t.TempDir())
	err := Available()
	if err == nil || !strings.Contains(err.Error(), "amd64 or arm64") {
		t.Fatalf("Available() = %v, want an error naming amd64 or arm64", err)
	}
}

func TestAvailableReportsMissingBinary(t *testing.T) {
	withPlatform(t, "linux", "amd64")
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	err := Available()
	want := filepath.ToSlash(dir) + "/telemt-linux-amd64"
	if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), want) {
		t.Fatalf("Available() = %v, want an error naming %s", err, want)
	}
}

func TestVersionReadsTheBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}
	withPlatform(t, "linux", runtime.GOARCH)
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	script := "#!/bin/sh\necho 'telemt 3.5.17'\n"
	if err := os.WriteFile(filepath.Join(dir, "telemt-linux-"+runtime.GOARCH), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := Version(); got != "3.5.17" {
		t.Fatalf("Version() = %q, want 3.5.17", got)
	}
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		if err := Available(); err != nil {
			t.Fatalf("Available() with a runnable binary = %v, want nil", err)
		}
	}
}
