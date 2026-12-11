package telemt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to one telemt process's loopback API.
type Client struct {
	BaseURL string
	Auth    string
	HTTP    *http.Client
}

// User is the panel's desired state of one telemt user.
type User struct {
	Name        string
	Secret      string
	AdTag       string
	QuotaBytes  int64
	ExpiresUnix int64
	MaxIPs      int
	Enabled     bool
}

// Octets are per-user counters: Up is from the client, Down is to the client.
type Octets struct {
	Up          int64
	Down        int64
	Connections int64
}

type apiError struct {
	status int
	Code   string `json:"code"`
	Msg    string `json:"message"`
}

func (e *apiError) Error() string {
	return fmt.Sprintf("telemt API %d %s: %s", e.status, e.Code, e.Msg)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (c *Client) do(ctx context.Context, method, path string, body any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if c.Auth != "" {
		req.Header.Set("Authorization", c.Auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var env struct {
		OK    bool      `json:"ok"`
		Error *apiError `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(raw, &env)
	if resp.StatusCode >= 300 || !env.OK {
		e := &apiError{status: resp.StatusCode}
		if env.Error != nil {
			e.Code, e.Msg = env.Error.Code, env.Error.Msg
		}
		return e
	}
	return nil
}

// userFields carries explicit nulls: telemt reads null as "no limit", absent as "keep".
func userFields(u User) map[string]any {
	fields := map[string]any{
		"secret":             u.Secret,
		"enabled":            u.Enabled,
		"user_ad_tag":        nil,
		"data_quota_bytes":   nil,
		"expiration_rfc3339": nil,
		"max_unique_ips":     nil,
	}
	if u.AdTag != "" {
		fields["user_ad_tag"] = u.AdTag
	}
	if u.QuotaBytes > 0 {
		fields["data_quota_bytes"] = u.QuotaBytes
	}
	if u.ExpiresUnix > 0 {
		fields["expiration_rfc3339"] = time.Unix(u.ExpiresUnix, 0).UTC().Format(time.RFC3339)
	}
	if u.MaxIPs > 0 {
		fields["max_unique_ips"] = u.MaxIPs
	}
	return fields
}

// UpsertUser applies the desired user state, creating the user when telemt does not know it.
func (c *Client) UpsertUser(ctx context.Context, u User) error {
	err := c.do(ctx, http.MethodPatch, "/v1/users/"+url.PathEscape(u.Name), userFields(u))
	var ae *apiError
	if !errors.As(err, &ae) || ae.status != http.StatusNotFound {
		return err
	}
	create := userFields(u)
	create["username"] = u.Name
	for k, v := range create {
		if v == nil {
			delete(create, k)
		}
	}
	return c.do(ctx, http.MethodPost, "/v1/users", create)
}

func (c *Client) DeleteUser(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/users/"+url.PathEscape(name), nil)
}

func (c *Client) ResetQuota(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/v1/users/"+url.PathEscape(name)+"/reset-quota", nil)
}

// UserOctets reads the per-user traffic counters from telemt's Prometheus endpoint.
func (c *Client) UserOctets(ctx context.Context, metricsURL string) (map[string]Octets, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metricsURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telemt metrics: HTTP %d", resp.StatusCode)
	}
	out := map[string]Octets{}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		up := strings.HasPrefix(line, `telemt_user_octets_from_client_total{user="`)
		down := strings.HasPrefix(line, `telemt_user_octets_to_client_total{user="`)
		conns := strings.HasPrefix(line, `telemt_user_connections_current{user="`)
		if !up && !down && !conns {
			continue
		}
		start := strings.Index(line, `"`) + 1
		end := strings.Index(line[start:], `"`)
		if end < 0 {
			continue
		}
		name := line[start : start+end]
		value, err := strconv.ParseInt(strings.TrimSpace(line[strings.LastIndex(line, " ")+1:]), 10, 64)
		if err != nil {
			continue
		}
		o := out[name]
		switch {
		case up:
			o.Up = value
		case down:
			o.Down = value
		default:
			o.Connections = value
		}
		out[name] = o
	}
	return out, scanner.Err()
}
