package telemt

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// WebProfile is one TG Web Proxy profile as telemt serves it; tgwebproxy converts its own type.
type WebProfile struct {
	Name                 string
	Secret               string
	MaxSessions          int
	MaxStreams           int
	MaxStreamsPerSession int
	// Email is the client a dedicated profile belongs to; shared profiles have none and no limits.
	Email       string
	QuotaBytes  int64
	ExpiresUnix int64
}

// WebInput is everything the WEB process config is built from.
type WebInput struct {
	Hostname      string
	PublicIP      string
	ListenPort    int
	APIPort       int
	MetricsPort   int
	APIAuth       string
	DecoyUpstream string
	StateDir      string
	Carrier       string
	Profiles      []WebProfile
	SocksPort     int
	Tag           string
}

func webSecret(secret string) (key, mode string, err error) {
	s := strings.ToLower(strings.TrimSpace(secret))
	switch {
	case len(s) == 32:
		key, mode = s, "plain"
	case len(s) == 34 && strings.HasPrefix(s, "dd"):
		key, mode = s[2:], "dd"
	default:
		return "", "", fmt.Errorf("WEB supports plain and dd secrets only")
	}
	for _, c := range key {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return "", "", fmt.Errorf("secret is not hex")
		}
	}
	return key, mode, nil
}

// RenderWeb renders the telemt config behind the panel's TLS frontend for TG Web Proxy.
func RenderWeb(in WebInput) (string, error) {
	type prof struct {
		WebProfile
		user, key, mode string
	}
	profs := make([]prof, 0, len(in.Profiles))
	for _, p := range in.Profiles {
		key, mode, err := webSecret(p.Secret)
		if err != nil {
			return "", fmt.Errorf("profile %q: %w", p.Name, err)
		}
		profs = append(profs, prof{WebProfile: p, user: UserName(p.Name), key: key, mode: mode})
	}
	carrier := in.Carrier
	if carrier == "" {
		carrier = "https"
	}
	var b strings.Builder
	b.WriteString("[general]\nuse_middle_proxy = false\n\n")
	b.WriteString("[general.modes]\nclassic = true\nsecure = true\ntls = false\n\n")
	fmt.Fprintf(&b, "[server]\nmetrics_listen = %s\n\n", strconv.Quote(fmt.Sprintf("127.0.0.1:%d", in.MetricsPort)))
	fmt.Fprintf(&b, "[[server.listeners]]\nip = \"127.0.0.1\"\nport = %d\ntransport = \"web\"\nweb_trusted_proxy_cidrs = [\"127.0.0.1/32\", \"::1/128\"]\n\n", in.ListenPort)
	fmt.Fprintf(&b, "[server.api]\nenabled = true\nlisten = %s\nwhitelist = [\"127.0.0.1/32\", \"::1/128\"]\nauth_header = %s\n\n",
		strconv.Quote(fmt.Sprintf("127.0.0.1:%d", in.APIPort)), strconv.Quote(in.APIAuth))
	fmt.Fprintf(&b, "[censorship]\ntls_front_dir = %s\n\n", strconv.Quote(in.StateDir+"/tlsfront"))
	if len(profs) > 0 {
		b.WriteString("[access.users]\n")
		for _, p := range profs {
			fmt.Fprintf(&b, "%s = %s\n", strconv.Quote(p.user), strconv.Quote(p.key))
		}
		b.WriteString("\n")
	}
	limits := func(title string, value func(WebProfile) (string, bool)) {
		var lines []string
		for _, p := range profs {
			if v, ok := value(p.WebProfile); ok {
				lines = append(lines, strconv.Quote(p.user)+" = "+v)
			}
		}
		if len(lines) > 0 {
			b.WriteString("[" + title + "]\n" + strings.Join(lines, "\n") + "\n\n")
		}
	}
	limits("access.user_data_quota", func(p WebProfile) (string, bool) {
		return strconv.FormatInt(p.QuotaBytes, 10), p.QuotaBytes > 0
	})
	limits("access.user_expirations", func(p WebProfile) (string, bool) {
		return strconv.Quote(time.Unix(p.ExpiresUnix, 0).UTC().Format(time.RFC3339)), p.ExpiresUnix > 0
	})
	fmt.Fprintf(&b, "[web]\nenabled = true\ncarrier = %s\n\n", strconv.Quote(carrier))
	fmt.Fprintf(&b, "[[web.vhosts]]\nhost = %s\npublic_addr = %s\n\n", strconv.Quote(in.Hostname), strconv.Quote(in.PublicIP+":443"))
	fmt.Fprintf(&b, "[web.vhosts.decoy]\nmode = \"http_upstream\"\nupstream = %s\n\n", strconv.Quote(in.DecoyUpstream))
	for _, p := range profs {
		fmt.Fprintf(&b, "[[web.vhosts.profiles]]\nuser = %s\nsecret_mode = %s\n", strconv.Quote(p.user), strconv.Quote(p.mode))
		for _, lim := range []struct {
			key string
			v   int
		}{{"max_sessions", p.MaxSessions}, {"max_streams", p.MaxStreams}, {"max_streams_per_session", p.MaxStreamsPerSession}} {
			if lim.v > 0 {
				fmt.Fprintf(&b, "%s = %d\n", lim.key, lim.v)
			}
		}
		b.WriteString("\n")
	}
	b.WriteString(upstreamTOML(in.SocksPort > 0, in.SocksPort))
	return b.String(), nil
}
