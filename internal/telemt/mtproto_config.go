package telemt

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

var (
	validUserName  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	invalidNameRun = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
)

const maxUserName = 64

// UserName maps a client email to a telemt user; telemt rejects '@', so such names get a hash suffix.
func UserName(email string) string {
	if validUserName.MatchString(email) {
		return email
	}
	suffix := "-" + shortHash(email)
	base := invalidNameRun.ReplaceAllString(email, "_")
	if len(base) > maxUserName-len(suffix) {
		base = base[:maxUserName-len(suffix)]
	}
	return base + suffix
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

// SplitFakeTLSSecret splits a stored "ee"+key+hex(domain) client secret into telemt's user key and domain.
func SplitFakeTLSSecret(secret string) (key, domain string, err error) {
	s := strings.ToLower(strings.TrimSpace(secret))
	if !strings.HasPrefix(s, "ee") || len(s) <= 34 {
		return "", "", errors.New("not a FakeTLS (ee) secret with a domain")
	}
	key = s[2:34]
	if _, err := hex.DecodeString(key); err != nil {
		return "", "", fmt.Errorf("secret key is not hex: %w", err)
	}
	raw, err := hex.DecodeString(s[34:])
	if err != nil || len(raw) == 0 {
		return "", "", errors.New("secret domain is not hex")
	}
	return key, string(raw), nil
}

// RenderMTProto renders the telemt config serving one MTProto inbound.
func RenderMTProto(inst mtproto.Instance, apiPort, metricsPort int, apiAuth, stateDir string) (string, error) {
	type user struct {
		name string
		mtproto.SecretEntry
		key string
	}
	var users []user
	var domains []string
	useMiddle := false
	for _, e := range inst.Secrets {
		key, domain, err := SplitFakeTLSSecret(e.Secret)
		if err != nil {
			logger.Warningf("telemt: inbound %d client %q skipped: %v", inst.Id, e.Name, err)
			continue
		}
		users = append(users, user{name: UserName(e.Name), SecretEntry: e, key: key})
		if !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
		if e.AdTag != "" {
			useMiddle = true
		}
	}
	if len(users) == 0 {
		return "", fmt.Errorf("inbound %d has no client with a FakeTLS secret", inst.Id)
	}
	slices.SortFunc(users, func(a, b user) int { return strings.Compare(a.name, b.name) })
	primary := domains[0]
	slices.Sort(domains)

	var b strings.Builder
	fmt.Fprintf(&b, "[general]\nuse_middle_proxy = %t\n\n", useMiddle)
	b.WriteString("[general.modes]\nclassic = false\nsecure = false\ntls = true\n\n")
	fmt.Fprintf(&b, "[server]\nport = %d\nmetrics_listen = %s\n\n", inst.Port, strconv.Quote(fmt.Sprintf("127.0.0.1:%d", metricsPort)))
	listen := inst.Listen
	if listen == "" {
		listen = "0.0.0.0"
	}
	fmt.Fprintf(&b, "[[server.listeners]]\nip = %s\n\n", strconv.Quote(listen))
	fmt.Fprintf(&b, "[server.api]\nenabled = true\nlisten = %s\nwhitelist = [\"127.0.0.1/32\", \"::1/128\"]\nauth_header = %s\n\n",
		strconv.Quote(fmt.Sprintf("127.0.0.1:%d", apiPort)), strconv.Quote(apiAuth))
	fmt.Fprintf(&b, "[censorship]\ntls_domain = %s\n", strconv.Quote(primary))
	if extra := slices.DeleteFunc(slices.Clone(domains), func(d string) bool { return d == primary }); len(extra) > 0 {
		quoted := make([]string, len(extra))
		for i, d := range extra {
			quoted[i] = strconv.Quote(d)
		}
		fmt.Fprintf(&b, "tls_domains = [%s]\n", strings.Join(quoted, ", "))
	}
	fmt.Fprintf(&b, "mask = true\ntls_front_dir = %s\n\n", strconv.Quote(stateDir+"/tlsfront"))

	section := func(title string, value func(user) (string, bool)) {
		var lines []string
		for _, u := range users {
			if v, ok := value(u); ok {
				lines = append(lines, strconv.Quote(u.name)+" = "+v)
			}
		}
		if len(lines) > 0 {
			b.WriteString("[" + title + "]\n" + strings.Join(lines, "\n") + "\n\n")
		}
	}
	section("access.users", func(u user) (string, bool) { return strconv.Quote(u.key), true })
	section("access.user_ad_tags", func(u user) (string, bool) { return strconv.Quote(u.AdTag), u.AdTag != "" })
	section("access.user_data_quota", func(u user) (string, bool) {
		return strconv.FormatInt(u.QuotaBytes, 10), u.QuotaBytes > 0
	})
	section("access.user_expirations", func(u user) (string, bool) {
		return strconv.Quote(time.Unix(u.ExpiresUnix, 0).UTC().Format(time.RFC3339)), u.ExpiresUnix > 0
	})
	section("access.user_max_unique_ips", func(u user) (string, bool) { return strconv.Itoa(u.MaxIPs), u.MaxIPs > 0 })

	b.WriteString(upstreamTOML(inst.RouteThroughXray, inst.XrayRoutePort))
	return b.String(), nil
}

// upstreamTOML routes telemt through the panel's loopback SOCKS bridge into Xray, or straight out.
func upstreamTOML(throughXray bool, socksPort int) string {
	if throughXray && socksPort > 0 {
		return fmt.Sprintf("[[upstreams]]\ntype = \"socks5\"\naddress = \"127.0.0.1:%d\"\n", socksPort)
	}
	return "[[upstreams]]\ntype = \"direct\"\n"
}
