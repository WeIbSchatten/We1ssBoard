package xray

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestRefreshVersionTimesOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}

	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	binaryPath := filepath.Join(dir, GetBinaryName())
	if err := os.WriteFile(binaryPath, []byte("#!/bin/sh\nexec sleep 1\n"), 0o700); err != nil {
		t.Fatalf("write xray fixture: %v", err)
	}

	previousTimeout := xrayVersionTimeout
	xrayVersionTimeout = 20 * time.Millisecond
	t.Cleanup(func() { xrayVersionTimeout = previousTimeout })

	p := newProcess(&Config{})
	started := time.Now()
	p.refreshVersion()
	elapsed := time.Since(started)
	if elapsed < xrayVersionTimeout {
		t.Fatalf("refreshVersion duration = %s, want at least %s", elapsed, xrayVersionTimeout)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("refreshVersion duration = %s, want under 500ms", elapsed)
	}
	if got := p.GetXrayVersion(); got != "Unknown" {
		t.Fatalf("version = %q, want Unknown", got)
	}
}

func TestProcessConfigSnapshotsAreRaceSafe(t *testing.T) {
	p := NewProcess(&Config{})
	first := &Config{}
	second := &Config{}
	var wg sync.WaitGroup

	wg.Go(func() {
		for range 1000 {
			p.SetConfig(first)
			p.SetConfig(second)
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 1000 {
				if p.GetConfig() == nil {
					t.Error("config = nil")
				}
			}
		})
	}
	wg.Wait()
}

// Pinning another core swaps the binary before the next config is built, so the version must
// come from the binary on disk, not from the process that ran the previous one.
func TestBinaryVersionFollowsTheBinaryOnDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	binaryPath := filepath.Join(dir, GetBinaryName())

	if got := BinaryVersion(); got != "Unknown" {
		t.Fatalf("version without a binary = %q, want Unknown", got)
	}
	writeFixture := func(version string) {
		t.Helper()
		script := "#!/bin/sh\necho 'Xray " + version + " (Xray, Penetrates Everything.) 1b1647c (go1.27.3 linux/amd64)'\n"
		if err := os.WriteFile(binaryPath, []byte(script), 0o700); err != nil {
			t.Fatalf("write xray fixture: %v", err)
		}
	}
	writeFixture("26.7.28")
	if got := BinaryVersion(); got != "26.7.28" {
		t.Fatalf("version = %q, want 26.7.28", got)
	}
	writeFixture("26.10.21")
	if got := BinaryVersion(); got != "26.10.21" {
		t.Fatalf("version after swapping the binary = %q, want 26.10.21", got)
	}
}
