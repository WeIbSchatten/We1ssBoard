package tgwebproxy

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func startTestDecoy(t *testing.T) *decoyServer {
	t.Helper()
	dir := t.TempDir()
	prev := publicSiteDir
	publicSiteDir = dir
	t.Cleanup(func() { publicSiteDir = prev })
	for name, body := range map[string]string{"index.html": "<style>b{}</style>home", "site.css": "b{color:red}", "x.exe": "MZ"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := startDecoyServer()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Stop)
	return d
}

func getDecoy(t *testing.T, d *decoyServer, path string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, d.URL()+path, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// telemt's own static decoy forces style-src 'self', which blanks inline styles and web fonts.
func TestDecoyServerServesStylesWithoutCSP(t *testing.T) {
	d := startTestDecoy(t)
	resp, body := getDecoy(t, d, "/")
	if resp.StatusCode != http.StatusOK || body != "<style>b{}</style>home" || resp.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("GET / = %d %q %q, want index.html as text/html", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	css, _ := getDecoy(t, d, "/site.css")
	if css.Header.Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("site.css Content-Type = %q, want text/css; charset=utf-8", css.Header.Get("Content-Type"))
	}
	for _, r := range []*http.Response{resp, css} {
		if csp := r.Header.Get("Content-Security-Policy"); csp != "" {
			t.Fatalf("decoy sent Content-Security-Policy %q", csp)
		}
	}
}

func TestDecoyServerRefusesOutsideFiles(t *testing.T) {
	d := startTestDecoy(t)
	for _, path := range []string{"/../decoy_server_test.go", "/x.exe", "/missing.css"} {
		if resp, _ := getDecoy(t, d, path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, resp.StatusCode)
		}
	}
}
