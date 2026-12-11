package telemt

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type recorded struct {
	method, path, auth string
	body               map[string]any
}

func fakeAPI(t *testing.T, status func(r *http.Request) (int, string)) (*Client, *[]recorded) {
	t.Helper()
	var calls []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{method: r.Method, path: r.URL.EscapedPath(), auth: r.Header.Get("Authorization")}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &rec.body)
		}
		calls = append(calls, rec)
		code, body := status(r)
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Auth: "tok", HTTP: srv.Client()}, &calls
}

const okBody = `{"ok":true,"data":{}}`

// telemt reads null as "remove this limit"; a zero quota or missing tag must not become a real limit.
func TestUpsertUserSendsTelemtFields(t *testing.T) {
	c, calls := fakeAPI(t, func(*http.Request) (int, string) { return 200, okBody })
	err := c.UpsertUser(context.Background(), User{Name: "a_x-bd39e6fe", Secret: key1, QuotaBytes: 1024, ExpiresUnix: 1767225600, MaxIPs: 2, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(*calls))
	}
	got := (*calls)[0]
	if got.method != http.MethodPatch || got.path != "/v1/users/a_x-bd39e6fe" || got.auth != "tok" {
		t.Fatalf("request = %s %s auth=%q", got.method, got.path, got.auth)
	}
	want := map[string]any{
		"secret": key1, "user_ad_tag": nil, "data_quota_bytes": float64(1024),
		"expiration_rfc3339": "2026-01-01T00:00:00Z", "max_unique_ips": float64(2), "enabled": true,
	}
	for k, v := range want {
		if got.body[k] != v {
			t.Errorf("body[%s] = %#v, want %#v", k, got.body[k], v)
		}
	}
}

func TestUpsertUserCreatesWhenMissing(t *testing.T) {
	c, calls := fakeAPI(t, func(r *http.Request) (int, string) {
		if r.Method == http.MethodPatch {
			return 404, `{"ok":false,"error":{"code":"not_found","message":"no such user"}}`
		}
		return 201, okBody
	})
	if err := c.UpsertUser(context.Background(), User{Name: "alice", Secret: key1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || (*calls)[1].method != http.MethodPost || (*calls)[1].path != "/v1/users" || (*calls)[1].body["username"] != "alice" {
		t.Fatalf("calls = %+v, want PATCH then POST /v1/users with username", *calls)
	}
	if (*calls)[1].body["data_quota_bytes"] != nil {
		t.Fatalf("create sent a quota for an unlimited user: %+v", (*calls)[1].body)
	}
}

func TestAPIErrorEnvelope(t *testing.T) {
	c, _ := fakeAPI(t, func(*http.Request) (int, string) {
		return 401, `{"ok":false,"error":{"code":"unauthorized","message":"bad header"}}`
	})
	err := c.ResetQuota(context.Background(), "alice")
	if err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("ResetQuota error = %v, want it to name unauthorized", err)
	}
}

func TestDeleteAndResetQuotaPaths(t *testing.T) {
	c, calls := fakeAPI(t, func(*http.Request) (int, string) { return 200, okBody })
	_ = c.DeleteUser(context.Background(), "alice")
	_ = c.ResetQuota(context.Background(), "alice")
	if len(*calls) != 2 || (*calls)[0].method != http.MethodDelete || (*calls)[0].path != "/v1/users/alice" ||
		(*calls)[1].method != http.MethodPost || (*calls)[1].path != "/v1/users/alice/reset-quota" {
		t.Fatalf("calls = %+v", *calls)
	}
}

func TestUserOctetsParsesMetrics(t *testing.T) {
	metrics := `# HELP telemt_user_octets_from_client_total Per-user total bytes received
# TYPE telemt_user_octets_from_client_total counter
telemt_user_octets_from_client_total{user="alice"} 100
telemt_user_octets_to_client_total{user="alice"} 2500
telemt_user_octets_from_client_total{user="a_x-bd39e6fe"} 7
telemt_user_connections_current{user="alice"} 3
telemt_uptime_seconds 12
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, metrics) }))
	defer srv.Close()
	got, err := (&Client{HTTP: srv.Client()}).UserOctets(context.Background(), srv.URL+"/metrics")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Octets{"alice": {Up: 100, Down: 2500, Connections: 3}, "a_x-bd39e6fe": {Up: 7}}
	if len(got) != len(want) || got["alice"] != want["alice"] || got["a_x-bd39e6fe"] != want["a_x-bd39e6fe"] {
		t.Fatalf("UserOctets = %+v, want %+v", got, want)
	}
}
