package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const vpnRulesDefaultDir = "/var/lib/r28s/vpn-rules"

var supportedLanguages = map[string]bool{
	"ru": true, "en": true, "zh": true, "es": true, "de": true,
	"fr": true, "pt": true, "it": true, "tr": true, "ja": true,
}

var validAdFilterCategories = map[string]bool{
	"ads_all":   true,
	"adguard":   true,
	"telemetry": true,
	"win_spy":   true,
	"porn":      true,
	"social":    true,
}

var coreAdBlockSuffixes = []string{
	"doubleclick.net",
	"googlesyndication.com",
	"googleadservices.com",
	"google-analytics.com",
	"adservice.google.com",
	"pagead2.googlesyndication.com",
	"ads.youtube.com",
	"an.yandex.ru",
	"mc.yandex.ru",
	"adfox.ru",
	"bs.yandex.ru",
	"yabs.yandex.ru",
	"ads.facebook.com",
	"pixel.facebook.com",
	"ads.tiktok.com",
	"analytics.tiktok.com",
	"ads-api.twitter.com",
	"unityads.unity3d.com",
	"applovin.com",
	"ironsrc.com",
	"vungle.com",
	"taboola.com",
	"outbrain.com",
	"criteo.com",
	"pubmatic.com",
	"scorecardresearch.com",
	"hotjar.com",
	"appsflyer.com",
	"adjust.com",
	"telemetry.microsoft.com",
}

type VPNProfile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URI        string `json:"uri"`
	Protocol   string `json:"protocol"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	UUID       string `json:"uuid,omitempty"`
	Password   string `json:"password,omitempty"`
	Username   string `json:"username,omitempty"`
	Method     string `json:"method,omitempty"`
	Plugin     string `json:"plugin,omitempty"`
	PluginOpts string `json:"plugin_opts,omitempty"`
	Transport  string `json:"transport"`
	Security   string `json:"security"`
	SNI        string `json:"sni,omitempty"`
	PBK        string `json:"pbk,omitempty"`
	SID        string `json:"sid,omitempty"`
	FP         string `json:"fp,omitempty"`
	Flow       string `json:"flow,omitempty"`
	Path       string `json:"path,omitempty"`
	HostHeader string `json:"host_header,omitempty"`
	ALPN       string `json:"alpn,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	Obfs       string `json:"obfs,omitempty"`
	ObfsPass   string `json:"obfs_pass,omitempty"`
	Congestion string `json:"congestion,omitempty"`
	PublicKey  string `json:"public_key,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	LocalAddr  string `json:"local_addr,omitempty"`
	MTU        int    `json:"mtu,omitempty"`
	Reserved   []int  `json:"reserved,omitempty"`
	Engine     string `json:"engine"`
	PingMS     int    `json:"ping_ms"`
	PingOK     bool   `json:"ping_ok"`
	AutoStart  bool   `json:"auto_start"`
	Enabled    bool   `json:"enabled"`
}

type VPNSubscription struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	URL      string       `json:"url"`
	SyncedAt string       `json:"synced_at"`
	Status   string       `json:"status"`
	Nodes    []VPNProfile `json:"nodes"`
}

type RouteProfile struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Final      string           `json:"final"`
	Direct     string           `json:"direct"`
	Proxy      string           `json:"proxy"`
	Block      string           `json:"block"`
	GeoPresets []string         `json:"geo_presets"`
	Advanced   []map[string]any `json:"advanced"`
}

type ClientRoute struct {
	IP     string `json:"ip"`
	Name   string `json:"name"`
	Action string `json:"action"` // "proxy", "direct", "block"
}

type VPNAdFilter struct {
	Enabled      bool     `json:"enabled"`
	ApplyDnsmasq bool     `json:"apply_dnsmasq"`
	Categories   []string `json:"categories"`
	CustomBlock  []string `json:"custom_block"`
	CustomAllow  []string `json:"custom_allow"`
}

type VPNClientSettings struct {
	Engine          string `json:"engine"`
	RouteLAN        bool   `json:"route_lan"`
	DNSHijack       bool   `json:"dns_hijack"`
	KillSwitch      bool   `json:"kill_switch"`
	AWGEngine       string `json:"awg_engine"`
	FailoverMode    bool   `json:"failover_mode"`
	RouteScope      string `json:"route_scope"`
	SocksPort       int    `json:"socks_port"`
	HTTPPort        int    `json:"http_port"`
	TProxyPort      int    `json:"tproxy_port"`
	DNSPort         int    `json:"dns_port"`
	DomainStrategy  string `json:"domain_strategy"`
	PrivateOutbound string `json:"private_outbound"`
	DNSServers      string `json:"dns_servers"`
	DNSQuery        string `json:"dns_query"`
	DomainResolver  string `json:"domain_resolver"`
	AutoDetectIface bool   `json:"auto_detect_iface"`
	TUNStack        string `json:"tun_stack"`
	TUNMTU          int    `json:"tun_mtu"`
	TUNStrictRoute  bool   `json:"tun_strict_route"`
}

type ZapretStrategy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Desc string `json:"desc"`
	Args string `json:"args"`
}

type ZapretConfig struct {
	Enabled          bool             `json:"enabled"`
	AutoStart        bool             `json:"auto_start"`
	ApplyFW          bool             `json:"apply_fw"`
	DisableIPv6      bool             `json:"disable_ipv6"`
	FilterICMP       bool             `json:"filter_icmp"`
	FlowOffload      string           `json:"flow_offload"`
	ModeFilter       string           `json:"mode_filter"`
	TCPPorts         string           `json:"tcp_ports"`
	UDPPorts         string           `json:"udp_ports"`
	ActiveStrategy   string           `json:"active_strategy"`
	Favorites        []string         `json:"favorites"`
	CustomStrategies []ZapretStrategy `json:"custom_strategies"`
	HostsUser        []string         `json:"hosts_user"`
	HostsExclude     []string         `json:"hosts_exclude"`
	IpsetUser        []string         `json:"ipset_user"`
}

type VPNClientStore struct {
	ManualProfiles    []VPNProfile      `json:"manual_profiles"`
	Subscriptions     []VPNSubscription `json:"subscriptions"`
	RouteProfiles     []RouteProfile    `json:"route_profiles"`
	ClientRoutes      []ClientRoute     `json:"client_routes"`
	AdFilter          VPNAdFilter       `json:"ad_filter"`
	ActiveRouteID     string            `json:"active_route_id"`
	ActiveProfileID   string            `json:"active_profile_id"`
	ActiveSubID       string            `json:"active_sub_id,omitempty"`
	ActiveFailoverIDs []string          `json:"active_failover_ids,omitempty"`
	ActiveMode        string            `json:"active_mode"` // "single" | "failover"
	WGAutoStart       bool              `json:"wg_auto_start"`
	AWGAutoStart      bool              `json:"awg_auto_start"`
	OVPNAutoStart     bool              `json:"ovpn_auto_start"`
	Settings          VPNClientSettings `json:"settings"`
	Zapret            ZapretConfig      `json:"zapret"`
}

var defaultZapretHosts = []string{
	"youtube.com",
	"youtu.be",
	"yt.be",
	"googlevideo.com",
	"ytimg.com",
	"ggpht.com",
	"yt3.ggpht.com",
	"youtube-nocookie.com",
	"youtubekids.com",
	"youtubei.googleapis.com",
	"jnn-pa.googleapis.com",
	"video.google.com",
	"googleusercontent.com",
	"discord.com",
	"discord.gg",
	"discordapp.com",
	"discordapp.net",
	"discord.media",
	"discordcdn.com",
	"instagram.com",
	"cdninstagram.com",
	"facebook.com",
	"fbcdn.net",
	"x.com",
	"twitter.com",
	"twimg.com",
}

var reZapretDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

func defaultVPNAdFilter() VPNAdFilter {
	return VPNAdFilter{
		Enabled:      true,
		ApplyDnsmasq: true,
		Categories:   []string{"ads_all", "adguard"},
		CustomBlock:  []string{},
		CustomAllow:  []string{},
	}
}

func defaultVPNClientStore() VPNClientStore {
	return VPNClientStore{
		ManualProfiles: []VPNProfile{},
		Subscriptions:  []VPNSubscription{},
		RouteProfiles: []RouteProfile{
			{
				ID:         "default",
				Name:       "Default",
				Final:      "proxy",
				Direct:     "domain_suffix:.ru\ndomain_suffix:.local",
				Proxy:      "",
				Block:      "",
				GeoPresets: []string{"ru_direct"},
				Advanced:   []map[string]any{},
			},
		},
		ClientRoutes:  []ClientRoute{},
		AdFilter:      defaultVPNAdFilter(),
		ActiveRouteID: "default",
		ActiveMode:    "single",
		Settings: VPNClientSettings{
			Engine:          "sing-box",
			RouteLAN:        true,
			DNSHijack:       true,
			KillSwitch:      false,
			AWGEngine:       "userspace",
			FailoverMode:    false,
			RouteScope:      "shared",
			SocksPort:       10808,
			HTTPPort:        10809,
			TProxyPort:      12345,
			DNSPort:         1053,
			DomainStrategy:  "prefer_ipv4",
			PrivateOutbound: "direct",
			DNSServers:      "1.1.1.1, 8.8.8.8",
			DNSQuery:        "UseIPv4",
			DomainResolver:  "dns-direct",
			AutoDetectIface: true,
			TUNStack:        "gvisor",
			TUNMTU:          1400,
			TUNStrictRoute:  false,
		},
		Zapret: ZapretConfig{
			AutoStart:        false,
			ApplyFW:          true,
			DisableIPv6:      false,
			FilterICMP:       false,
			FlowOffload:      "donttouch",
			ModeFilter:       "hostlist",
			TCPPorts:         "80,443",
			UDPPorts:         "443",
			ActiveStrategy:   "general",
			Favorites:        []string{"general", "youtube-discord"},
			CustomStrategies: []ZapretStrategy{},
			HostsUser:        append([]string{}, defaultZapretHosts...),
			HostsExclude:     []string{},
			IpsetUser:        []string{},
		},
	}
}

func (s *Server) vpnStorePath() string {
	return filepath.Join(filepath.Dir(s.cfgPath), "vpn-client.json")
}

func (s *Server) loadVPNStoreLocked() VPNClientStore {
	st := defaultVPNClientStore()
	data, err := os.ReadFile(s.vpnStorePath())
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return defaultVPNClientStore()
	}
	if st.ManualProfiles == nil {
		st.ManualProfiles = []VPNProfile{}
	}
	if st.Subscriptions == nil {
		st.Subscriptions = []VPNSubscription{}
	}
	if len(st.RouteProfiles) == 0 {
		st.RouteProfiles = defaultVPNClientStore().RouteProfiles
		st.ActiveRouteID = "default"
	}
	for i := range st.RouteProfiles {
		if st.RouteProfiles[i].GeoPresets == nil {
			st.RouteProfiles[i].GeoPresets = []string{}
		}
		if st.RouteProfiles[i].Advanced == nil {
			st.RouteProfiles[i].Advanced = []map[string]any{}
		}
	}
	if st.ClientRoutes == nil {
		st.ClientRoutes = []ClientRoute{}
	}
	if st.AdFilter.Categories == nil {
		st.AdFilter.Categories = []string{}
	}
	if st.AdFilter.CustomBlock == nil {
		st.AdFilter.CustomBlock = []string{}
	}
	if st.AdFilter.CustomAllow == nil {
		st.AdFilter.CustomAllow = []string{}
	}
	if st.ActiveRouteID == "" {
		st.ActiveRouteID = st.RouteProfiles[0].ID
	}
	if st.ActiveMode == "" {
		st.ActiveMode = "single"
	}
	if st.Settings.Engine == "" {
		st.Settings.Engine = "sing-box"
	}
	if st.Settings.AWGEngine == "" {
		st.Settings.AWGEngine = "userspace"
	}
	if st.Settings.SocksPort <= 0 {
		st.Settings.SocksPort = 10808
	}
	if st.Settings.HTTPPort <= 0 {
		st.Settings.HTTPPort = 10809
	}
	if st.Settings.TProxyPort <= 0 {
		st.Settings.TProxyPort = 12345
	}
	if st.Settings.DNSPort <= 0 {
		st.Settings.DNSPort = 1053
	}
	if st.Settings.TUNMTU <= 0 {
		st.Settings.TUNMTU = 1400
	}
	if st.Settings.TUNStack == "" {
		st.Settings.TUNStack = "gvisor"
	}
	if st.Zapret.Favorites == nil {
		st.Zapret.Favorites = []string{}
	}
	if st.Zapret.CustomStrategies == nil {
		st.Zapret.CustomStrategies = []ZapretStrategy{}
	}
	if st.Zapret.HostsUser == nil {
		st.Zapret.HostsUser = []string{}
	}
	if st.Zapret.HostsExclude == nil {
		st.Zapret.HostsExclude = []string{}
	}
	if st.Zapret.IpsetUser == nil {
		st.Zapret.IpsetUser = []string{}
	}
	return st
}

func (s *Server) saveVPNStoreLocked(st VPNClientStore) error {
	p := s.vpnStorePath()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func decodeBase64Flexible(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

func newProfileID() string {
	id, err := randomHex(6)
	if err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return id
}

func parseReservedBytes(s string) []int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []int
	for _, tok := range strings.Split(s, ",") {
		v, err := strconv.Atoi(strings.TrimSpace(tok))
		if err != nil || v < 0 || v > 255 {
			return nil
		}
		out = append(out, v)
	}
	if len(out) == 3 {
		return out
	}
	return nil
}

func parseVPNURI(rawURI, fallbackName string) (VPNProfile, error) {
	rawURI = strings.TrimSpace(rawURI)
	if rawURI == "" {
		return VPNProfile{}, errors.New("empty URI")
	}
	low := strings.ToLower(rawURI)

	if strings.HasPrefix(low, "vmess://") {
		payload, err := decodeBase64Flexible(rawURI[len("vmess://"):])
		if err != nil {
			return VPNProfile{}, errors.New("invalid vmess base64")
		}
		var m map[string]any
		if err := json.Unmarshal(payload, &m); err != nil {
			return VPNProfile{}, errors.New("invalid vmess json")
		}
		str := func(k string) string {
			if v, ok := m[k]; ok && v != nil {
				return strings.TrimSpace(fmt.Sprint(v))
			}
			return ""
		}
		port, _ := strconv.Atoi(str("port"))
		host := str("add")
		if host == "" || port <= 0 {
			return VPNProfile{}, errors.New("vmess missing host/port")
		}
		name := str("ps")
		if name == "" {
			name = fallbackName
		}
		if name == "" {
			name = host
		}
		trans := str("net")
		if trans == "" {
			trans = "tcp"
		}
		sec := str("tls")
		if sec == "" {
			sec = "none"
		}
		return VPNProfile{
			ID:         newProfileID(),
			Name:       name,
			URI:        rawURI,
			Protocol:   "vmess",
			Host:       host,
			Port:       port,
			UUID:       str("id"),
			Transport:  trans,
			Security:   sec,
			SNI:        str("sni"),
			HostHeader: str("host"),
			Path:       str("path"),
			ALPN:       str("alpn"),
			FP:         str("fp"),
			Engine:     "sing-box",
			Enabled:    true,
		}, nil
	}

	if strings.HasPrefix(low, "ss://") {
		rest := rawURI[len("ss://"):]
		frag := ""
		if idx := strings.IndexByte(rest, '#'); idx >= 0 {
			frag, _ = url.QueryUnescape(rest[idx+1:])
			rest = rest[:idx]
		}
		pluginName, pluginOpts := "", ""
		method, pass, host := "", "", ""
		port := 0
		if at := strings.LastIndexByte(rest, '@'); at >= 0 {
			userinfo := rest[:at]
			hostPort := rest[at+1:]
			if q := strings.IndexByte(hostPort, '?'); q >= 0 {
				if qv, err := url.ParseQuery(hostPort[q+1:]); err == nil {
					if pl := strings.TrimSpace(qv.Get("plugin")); pl != "" {
						parts := strings.SplitN(pl, ";", 2)
						pluginName = strings.TrimSpace(parts[0])
						if len(parts) == 2 {
							pluginOpts = strings.TrimSpace(parts[1])
						}
					}
				}
				hostPort = hostPort[:q]
			}
			hostPort = strings.TrimSuffix(hostPort, "/")
			if unesc, err := url.PathUnescape(userinfo); err == nil {
				userinfo = unesc
			}
			if dec, err := decodeBase64Flexible(userinfo); err == nil {
				userinfo = string(dec)
			}
			if col := strings.IndexByte(userinfo, ':'); col >= 0 {
				method = userinfo[:col]
				pass = userinfo[col+1:]
			}
			h, pStr, err := net.SplitHostPort(hostPort)
			if err != nil {
				return VPNProfile{}, errors.New("invalid ss host:port")
			}
			host = h
			port, _ = strconv.Atoi(pStr)
		} else {
			if q := strings.IndexByte(rest, '?'); q >= 0 {
				if qv, err := url.ParseQuery(rest[q+1:]); err == nil {
					if pl := strings.TrimSpace(qv.Get("plugin")); pl != "" {
						parts := strings.SplitN(pl, ";", 2)
						pluginName = strings.TrimSpace(parts[0])
						if len(parts) == 2 {
							pluginOpts = strings.TrimSpace(parts[1])
						}
					}
				}
				rest = rest[:q]
			}
			rest = strings.TrimSuffix(rest, "/")
			if unesc, err := url.PathUnescape(rest); err == nil {
				rest = unesc
			}
			dec, err := decodeBase64Flexible(rest)
			if err != nil {
				return VPNProfile{}, errors.New("invalid ss base64")
			}
			s := string(dec)
			at := strings.LastIndexByte(s, '@')
			if at < 0 {
				return VPNProfile{}, errors.New("invalid ss format")
			}
			userinfo := s[:at]
			if col := strings.IndexByte(userinfo, ':'); col >= 0 {
				method = userinfo[:col]
				pass = userinfo[col+1:]
			}
			h, pStr, err := net.SplitHostPort(strings.TrimSuffix(s[at+1:], "/"))
			if err != nil {
				return VPNProfile{}, errors.New("invalid ss host:port")
			}
			host = h
			port, _ = strconv.Atoi(pStr)
		}
		if host == "" || port <= 0 {
			return VPNProfile{}, errors.New("ss missing host/port")
		}
		name := strings.TrimSpace(frag)
		if name == "" {
			name = fallbackName
		}
		if name == "" {
			name = host
		}
		return VPNProfile{
			ID:         newProfileID(),
			Name:       name,
			URI:        rawURI,
			Protocol:   "shadowsocks",
			Host:       host,
			Port:       port,
			Method:     method,
			Password:   pass,
			Plugin:     pluginName,
			PluginOpts: pluginOpts,
			Transport:  "tcp",
			Security:   "none",
			Engine:     "sing-box",
			Enabled:    true,
		}, nil
	}

	u, err := url.Parse(rawURI)
	if err != nil {
		return VPNProfile{}, err
	}
	scheme := strings.ToLower(u.Scheme)
	proto := scheme
	switch scheme {
	case "vless", "trojan", "tuic":
	case "hysteria2", "hy2":
		proto = "hysteria2"
	case "wireguard", "wg":
		proto = "wireguard"
	case "socks", "socks5":
		proto = "socks"
	case "http", "https":
		proto = "http"
	default:
		return VPNProfile{}, fmt.Errorf("unsupported scheme: %s", scheme)
	}

	host := u.Hostname()
	portStr := u.Port()
	port, _ := strconv.Atoi(portStr)
	if port <= 0 {
		switch proto {
		case "wireguard":
			port = 51820
		case "socks":
			port = 1080
		case "http":
			if scheme == "https" {
				port = 443
			} else {
				port = 8080
			}
		default:
			port = 443
		}
	}
	if host == "" {
		return VPNProfile{}, errors.New("missing host")
	}

	q := u.Query()
	trans := q.Get("type")
	if trans == "" {
		switch proto {
		case "hysteria2", "tuic", "wireguard":
			trans = "udp"
		default:
			trans = "tcp"
		}
	}
	sec := q.Get("security")
	if sec == "" {
		switch proto {
		case "trojan", "hysteria2", "tuic":
			sec = "tls"
		case "http":
			if scheme == "https" {
				sec = "tls"
			} else {
				sec = "none"
			}
		default:
			sec = "none"
		}
	}
	name := strings.TrimSpace(u.Fragment)
	if name == "" {
		name = strings.TrimSpace(fallbackName)
	}
	if name == "" {
		name = host
	}
	pathVal := q.Get("path")
	if pathVal == "" && trans == "grpc" {
		pathVal = q.Get("serviceName")
	}
	insecure := q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true") ||
		q.Get("allowInsecure") == "1" || strings.EqualFold(q.Get("allowInsecure"), "true")
	mtuVal, _ := strconv.Atoi(q.Get("mtu"))

	p := VPNProfile{
		ID:         newProfileID(),
		Name:       name,
		URI:        rawURI,
		Protocol:   proto,
		Host:       host,
		Port:       port,
		Transport:  trans,
		Security:   sec,
		SNI:        q.Get("sni"),
		PBK:        q.Get("pbk"),
		SID:        q.Get("sid"),
		FP:         q.Get("fp"),
		Flow:       q.Get("flow"),
		Path:       pathVal,
		HostHeader: q.Get("host"),
		ALPN:       q.Get("alpn"),
		Insecure:   insecure,
		Obfs:       q.Get("obfs"),
		ObfsPass:   q.Get("obfs-password"),
		Congestion: q.Get("congestion_control"),
		MTU:        mtuVal,
		Engine:     "sing-box",
		Enabled:    true,
	}

	switch proto {
	case "vless":
		p.UUID = u.User.Username()
	case "tuic":
		p.UUID = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			p.Password = pw
		}
	case "wireguard":
		p.PrivateKey = u.User.Username()
		p.PublicKey = q.Get("publickey")
		p.LocalAddr = q.Get("address")
		p.Reserved = parseReservedBytes(q.Get("reserved"))
		if p.PrivateKey == "" || p.PublicKey == "" {
			return VPNProfile{}, errors.New("wireguard URI requires privatekey and publickey")
		}
	case "socks", "http":
		if u.User != nil {
			p.Username = u.User.Username()
			if pw, ok := u.User.Password(); ok {
				p.Password = pw
			}
		}
	default:
		p.Password = u.User.Username()
		if pw, ok := u.User.Password(); ok && pw != "" {
			p.Password = u.User.Username() + ":" + pw
		}
	}
	return p, nil
}

func parseNodesFromText(text string) []VPNProfile {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]VPNProfile, 0)
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if p, err := parseVPNURI(ln, ""); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func isBlockedSubscriptionHost(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return strings.EqualFold(host, "localhost")
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func fetchSubscriptionNodes(rawURL string) ([]VPNProfile, error) {
	rawURL = strings.TrimSpace(rawURL)
	if strings.HasPrefix(strings.ToLower(rawURL), "happ://add/") {
		rawURL = strings.TrimSpace(rawURL[len("happ://add/"):])
	}
	// Check HTTP/HTTPS subscription URLs FIRST before parseVPNURI (which treats http/https as a proxy)
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		client := &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if isBlockedSubscriptionHost(req.URL.Hostname()) {
					return errors.New("subscription redirect host is not allowed")
				}
				return nil
			},
		}
		req, err := http.NewRequest("GET", rawURL, nil)
		if err != nil {
			return nil, err
		}
		if isBlockedSubscriptionHost(req.URL.Hostname()) {
			return nil, errors.New("subscription URL host is not allowed")
		}
		req.Header.Set("User-Agent", "v2rayNG/1.8.23 sing-box/1.12 NanoCore/3.0")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		txt := strings.TrimSpace(string(body))
		nodes := parseNodesFromText(txt)
		if len(nodes) > 0 {
			return nodes, nil
		}
		if dec, err := decodeBase64Flexible(txt); err == nil {
			nodes = parseNodesFromText(string(dec))
		}
		if len(nodes) == 0 {
			return nil, errors.New("no supported VPN nodes found in subscription")
		}
		return nodes, nil
	}
	if p, err := parseVPNURI(rawURL, ""); err == nil {
		return []VPNProfile{p}, nil
	}
	if dec, err := decodeBase64Flexible(rawURL); err == nil {
		nodes := parseNodesFromText(string(dec))
		if len(nodes) > 0 {
			return nodes, nil
		}
	}
	return nil, errors.New("unsupported subscription URL or format")
}

func tcpPingHost(host string, port int) (int, bool) {
	if host == "" || port <= 0 {
		return 0, false
	}
	t0 := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		return 0, false
	}
	_ = conn.Close()
	ms := int(time.Since(t0).Milliseconds())
	if ms < 1 {
		ms = 1
	}
	return ms, true
}

func pingProfilesParallel(profiles []VPNProfile) map[string]struct {
	ms int
	ok bool
} {
	type res struct {
		id string
		ms int
		ok bool
	}
	out := make(map[string]struct {
		ms int
		ok bool
	}, len(profiles))
	if len(profiles) == 0 {
		return out
	}
	sem := make(chan struct{}, 10)
	ch := make(chan res, len(profiles))
	var wg sync.WaitGroup
	for _, p := range profiles {
		wg.Add(1)
		go func(pr VPNProfile) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ms, ok := tcpPingHost(pr.Host, pr.Port)
			ch <- res{id: pr.ID, ms: ms, ok: ok}
		}(p)
	}
	go func() {
		wg.Wait()
		close(ch)
	}()
	for r := range ch {
		out[r.id] = struct {
			ms int
			ok bool
		}{ms: r.ms, ok: r.ok}
	}
	return out
}

func splitRuleEntries(raw string) (domains, suffixes, keywords, regexes, cidrs []string) {
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(ln)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		low := strings.ToLower(s)
		switch {
		case strings.HasPrefix(low, "domain_suffix:"):
			suffixes = append(suffixes, strings.TrimSpace(s[len("domain_suffix:"):]))
		case strings.HasPrefix(low, "domain_keyword:"):
			keywords = append(keywords, strings.TrimSpace(s[len("domain_keyword:"):]))
		case strings.HasPrefix(low, "domain_regex:"):
			regexes = append(regexes, strings.TrimSpace(s[len("domain_regex:"):]))
		case strings.HasPrefix(low, "domain:"):
			domains = append(domains, strings.TrimSpace(s[len("domain:"):]))
		case strings.HasPrefix(low, "ip:"):
			v := strings.TrimSpace(s[len("ip:"):])
			if !strings.Contains(v, "/") && net.ParseIP(v) != nil {
				if net.ParseIP(v).To4() != nil {
					v += "/32"
				} else {
					v += "/128"
				}
			}
			cidrs = append(cidrs, v)
		case strings.Contains(s, "/"):
			if _, _, err := net.ParseCIDR(s); err == nil {
				cidrs = append(cidrs, s)
			}
		case net.ParseIP(s) != nil:
			if net.ParseIP(s).To4() != nil {
				cidrs = append(cidrs, s+"/32")
			} else {
				cidrs = append(cidrs, s+"/128")
			}
		default:
			domains = append(domains, s)
		}
	}
	return
}

func makeListRouteRule(outbound, raw string) []map[string]any {
	domains, suffixes, keywords, regexes, cidrs := splitRuleEntries(raw)
	if len(domains)+len(suffixes)+len(keywords)+len(regexes)+len(cidrs) == 0 {
		return nil
	}
	var rule map[string]any
	if outbound == "block" {
		rule = map[string]any{"action": "reject"}
	} else {
		rule = map[string]any{"action": "route", "outbound": outbound}
	}
	if len(domains) > 0 {
		rule["domain"] = domains
	}
	if len(suffixes) > 0 {
		rule["domain_suffix"] = suffixes
	}
	if len(keywords) > 0 {
		rule["domain_keyword"] = keywords
	}
	if len(regexes) > 0 {
		rule["domain_regex"] = regexes
	}
	if len(cidrs) > 0 {
		rule["ip_cidr"] = cidrs
	}
	return []map[string]any{rule}
}

func normalizeDomainList(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		s := strings.ToLower(strings.TrimSpace(raw))
		s = strings.TrimPrefix(s, "domain_suffix:")
		s = strings.TrimPrefix(s, "domain:")
		s = strings.TrimPrefix(s, ".")
		s = strings.TrimSpace(s)
		if s == "" || strings.ContainsAny(s, " \t\r\n/\\;") || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func localRuleSetExists(rulesDir, tag string) (string, bool) {
	p := filepath.Join(rulesDir, tag+".srs")
	info, err := os.Stat(p)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", false
	}
	return p, true
}

func readWanDHCPDNS() string {
	data, err := os.ReadFile("/run/r28s-wan-dns")
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(data), "\n") {
		ip := strings.TrimSpace(ln)
		if isValidIPv4(ip) {
			return ip
		}
	}
	return ""
}

func buildWireGuardEndpoint(tag string, p VPNProfile) (map[string]any, error) {
	if p.Host == "" || p.Port <= 0 {
		return nil, errors.New("wireguard profile missing host/port")
	}
	addrList := []string{"172.19.1.2/32"}
	if p.LocalAddr != "" {
		addrList = []string{}
		for _, a := range strings.Split(p.LocalAddr, ",") {
			a = strings.TrimSpace(a)
			if a != "" {
				if !strings.Contains(a, "/") {
					if ip := net.ParseIP(a); ip != nil && ip.To4() == nil {
						a += "/128"
					} else {
						a += "/32"
					}
				}
				addrList = append(addrList, a)
			}
		}
		if len(addrList) == 0 {
			addrList = []string{"172.19.1.2/32"}
		}
	}
	peer := map[string]any{
		"address":     p.Host,
		"port":        p.Port,
		"public_key":  p.PublicKey,
		"allowed_ips": []string{"0.0.0.0/0"},
	}
	if len(p.Reserved) == 3 {
		peer["reserved"] = p.Reserved
	}
	mtu := p.MTU
	if mtu <= 0 {
		mtu = 1400
	}
	return map[string]any{
		"type":        "wireguard",
		"tag":         tag,
		"address":     addrList,
		"private_key": p.PrivateKey,
		"peers":       []map[string]any{peer},
		"mtu":         mtu,
	}, nil
}

func buildSingleOutbound(tag string, p VPNProfile) (map[string]any, error) {
	if p.Host == "" || p.Port <= 0 {
		return nil, errors.New("profile missing host/port")
	}
	out := map[string]any{
		"tag":         tag,
		"server":      p.Host,
		"server_port": p.Port,
	}
	switch p.Protocol {
	case "vless":
		out["type"] = "vless"
		out["uuid"] = p.UUID
		flow := strings.TrimSpace(p.Flow)
		if flow == "xtls-rprx-vision-udp443" {
			flow = "xtls-rprx-vision"
		}
		if flow != "" {
			out["flow"] = flow
		}
		out["packet_encoding"] = "xudp"
	case "trojan":
		out["type"] = "trojan"
		out["password"] = p.Password
	case "shadowsocks":
		out["type"] = "shadowsocks"
		out["method"] = p.Method
		out["password"] = p.Password
		if p.Plugin != "" {
			out["plugin"] = p.Plugin
			if p.PluginOpts != "" {
				out["plugin_opts"] = p.PluginOpts
			}
		}
	case "hysteria2":
		out["type"] = "hysteria2"
		out["password"] = p.Password
		if p.Obfs != "" {
			out["obfs"] = map[string]any{"type": p.Obfs, "password": p.ObfsPass}
		}
	case "tuic":
		out["type"] = "tuic"
		out["uuid"] = p.UUID
		out["password"] = p.Password
		cc := p.Congestion
		if cc == "" {
			cc = "bbr"
		}
		out["congestion_control"] = cc
	case "vmess":
		out["type"] = "vmess"
		out["uuid"] = p.UUID
		out["security"] = "auto"
	case "wireguard":
		return nil, errors.New("wireguard must be built as a sing-box 1.12 endpoint")
	case "socks":
		out["type"] = "socks"
		if p.Username != "" {
			out["username"] = p.Username
			out["password"] = p.Password
		}
		return out, nil
	case "http":
		out["type"] = "http"
		if p.Username != "" {
			out["username"] = p.Username
			out["password"] = p.Password
		}
	default:
		return nil, fmt.Errorf("unsupported protocol for sing-box: %s", p.Protocol)
	}

	if p.Security == "tls" || p.Security == "reality" || p.Protocol == "hysteria2" || p.Protocol == "tuic" {
		tlsObj := map[string]any{"enabled": true}
		if p.SNI != "" {
			tlsObj["server_name"] = p.SNI
		}
		if p.Insecure {
			tlsObj["insecure"] = true
		}
		if p.ALPN != "" {
			alpn := []string{}
			for _, a := range strings.Split(p.ALPN, ",") {
				a = strings.TrimSpace(a)
				if a != "" {
					alpn = append(alpn, a)
				}
			}
			if len(alpn) > 0 {
				tlsObj["alpn"] = alpn
			}
		}
		fp := strings.TrimSpace(p.FP)
		if fp == "" && p.Security == "reality" {
			fp = "chrome"
		}
		if fp != "" {
			tlsObj["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
		}
		if p.Security == "reality" {
			tlsObj["reality"] = map[string]any{
				"enabled":    true,
				"public_key": p.PBK,
				"short_id":   p.SID,
			}
		}
		out["tls"] = tlsObj
	}

	switch strings.ToLower(strings.TrimSpace(p.Transport)) {
	case "ws":
		t := map[string]any{"type": "ws"}
		wsPath := p.Path
		if idx := strings.IndexByte(wsPath, '?'); idx >= 0 {
			qStr := wsPath[idx+1:]
			if qv, err := url.ParseQuery(qStr); err == nil {
				if edStr := qv.Get("ed"); edStr != "" {
					if ed, err := strconv.Atoi(edStr); err == nil && ed > 0 {
						t["max_early_data"] = ed
						t["early_data_header_name"] = "Sec-WebSocket-Protocol"
						qv.Del("ed")
						restQ := qv.Encode()
						if restQ != "" {
							wsPath = wsPath[:idx] + "?" + restQ
						} else {
							wsPath = wsPath[:idx]
						}
					}
				}
			}
		}
		if wsPath != "" {
			t["path"] = wsPath
		}
		if p.HostHeader != "" {
			t["headers"] = map[string]any{"Host": p.HostHeader}
		}
		out["transport"] = t
	case "grpc":
		t := map[string]any{"type": "grpc"}
		if p.Path != "" {
			t["service_name"] = p.Path
		}
		out["transport"] = t
	case "httpupgrade":
		t := map[string]any{"type": "httpupgrade"}
		if p.Path != "" {
			t["path"] = p.Path
		}
		if p.HostHeader != "" {
			t["host"] = p.HostHeader
		}
		out["transport"] = t
	case "http", "h2":
		t := map[string]any{"type": "http"}
		if p.Path != "" {
			t["path"] = p.Path
		}
		if p.HostHeader != "" {
			t["host"] = []string{p.HostHeader}
		}
		out["transport"] = t
	case "xhttp", "splithttp":
		return nil, errors.New("transport xhttp/splithttp is not supported by sing-box 1.12; use tcp, ws, grpc, or httpupgrade")
	}
	return out, nil
}

func buildSingBoxConfig(profiles []VPNProfile, rp RouteProfile, st VPNClientSettings, ad VPNAdFilter, clients []ClientRoute, rulesDir, listenIP string) ([]byte, error) {
	if len(profiles) == 0 {
		return nil, errors.New("no VPN profiles selected")
	}
	if rulesDir == "" {
		rulesDir = vpnRulesDefaultDir
	}

	endpoints := []map[string]any{}
	outbounds := []map[string]any{}
	if len(profiles) == 1 {
		if profiles[0].Protocol == "wireguard" {
			ep, err := buildWireGuardEndpoint("proxy", profiles[0])
			if err != nil {
				return nil, err
			}
			endpoints = append(endpoints, ep)
		} else {
			po, err := buildSingleOutbound("proxy", profiles[0])
			if err != nil {
				return nil, err
			}
			outbounds = append(outbounds, po)
		}
	} else {
		tags := make([]string, 0, len(profiles))
		for i, p := range profiles {
			tag := fmt.Sprintf("node-%d", i)
			if p.Protocol == "wireguard" {
				ep, err := buildWireGuardEndpoint(tag, p)
				if err != nil {
					continue
				}
				endpoints = append(endpoints, ep)
				tags = append(tags, tag)
				continue
			}
			po, err := buildSingleOutbound(tag, p)
			if err != nil {
				continue
			}
			outbounds = append(outbounds, po)
			tags = append(tags, tag)
		}
		if len(tags) == 0 {
			return nil, errors.New("no valid VPN profiles for failover group")
		}
		outbounds = append(outbounds, map[string]any{
			"type":      "urltest",
			"tag":       "proxy",
			"outbounds": tags,
			"url":       "https://www.gstatic.com/generate_204",
			"interval":  "5m",
			"tolerance": 50,
		})
	}
	outbounds = append(outbounds, map[string]any{"type": "direct", "tag": "direct"})

	// Resolve direct/remote DNS IPv4 addresses (plain IPv4 required for sing-box 1.12+)
	directDNSIP := "77.88.8.8"
	remoteDNSIP := "1.1.1.1"
	var dnsCandidates []string
	for _, d := range strings.Split(st.DNSServers, ",") {
		d = strings.TrimSpace(d)
		if isValidIPv4(d) {
			dnsCandidates = append(dnsCandidates, d)
		}
	}
	if wanDNS := readWanDHCPDNS(); wanDNS != "" {
		directDNSIP = wanDNS
	} else if len(dnsCandidates) > 0 {
		directDNSIP = dnsCandidates[0]
	}
	if len(dnsCandidates) > 0 {
		remoteDNSIP = dnsCandidates[0]
	}

	// Collect available local .srs rule-sets (only include files that exist on disk!)
	ruleSetAdded := map[string]bool{}
	ruleSets := []map[string]any{}
	addRuleSet := func(tag string) bool {
		if ruleSetAdded[tag] {
			return true
		}
		p, ok := localRuleSetExists(rulesDir, tag)
		if !ok {
			return false
		}
		ruleSetAdded[tag] = true
		ruleSets = append(ruleSets, map[string]any{
			"tag":    tag,
			"type":   "local",
			"format": "binary",
			"path":   p,
		})
		return true
	}

	// Ad-filter tags available locally
	adRuleTags := []string{}
	allowList := normalizeDomainList(ad.CustomAllow)
	blockList := normalizeDomainList(ad.CustomBlock)
	if ad.Enabled {
		for _, cat := range ad.Categories {
			if !validAdFilterCategories[cat] {
				continue
			}
			tag := "adblock-" + cat
			if addRuleSet(tag) {
				adRuleTags = append(adRuleTags, tag)
			}
		}
	}

	// Geo preset tags available locally
	geoPresetSet := map[string]bool{}
	for _, gp := range rp.GeoPresets {
		geoPresetSet[gp] = true
	}
	hasRuSite := geoPresetSet["ru_direct"] && addRuleSet("geosite-category-ru")
	hasRuIP := geoPresetSet["ru_direct"] && addRuleSet("geoip-ru")
	proxyGeoTags := []string{}
	for _, kv := range [][2]string{
		{"youtube_proxy", "geosite-youtube"},
		{"discord_proxy", "geosite-discord"},
		{"instagram_proxy", "geosite-instagram"},
		{"openai_proxy", "geosite-openai"},
	} {
		if geoPresetSet[kv[0]] && addRuleSet(kv[1]) {
			proxyGeoTags = append(proxyGeoTags, kv[1])
		}
	}

	// Build sing-box 1.12 DNS rules (no legacy "address" key!)
	dnsRules := []map[string]any{}
	if len(allowList) > 0 {
		dnsRules = append(dnsRules, map[string]any{
			"domain_suffix": allowList,
			"server":        "dns-remote",
		})
	}
	if ad.Enabled {
		if len(adRuleTags) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"rule_set": adRuleTags,
				"action":   "reject",
			})
		}
		adSuffixes := append([]string{}, coreAdBlockSuffixes...)
		adSuffixes = append(adSuffixes, blockList...)
		if len(adSuffixes) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"domain_suffix": normalizeDomainList(adSuffixes),
				"action":        "reject",
			})
		}
	}
	directDomains, directSuffixes, _, _, _ := splitRuleEntries(rp.Direct)
	localSuffixes := append([]string{"local", "lan"}, directSuffixes...)
	dnsRules = append(dnsRules, map[string]any{
		"domain_suffix": normalizeDomainList(localSuffixes),
		"server":        "dns-direct",
	})
	if len(directDomains) > 0 {
		dnsRules = append(dnsRules, map[string]any{
			"domain": directDomains,
			"server": "dns-direct",
		})
	}
	if hasRuSite {
		dnsRules = append(dnsRules, map[string]any{
			"rule_set": []string{"geosite-category-ru"},
			"server":   "dns-direct",
		})
	}

	socksPort := st.SocksPort
	if socksPort <= 0 {
		socksPort = 10808
	}
	httpPort := st.HTTPPort
	if httpPort <= 0 {
		httpPort = 10809
	}
	bindIP := strings.TrimSpace(listenIP)
	if !isValidIPv4(bindIP) {
		bindIP = "127.0.0.1"
	}
	inbounds := []map[string]any{
		{
			"type":        "socks",
			"tag":         "socks-in",
			"listen":      bindIP,
			"listen_port": socksPort,
		},
		{
			"type":        "http",
			"tag":         "http-in",
			"listen":      bindIP,
			"listen_port": httpPort,
		},
	}

	// Exclude RFC1918, loopback, link-local, and multicast.
	// Do NOT add VPN server CDN IPs (e.g., Cloudflare anycast) here; auto_detect_interface prevents loops.
	if st.RouteLAN {
		stack := st.TUNStack
		if stack != "gvisor" && stack != "system" && stack != "mixed" {
			stack = "gvisor"
		}
		mtu := st.TUNMTU
		if mtu < 1200 || mtu > 9000 {
			mtu = 1400
		}
		excl := []string{
			"127.0.0.0/8",
			"10.0.0.0/8",
			"172.16.0.0/12",
			"192.168.0.0/16",
			"169.254.0.0/16",
			"224.0.0.0/4",
		}
		inbounds = append(inbounds, map[string]any{
			"type":                  "tun",
			"tag":                   "tun-in",
			"interface_name":        "tun0",
			"address":               []string{"172.19.0.1/30"},
			"mtu":                   mtu,
			"auto_route":            true,
			"strict_route":          st.TUNStrictRoute,
			"stack":                 stack,
			"route_exclude_address": excl,
		})
	}

	// Build sing-box 1.12 route rules (action: sniff / hijack-dns / route / reject)
	rules := []map[string]any{
		{"action": "sniff"},
	}
	if st.DNSHijack {
		rules = append(rules, map[string]any{"protocol": "dns", "action": "hijack-dns"})
	}
	if st.PrivateOutbound != "off" {
		rules = append(rules, map[string]any{
			"ip_is_private": true,
			"action":        "route",
			"outbound":      "direct",
		})
	}

	// Ad-filter allowlist before reject rules (respect route profile final outbound)
	if len(allowList) > 0 && rp.Final != "direct" && rp.Final != "block" {
		rules = append(rules, map[string]any{
			"domain_suffix": allowList,
			"action":        "route",
			"outbound":      "proxy",
		})
	}
	if ad.Enabled {
		if len(adRuleTags) > 0 {
			rules = append(rules, map[string]any{
				"rule_set": adRuleTags,
				"action":   "reject",
			})
		}
		adSuffixes := append([]string{}, coreAdBlockSuffixes...)
		adSuffixes = append(adSuffixes, blockList...)
		if len(adSuffixes) > 0 {
			rules = append(rules, map[string]any{
				"domain_suffix": normalizeDomainList(adSuffixes),
				"action":        "reject",
			})
		}
	}

	// Per-device LAN split tunneling (source_ip_cidr)
	for _, cr := range clients {
		ip := strings.TrimSpace(cr.IP)
		if !isValidIPv4(ip) {
			continue
		}
		switch cr.Action {
		case "block":
			rules = append(rules, map[string]any{
				"source_ip_cidr": []string{ip + "/32"},
				"action":         "reject",
			})
		case "direct":
			rules = append(rules, map[string]any{
				"source_ip_cidr": []string{ip + "/32"},
				"action":         "route",
				"outbound":       "direct",
			})
		case "proxy":
			rules = append(rules, map[string]any{
				"source_ip_cidr": []string{ip + "/32"},
				"action":         "route",
				"outbound":       "proxy",
			})
		}
	}

	// GeoSite/GeoIP quick presets
	if hasRuSite || hasRuIP {
		r := map[string]any{"action": "route", "outbound": "direct"}
		tags := []string{}
		if hasRuSite {
			tags = append(tags, "geosite-category-ru")
		}
		if hasRuIP {
			tags = append(tags, "geoip-ru")
		}
		r["rule_set"] = tags
		rules = append(rules, r)
	}
	if len(proxyGeoTags) > 0 {
		rules = append(rules, map[string]any{
			"rule_set": proxyGeoTags,
			"action":   "route",
			"outbound": "proxy",
		})
	}

	// Profile lists: Block -> Direct -> Proxy -> Advanced
	rules = append(rules, makeListRouteRule("block", rp.Block)...)
	rules = append(rules, makeListRouteRule("direct", rp.Direct)...)
	rules = append(rules, makeListRouteRule("proxy", rp.Proxy)...)
	for _, adv := range rp.Advanced {
		if len(adv) == 0 {
			continue
		}
		ruleCopy := map[string]any{}
		for k, v := range adv {
			if k == "name" {
				continue
			}
			ruleCopy[k] = v
		}
		if outVal, ok := ruleCopy["outbound"].(string); ok && outVal == "block" {
			delete(ruleCopy, "outbound")
			ruleCopy["action"] = "reject"
		} else if _, hasAct := ruleCopy["action"]; !hasAct {
			ruleCopy["action"] = "route"
		}
		rules = append(rules, ruleCopy)
	}

	finalOut := rp.Final
	if finalOut != "direct" && finalOut != "block" {
		finalOut = "proxy"
	}
	routeFinal := finalOut
	if finalOut == "block" {
		rules = append(rules, map[string]any{"action": "reject"})
		routeFinal = "direct"
	}

	dnsStrategy := st.DomainStrategy
	switch dnsStrategy {
	case "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only":
	default:
		dnsStrategy = "prefer_ipv4"
	}

	autoDetectIface := st.AutoDetectIface
	if st.RouteLAN {
		// Mandatory when TUN auto_route is enabled to prevent routing loops/freezes
		autoDetectIface = true
	}
	routeObj := map[string]any{
		"auto_detect_interface":   autoDetectIface,
		"default_domain_resolver": "dns-direct",
		"rules":                   rules,
		"final":                   routeFinal,
	}
	if len(ruleSets) > 0 {
		routeObj["rule_set"] = ruleSets
	}

	cfg := map[string]any{
		"log": map[string]any{"level": "info", "timestamp": true},
		"dns": map[string]any{
			"servers": []map[string]any{
				{
					"tag":         "dns-direct",
					"type":        "udp",
					"server":      directDNSIP,
					"server_port": 53,
				},
				{
					"tag":         "dns-remote",
					"type":        "tcp",
					"server":      remoteDNSIP,
					"server_port": 53,
					"detour":      "proxy",
				},
			},
			"rules":             dnsRules,
			"final":             "dns-remote",
			"strategy":          dnsStrategy,
			"independent_cache": true,
		},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route":     routeObj,
	}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}
	return json.MarshalIndent(cfg, "", "  ")
}

func activeRouteProfile(st VPNClientStore) RouteProfile {
	if len(st.RouteProfiles) == 0 {
		return defaultVPNClientStore().RouteProfiles[0]
	}
	for _, r := range st.RouteProfiles {
		if r.ID == st.ActiveRouteID {
			return r
		}
	}
	return st.RouteProfiles[0]
}

func writeSingBoxConfigAtomic(cfgBytes []byte) error {
	if err := os.MkdirAll("/etc/sing-box", 0700); err != nil {
		return err
	}
	tmpSB, err := os.CreateTemp("/etc/sing-box", "config-*.tmp")
	if err != nil {
		return err
	}
	tmpSBPath := tmpSB.Name()
	if _, err := tmpSB.Write(append(cfgBytes, '\n')); err != nil {
		_ = tmpSB.Close()
		_ = os.Remove(tmpSBPath)
		return err
	}
	_ = tmpSB.Chmod(0600)
	_ = tmpSB.Sync()
	if err := tmpSB.Close(); err != nil {
		_ = os.Remove(tmpSBPath)
		return err
	}
	if err := os.Rename(tmpSBPath, "/etc/sing-box/config.json"); err != nil {
		_ = os.Remove(tmpSBPath)
		return err
	}
	return nil
}

func resolveActiveProfiles(st VPNClientStore) []VPNProfile {
	var targets []VPNProfile
	if st.ActiveMode == "failover" {
		idSet := map[string]bool{}
		for _, id := range st.ActiveFailoverIDs {
			idSet[id] = true
		}
		if st.ActiveSubID != "" {
			for _, sub := range st.Subscriptions {
				if sub.ID == st.ActiveSubID {
					if len(idSet) > 0 {
						for _, n := range sub.Nodes {
							if idSet[n.ID] {
								targets = append(targets, n)
							}
						}
					}
					if len(targets) == 0 {
						targets = append(targets, sub.Nodes...)
					}
					break
				}
			}
		} else {
			if len(idSet) > 0 {
				for _, p := range st.ManualProfiles {
					if idSet[p.ID] {
						targets = append(targets, p)
					}
				}
			}
			if len(targets) == 0 {
				targets = append(targets, st.ManualProfiles...)
			}
		}
		if len(targets) > 12 {
			sort.SliceStable(targets, func(i, j int) bool {
				pi, pj := 99999, 99999
				if targets[i].PingOK {
					pi = targets[i].PingMS
				}
				if targets[j].PingOK {
					pj = targets[j].PingMS
				}
				return pi < pj
			})
			targets = targets[:12]
		}
		return targets
	}
	if st.ActiveProfileID != "" {
		for _, p := range st.ManualProfiles {
			if p.ID == st.ActiveProfileID {
				return []VPNProfile{p}
			}
		}
		for _, sub := range st.Subscriptions {
			for _, n := range sub.Nodes {
				if n.ID == st.ActiveProfileID {
					return []VPNProfile{n}
				}
			}
		}
	}
	return nil
}

func rebuildSingBoxConfigFromDisk(cfgPath string) error {
	storePath := filepath.Join(filepath.Dir(cfgPath), "vpn-client.json")
	rawStore, err := os.ReadFile(storePath)
	if err != nil {
		return err
	}
	st := defaultVPNClientStore()
	if err := json.Unmarshal(rawStore, &st); err != nil {
		return err
	}
	lanIP := "192.168.10.1"
	if rawCfg, err := os.ReadFile(cfgPath); err == nil {
		var cm map[string]any
		if json.Unmarshal(rawCfg, &cm) == nil {
			if v, ok := cm["lan_ip"].(string); ok && isValidIPv4(v) {
				lanIP = strings.TrimSpace(v)
			}
		}
	}
	targets := resolveActiveProfiles(st)
	if len(targets) == 0 {
		for _, p := range st.ManualProfiles {
			if p.AutoStart {
				targets = []VPNProfile{p}
				break
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	cfgBytes, err := buildSingBoxConfig(targets, activeRouteProfile(st), st.Settings, st.AdFilter, st.ClientRoutes, vpnRulesDefaultDir, lanIP)
	if err != nil {
		return err
	}
	return writeSingBoxConfigAtomic(cfgBytes)
}

func (s *Server) getLANListenIP() string {
	cm := s.readConfigMap()
	if v, ok := cm["lan_ip"].(string); ok && isValidIPv4(v) {
		return strings.TrimSpace(v)
	}
	return "192.168.10.1"
}

// connectVPNProfiles generates sing-box config, writes it, and runs r28s-vpnctl WITHOUT holding s.mu!
func (s *Server) connectVPNProfiles(st VPNClientStore, profiles []VPNProfile, activeID, activeMode, activeSubID string, failoverIDs []string) error {
	s.vpnOpMu.Lock()
	defer s.vpnOpMu.Unlock()
	rp := activeRouteProfile(st)
	cfgBytes, err := buildSingBoxConfig(profiles, rp, st.Settings, st.AdFilter, st.ClientRoutes, vpnRulesDefaultDir, s.getLANListenIP())
	if err != nil {
		return err
	}
	if err := writeSingBoxConfigAtomic(cfgBytes); err != nil {
		return err
	}
	if out, err := runCmd(30*time.Second, "/usr/local/sbin/r28s-vpnctl", "singbox-start"); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	s.mu.Lock()
	cur := s.loadVPNStoreLocked()
	cur.ActiveProfileID = activeID
	cur.ActiveMode = activeMode
	cur.ActiveSubID = activeSubID
	if len(failoverIDs) > 0 {
		cur.ActiveFailoverIDs = append([]string{}, failoverIDs...)
	} else {
		cur.ActiveFailoverIDs = nil
	}
	err = s.saveVPNStoreLocked(cur)
	s.mu.Unlock()
	return err
}

func (s *Server) hotReloadSingBoxIfRunning() {
	if _, err := runCmd(2*time.Second, "pgrep", "-x", "sing-box"); err != nil {
		return
	}
	s.mu.Lock()
	st := s.loadVPNStoreLocked()
	s.mu.Unlock()
	if st.ActiveProfileID == "" {
		return
	}
	targets := resolveActiveProfiles(st)
	if len(targets) > 0 {
		var fIDs []string
		if st.ActiveMode == "failover" {
			fIDs = make([]string, 0, len(targets))
			for _, t := range targets {
				fIDs = append(fIDs, t.ID)
			}
		}
		_ = s.connectVPNProfiles(st, targets, st.ActiveProfileID, st.ActiveMode, st.ActiveSubID, fIDs)
	}
}

func detectCmdVersion(bin string, args ...string) (bool, string) {
	path, err := exec.LookPath(bin)
	if err != nil || path == "" {
		return false, ""
	}
	out, err := runCmd(4*time.Second, bin, args...)
	if err != nil && len(out) == 0 {
		return true, "installed"
	}
	first := strings.TrimSpace(strings.Split(string(bytes.TrimSpace(out)), "\n")[0])
	if len(first) > 64 {
		first = first[:64]
	}
	return true, first
}

func (s *Server) handleVPNClientState(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	st := s.loadVPNStoreLocked()
	s.mu.Unlock()

	_, sbErr := runCmd(2*time.Second, "pgrep", "-x", "sing-box")
	sbRunning := sbErr == nil
	_, wgErr := runCmd(2*time.Second, "ip", "link", "show", "wg0")
	wgRunning := wgErr == nil
	_, awgErr := runCmd(2*time.Second, "ip", "link", "show", "awg0")
	awgRunning := awgErr == nil
	_, ovpnErr := runCmd(2*time.Second, "pgrep", "-x", "openvpn")
	ovpnRunning := ovpnErr == nil

	sbOK, sbVer := detectCmdVersion("sing-box", "version")
	wgOK, wgVer := detectCmdVersion("wg", "--version")
	awgGoOK, awgGoVer := detectCmdVersion("/usr/local/bin/amneziawg-go", "--version")
	awgToolOK, awgToolVer := detectCmdVersion("awg", "--version")
	awgOK := awgGoOK || awgToolOK
	awgVer := awgGoVer
	if awgVer == "" {
		awgVer = awgToolVer
	}
	ovpnOK, ovpnVer := detectCmdVersion("openvpn", "--version")

	zpStatus := map[string]any{"installed": false, "running": false, "nft_active": false}
	if out, err := runCmdStdout(5*time.Second, "/usr/local/sbin/r28s-zapretctl", "status"); err == nil {
		_ = json.Unmarshal(bytes.TrimSpace(out), &zpStatus)
	}
	rulesStatus := map[string]any{"rules": []any{}}
	if out, err := runCmdStdout(5*time.Second, "/usr/local/sbin/r28s-vpnctl", "rules-status"); err == nil {
		_ = json.Unmarshal(bytes.TrimSpace(out), &rulesStatus)
	}

	activeName := ""
	activeHost := ""
	if st.ActiveMode == "failover" && st.ActiveProfileID != "" {
		activeName = "Авто-выбор (Failover)"
		activeHost = "urltest"
	} else if st.ActiveProfileID != "" {
		for _, p := range st.ManualProfiles {
			if p.ID == st.ActiveProfileID {
				activeName = p.Name
				activeHost = fmt.Sprintf("%s:%d", p.Host, p.Port)
				break
			}
		}
		if activeName == "" {
			for _, sub := range st.Subscriptions {
				for _, n := range sub.Nodes {
					if n.ID == st.ActiveProfileID {
						activeName = n.Name
						activeHost = fmt.Sprintf("%s:%d", n.Host, n.Port)
						break
					}
				}
			}
		}
	}

	zpInstalled, _ := zpStatus["installed"].(bool)
	zpVersion, _ := zpStatus["version"].(string)
	zpRunning, _ := zpStatus["running"].(bool)

	writeJSON(w, http.StatusOK, map[string]any{
		"store":       st,
		"running":     sbRunning,
		"active_name": activeName,
		"active_host": activeHost,
		"active_mode": st.ActiveMode,
		"cores": []map[string]any{
			{"id": "sing-box", "name": "sing-box 1.12 (VLESS / Reality / Hysteria2 / TUIC / WG)", "installed": sbOK, "version": sbVer, "running": sbRunning},
			{"id": "wireguard", "name": "WireGuard (kernel)", "installed": wgOK, "version": wgVer, "running": wgRunning},
			{"id": "amneziawg", "name": "AmneziaWG (userspace amneziawg-go / kernel)", "installed": awgOK, "version": awgVer, "running": awgRunning},
			{"id": "openvpn", "name": "OpenVPN", "installed": ovpnOK, "version": ovpnVer, "running": ovpnRunning},
		},
		"zapret":           zpStatus,
		"zapret_installed": zpInstalled,
		"zapret_version":   zpVersion,
		"zapret_running":   zpRunning,
		"rules_status":     rulesStatus["rules"],
	})
}

func (s *Server) handleVPNClientLive(w http.ResponseWriter, r *http.Request) {
	liveOut, err := runCmdStdout(6*time.Second, "/usr/local/sbin/r28s-vpnctl", "live")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"interfaces": []any{}, "singbox_log": "", "openvpn_log": "", "zapret_log": ""})
		return
	}
	writeRawJSON(w, http.StatusOK, liveOut)
}

func (s *Server) handleVPNClientExtIP(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(12*time.Second, "/usr/local/sbin/r28s-vpnctl", "extip")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": strings.TrimSpace(string(out))})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleVPNClientManual(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		ID     string `json:"id"`
		Name   string `json:"name"`
		URI    string `json:"uri"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}

	switch req.Action {
	case "add":
		// Support single URI OR multiline batch import
		nodes := parseNodesFromText(req.URI)
		if len(nodes) == 0 {
			p, err := parseVPNURI(req.URI, req.Name)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			nodes = []VPNProfile{p}
		}
		if len(nodes) == 1 && strings.TrimSpace(req.Name) != "" {
			nodes[0].Name = strings.TrimSpace(req.Name)
		}
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		st.ManualProfiles = append(st.ManualProfiles, nodes...)
		err := s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "added": len(nodes), "profile": nodes[0]})
	case "edit":
		p, err := parseVPNURI(req.URI, req.Name)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		idx := -1
		for i := range st.ManualProfiles {
			if st.ManualProfiles[i].ID == req.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			s.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "profile not found"})
			return
		}
		p.ID = st.ManualProfiles[idx].ID
		p.AutoStart = st.ManualProfiles[idx].AutoStart
		if strings.TrimSpace(req.Name) != "" {
			p.Name = strings.TrimSpace(req.Name)
		}
		st.ManualProfiles[idx] = p
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": p})
	case "duplicate":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		for _, p := range st.ManualProfiles {
			if p.ID == req.ID {
				cp := p
				cp.ID = newProfileID()
				cp.Name = p.Name + " (copy)"
				cp.AutoStart = false
				st.ManualProfiles = append(st.ManualProfiles, cp)
				_ = s.saveVPNStoreLocked(st)
				s.mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": cp})
				return
			}
		}
		s.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "profile not found"})
	case "remove":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		out := make([]VPNProfile, 0, len(st.ManualProfiles))
		for _, p := range st.ManualProfiles {
			if p.ID != req.ID {
				out = append(out, p)
			}
		}
		st.ManualProfiles = out
		if st.ActiveProfileID == req.ID {
			st.ActiveProfileID = ""
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "autostart":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		for i := range st.ManualProfiles {
			if st.ManualProfiles[i].ID == req.ID {
				st.ManualProfiles[i].AutoStart = !st.ManualProfiles[i].AutoStart
			} else {
				st.ManualProfiles[i].AutoStart = false
			}
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "ping":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		var target *VPNProfile
		for i := range st.ManualProfiles {
			if st.ManualProfiles[i].ID == req.ID {
				cp := st.ManualProfiles[i]
				target = &cp
				break
			}
		}
		s.mu.Unlock()
		if target == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "profile not found"})
			return
		}
		ms, ok := tcpPingHost(target.Host, target.Port)
		s.mu.Lock()
		st = s.loadVPNStoreLocked()
		for i := range st.ManualProfiles {
			if st.ManualProfiles[i].ID == req.ID {
				st.ManualProfiles[i].PingMS = ms
				st.ManualProfiles[i].PingOK = ok
				break
			}
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ping_ms": ms, "ping_ok": ok})
	case "ping-all":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		snapshot := append([]VPNProfile{}, st.ManualProfiles...)
		s.mu.Unlock()
		results := pingProfilesParallel(snapshot)
		s.mu.Lock()
		st = s.loadVPNStoreLocked()
		okCnt := 0
		for i := range st.ManualProfiles {
			if r, ok := results[st.ManualProfiles[i].ID]; ok {
				st.ManualProfiles[i].PingMS = r.ms
				st.ManualProfiles[i].PingOK = r.ok
				if r.ok {
					okCnt++
				}
			}
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "total": len(snapshot), "online": okCnt})
	case "connect":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		var chosen *VPNProfile
		for _, p := range st.ManualProfiles {
			if p.ID == req.ID {
				cp := p
				chosen = &cp
				break
			}
		}
		s.mu.Unlock()
		if chosen == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "profile not found"})
			return
		}
		if err := s.connectVPNProfiles(st, []VPNProfile{*chosen}, chosen.ID, "single", "", nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "connect-auto":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		cands := append([]VPNProfile{}, st.ManualProfiles...)
		s.mu.Unlock()
		if len(cands) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no manual profiles"})
			return
		}
		sort.SliceStable(cands, func(i, j int) bool {
			pi := 99999
			if cands[i].PingOK {
				pi = cands[i].PingMS
			}
			pj := 99999
			if cands[j].PingOK {
				pj = cands[j].PingMS
			}
			return pi < pj
		})
		if len(cands) > 12 {
			cands = cands[:12]
		}
		fIDs := make([]string, 0, len(cands))
		for _, c := range cands {
			fIDs = append(fIDs, c.ID)
		}
		if err := s.connectVPNProfiles(st, cands, "failover", "failover", "", fIDs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nodes": len(cands)})
	case "disconnect":
		s.vpnOpMu.Lock()
		_, _ = runCmd(15*time.Second, "/usr/local/sbin/r28s-vpnctl", "singbox-stop")
		s.vpnOpMu.Unlock()
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		st.ActiveProfileID = ""
		st.ActiveSubID = ""
		st.ActiveFailoverIDs = nil
		st.ActiveMode = "single"
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
	}
}

func (s *Server) handleVPNClientSub(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		SubID  string `json:"sub_id"`
		NodeID string `json:"node_id"`
		Name   string `json:"name"`
		URL    string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}

	switch req.Action {
	case "add":
		nodes, err := fetchSubscriptionNodes(req.URL)
		status := "active"
		if err != nil {
			status = "error: " + err.Error()
			nodes = []VPNProfile{}
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			if u, e := url.Parse(req.URL); e == nil && u.Hostname() != "" {
				name = u.Hostname()
			} else {
				name = "Subscription"
			}
		}
		sub := VPNSubscription{
			ID:       newProfileID(),
			Name:     name,
			URL:      strings.TrimSpace(req.URL),
			SyncedAt: time.Now().UTC().Format("2006-01-02 15:04 UTC"),
			Status:   status,
			Nodes:    nodes,
		}
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		st.Subscriptions = append(st.Subscriptions, sub)
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		errStr := ""
		if err != nil {
			errStr = err.Error()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": err == nil, "subscription": sub, "error": errStr})
	case "sync":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		subURL := ""
		for _, sub := range st.Subscriptions {
			if sub.ID == req.SubID {
				subURL = sub.URL
				break
			}
		}
		s.mu.Unlock()
		if subURL == "" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "subscription not found"})
			return
		}
		nodes, err := fetchSubscriptionNodes(subURL)
		s.mu.Lock()
		st = s.loadVPNStoreLocked()
		for i := range st.Subscriptions {
			if st.Subscriptions[i].ID == req.SubID {
				st.Subscriptions[i].SyncedAt = time.Now().UTC().Format("2006-01-02 15:04 UTC")
				if err != nil {
					st.Subscriptions[i].Status = "error: " + err.Error()
				} else {
					st.Subscriptions[i].Status = "active"
					oldByURI := map[string]VPNProfile{}
					oldByKey := map[string]VPNProfile{}
					for _, old := range st.Subscriptions[i].Nodes {
						if old.URI != "" {
							oldByURI[old.URI] = old
						}
						key := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s", old.Protocol, old.Host, old.Port, old.UUID, old.Password, old.SNI, old.Path)
						oldByKey[key] = old
					}
					for j := range nodes {
						prev, ok := oldByURI[nodes[j].URI]
						if !ok {
							key := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s", nodes[j].Protocol, nodes[j].Host, nodes[j].Port, nodes[j].UUID, nodes[j].Password, nodes[j].SNI, nodes[j].Path)
							prev, ok = oldByKey[key]
						}
						if ok {
							nodes[j].ID = prev.ID
							nodes[j].PingMS = prev.PingMS
							nodes[j].PingOK = prev.PingOK
							nodes[j].AutoStart = prev.AutoStart
						}
					}
					st.Subscriptions[i].Nodes = nodes
				}
				break
			}
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nodes": len(nodes)})
	case "remove":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		out := make([]VPNSubscription, 0, len(st.Subscriptions))
		for _, sub := range st.Subscriptions {
			if sub.ID != req.SubID {
				out = append(out, sub)
			}
		}
		st.Subscriptions = out
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "ping-node":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		var target *VPNProfile
		for _, sub := range st.Subscriptions {
			if sub.ID == req.SubID {
				for _, n := range sub.Nodes {
					if n.ID == req.NodeID {
						cp := n
						target = &cp
						break
					}
				}
			}
		}
		s.mu.Unlock()
		if target == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "node not found"})
			return
		}
		ms, ok := tcpPingHost(target.Host, target.Port)
		s.mu.Lock()
		st = s.loadVPNStoreLocked()
		for i := range st.Subscriptions {
			if st.Subscriptions[i].ID == req.SubID {
				for j := range st.Subscriptions[i].Nodes {
					if st.Subscriptions[i].Nodes[j].ID == req.NodeID {
						st.Subscriptions[i].Nodes[j].PingMS = ms
						st.Subscriptions[i].Nodes[j].PingOK = ok
						break
					}
				}
			}
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ping_ms": ms, "ping_ok": ok})
	case "ping-all":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		var snapshot []VPNProfile
		for _, sub := range st.Subscriptions {
			if sub.ID == req.SubID {
				snapshot = append([]VPNProfile{}, sub.Nodes...)
				break
			}
		}
		s.mu.Unlock()
		if len(snapshot) == 0 {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "subscription has no nodes"})
			return
		}
		results := pingProfilesParallel(snapshot)
		s.mu.Lock()
		st = s.loadVPNStoreLocked()
		okCnt := 0
		for i := range st.Subscriptions {
			if st.Subscriptions[i].ID == req.SubID {
				for j := range st.Subscriptions[i].Nodes {
					if r, ok := results[st.Subscriptions[i].Nodes[j].ID]; ok {
						st.Subscriptions[i].Nodes[j].PingMS = r.ms
						st.Subscriptions[i].Nodes[j].PingOK = r.ok
						if r.ok {
							okCnt++
						}
					}
				}
			}
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "total": len(snapshot), "online": okCnt})
	case "connect-node":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		var chosen *VPNProfile
		for _, sub := range st.Subscriptions {
			if sub.ID == req.SubID {
				for _, n := range sub.Nodes {
					if n.ID == req.NodeID {
						cp := n
						chosen = &cp
						break
					}
				}
			}
		}
		s.mu.Unlock()
		if chosen == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "node not found"})
			return
		}
		if err := s.connectVPNProfiles(st, []VPNProfile{*chosen}, chosen.ID, "single", req.SubID, nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "connect-auto":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		var cands []VPNProfile
		for _, sub := range st.Subscriptions {
			if sub.ID == req.SubID {
				cands = append([]VPNProfile{}, sub.Nodes...)
				break
			}
		}
		s.mu.Unlock()
		if len(cands) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no nodes in subscription"})
			return
		}
		sort.SliceStable(cands, func(i, j int) bool {
			pi := 99999
			if cands[i].PingOK {
				pi = cands[i].PingMS
			}
			pj := 99999
			if cands[j].PingOK {
				pj = cands[j].PingMS
			}
			return pi < pj
		})
		if len(cands) > 12 {
			cands = cands[:12]
		}
		fIDs := make([]string, 0, len(cands))
		for _, c := range cands {
			fIDs = append(fIDs, c.ID)
		}
		if err := s.connectVPNProfiles(st, cands, "failover", "failover", req.SubID, fIDs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nodes": len(cands)})
	case "disconnect":
		s.vpnOpMu.Lock()
		_, _ = runCmd(15*time.Second, "/usr/local/sbin/r28s-vpnctl", "singbox-stop")
		s.vpnOpMu.Unlock()
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		st.ActiveProfileID = ""
		st.ActiveSubID = ""
		st.ActiveFailoverIDs = nil
		st.ActiveMode = "single"
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
	}
}

func (s *Server) handleVPNClientSettings(w http.ResponseWriter, r *http.Request) {
	var settings VPNClientSettings
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&settings); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if settings.AWGEngine != "kernel" {
		settings.AWGEngine = "userspace"
	}
	if settings.TUNStack != "system" && settings.TUNStack != "gvisor" && settings.TUNStack != "mixed" {
		settings.TUNStack = "gvisor"
	}
	if settings.TUNMTU < 1200 || settings.TUNMTU > 9000 {
		settings.TUNMTU = 1400
	}
	s.mu.Lock()
	st := s.loadVPNStoreLocked()
	st.Settings = settings
	err := s.saveVPNStoreLocked(st)
	s.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_, _ = runCmd(15*time.Second, "/usr/local/sbin/r28s-fwapply")
	s.hotReloadSingBoxIfRunning()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleVPNClientRoutes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action  string       `json:"action"`
		ID      string       `json:"id"`
		Name    string       `json:"name"`
		Profile RouteProfile `json:"profile"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	s.mu.Lock()
	st := s.loadVPNStoreLocked()
	switch req.Action {
	case "create":
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = "Profile"
		}
		rp := RouteProfile{
			ID:         newProfileID(),
			Name:       name,
			Final:      "proxy",
			GeoPresets: []string{},
			Advanced:   []map[string]any{},
		}
		st.RouteProfiles = append(st.RouteProfiles, rp)
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": rp})
	case "save":
		found := false
		for i := range st.RouteProfiles {
			if st.RouteProfiles[i].ID == req.Profile.ID {
				if req.Profile.Advanced == nil {
					req.Profile.Advanced = []map[string]any{}
				}
				if req.Profile.GeoPresets == nil {
					req.Profile.GeoPresets = []string{}
				}
				st.RouteProfiles[i] = req.Profile
				_ = s.saveVPNStoreLocked(st)
				found = true
				break
			}
		}
		s.mu.Unlock()
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "route profile not found"})
			return
		}
		s.hotReloadSingBoxIfRunning()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "activate":
		found := false
		for _, rp := range st.RouteProfiles {
			if rp.ID == req.ID {
				st.ActiveRouteID = rp.ID
				_ = s.saveVPNStoreLocked(st)
				found = true
				break
			}
		}
		s.mu.Unlock()
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "route profile not found"})
			return
		}
		s.hotReloadSingBoxIfRunning()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "remove":
		if len(st.RouteProfiles) <= 1 {
			s.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot delete last profile"})
			return
		}
		out := make([]RouteProfile, 0, len(st.RouteProfiles))
		for _, rp := range st.RouteProfiles {
			if rp.ID != req.ID {
				out = append(out, rp)
			}
		}
		st.RouteProfiles = out
		if st.ActiveRouteID == req.ID {
			st.ActiveRouteID = out[0].ID
		}
		_ = s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
	}
}

func (s *Server) handleVPNClientDeviceRoutes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Routes []ClientRoute `json:"routes"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	clean := make([]ClientRoute, 0, len(req.Routes))
	for _, cr := range req.Routes {
		ip := strings.TrimSpace(cr.IP)
		if !isValidIPv4(ip) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid device IP: " + ip})
			return
		}
		switch cr.Action {
		case "proxy", "direct", "block":
		default:
			continue
		}
		clean = append(clean, ClientRoute{IP: ip, Name: strings.TrimSpace(cr.Name), Action: cr.Action})
	}
	s.mu.Lock()
	st := s.loadVPNStoreLocked()
	st.ClientRoutes = clean
	err := s.saveVPNStoreLocked(st)
	s.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.hotReloadSingBoxIfRunning()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "routes": clean})
}

func (s *Server) handleVPNClientAdFilter(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action   string      `json:"action"` // "save" | "sync" | "sync-geo"
		AdFilter VPNAdFilter `json:"ad_filter"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	switch req.Action {
	case "save", "":
		cats := make([]string, 0, len(req.AdFilter.Categories))
		for _, c := range req.AdFilter.Categories {
			if validAdFilterCategories[c] {
				cats = append(cats, c)
			}
		}
		af := VPNAdFilter{
			Enabled:      req.AdFilter.Enabled,
			ApplyDnsmasq: req.AdFilter.ApplyDnsmasq,
			Categories:   cats,
			CustomBlock:  normalizeDomainList(req.AdFilter.CustomBlock),
			CustomAllow:  normalizeDomainList(req.AdFilter.CustomAllow),
		}
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		st.AdFilter = af
		err := s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		_, _ = runCmd(25*time.Second, "/usr/local/sbin/r28s-vpnctl", "adfilter-apply")
		s.hotReloadSingBoxIfRunning()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ad_filter": af})
	case "sync", "sync-geo":
		args := []string{"rules-sync"}
		if req.Action == "sync-geo" {
			args = append(args, "geosite-category-ru", "geoip-ru", "geosite-youtube", "geosite-discord", "geosite-instagram", "geosite-openai")
		}
		out, err := runCmdStdout(180*time.Second, "/usr/local/sbin/r28s-vpnctl", args...)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		s.hotReloadSingBoxIfRunning()
		writeRawJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
	}
}

func normalizeZapretHost(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	if col := strings.IndexByte(s, ':'); col >= 0 {
		s = s[:col]
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.Trim(s, ".")
	if !reZapretDomain.MatchString(s) {
		return "", errors.New("некорректный домен: " + raw)
	}
	return s, nil
}

func validateZapretArgs(args string) error {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return errors.New("аргументы стратегии пусты")
	}
	expanded := strings.ReplaceAll(trimmed, "${FAKE_DIR}", "/usr/local/share/zapret/fake")
	expanded = strings.ReplaceAll(expanded, "${SEQOVL_SZ}", "517")
	if strings.ContainsAny(expanded, ";|&$`><(){}\r\n") {
		return errors.New("аргументы стратегии содержат недопустимые символы оболочки")
	}
	bannedFlags := map[string]bool{
		"--hostlist":          true,
		"--hostlist-exclude":  true,
		"--hostlist-auto":     true,
		"--ipset":             true,
		"--ipset-exclude":     true,
		"--user":              true,
		"--uid":               true,
		"--daemon":            true,
		"--pidfile":           true,
		"--qnum":              true,
		"--debug":             true,
		"--dpi-desync-fwmark": true,
		"--lua-init":          true,
		"--blob":              true,
		"--writeable":         true,
		"--comment":           true,
	}
	for _, tok := range strings.Fields(expanded) {
		flagName := strings.SplitN(tok, "=", 2)[0]
		if bannedFlags[flagName] {
			return errors.New("флаг " + flagName + " управляется системой и запрещён в пользовательской стратегии")
		}
		if eq := strings.IndexByte(tok, '='); eq >= 0 {
			val := strings.TrimPrefix(tok[eq+1:], "@")
			if strings.HasPrefix(val, "/") || strings.HasPrefix(val, ".") || strings.Contains(val, "/") {
				if !strings.HasPrefix(val, "/usr/local/share/zapret/fake/") || strings.Contains(val, "..") {
					return errors.New("путь в аргументах стратегии должен находиться внутри /usr/local/share/zapret/fake/: " + tok)
				}
			}
		}
	}
	return nil
}

func (s *Server) handleVPNClientZapret(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action   string         `json:"action"`
		Config   ZapretConfig   `json:"config"`
		Entry    string         `json:"entry"`
		List     string         `json:"list"`
		Strategy ZapretStrategy `json:"strategy"`
		ID       string         `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}

	if req.Action == "start" || req.Action == "stop" || req.Action == "restart" {
		out, err := runCmdStdout(30*time.Second, "/usr/local/sbin/r28s-zapretctl", req.Action)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		writeRawJSON(w, http.StatusOK, out)
		return
	}

	s.mu.Lock()
	st := s.loadVPNStoreLocked()

	removeStr := func(arr []string, target string) []string {
		out := make([]string, 0, len(arr))
		for _, v := range arr {
			if v != target {
				out = append(out, v)
			}
		}
		return out
	}

	switch req.Action {
	case "save-main":
		st.Zapret.AutoStart = req.Config.AutoStart
		st.Zapret.ApplyFW = req.Config.ApplyFW
		st.Zapret.DisableIPv6 = req.Config.DisableIPv6
		st.Zapret.FilterICMP = req.Config.FilterICMP
		st.Zapret.FlowOffload = req.Config.FlowOffload
		st.Zapret.TCPPorts = req.Config.TCPPorts
		st.Zapret.UDPPorts = req.Config.UDPPorts
	case "save-settings":
		st.Zapret.ModeFilter = req.Config.ModeFilter
	case "add-host":
		e, herr := normalizeZapretHost(req.Entry)
		if herr != nil {
			s.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": herr.Error()})
			return
		}
		if req.List == "exclude" {
			st.Zapret.HostsExclude = append(removeStr(st.Zapret.HostsExclude, e), e)
		} else {
			st.Zapret.HostsUser = append(removeStr(st.Zapret.HostsUser, e), e)
		}
	case "del-host":
		if req.List == "exclude" {
			st.Zapret.HostsExclude = removeStr(st.Zapret.HostsExclude, req.Entry)
		} else {
			st.Zapret.HostsUser = removeStr(st.Zapret.HostsUser, req.Entry)
		}
	case "add-ip":
		e := strings.TrimSpace(req.Entry)
		if e != "" {
			st.Zapret.IpsetUser = append(removeStr(st.Zapret.IpsetUser, e), e)
		}
	case "del-ip":
		st.Zapret.IpsetUser = removeStr(st.Zapret.IpsetUser, req.Entry)
	case "strat-select":
		st.Zapret.ActiveStrategy = req.ID
	case "strat-fav":
		found := false
		for _, f := range st.Zapret.Favorites {
			if f == req.ID {
				found = true
				break
			}
		}
		if found {
			st.Zapret.Favorites = removeStr(st.Zapret.Favorites, req.ID)
		} else {
			st.Zapret.Favorites = append(st.Zapret.Favorites, req.ID)
		}
	case "strat-create":
		cs := req.Strategy
		if strings.TrimSpace(cs.Name) == "" {
			s.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "strategy name required"})
			return
		}
		if err := validateZapretArgs(cs.Args); err != nil {
			s.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cs.ID = "custom-" + newProfileID()
		st.Zapret.CustomStrategies = append(st.Zapret.CustomStrategies, cs)
	case "strat-delete":
		out := make([]ZapretStrategy, 0, len(st.Zapret.CustomStrategies))
		for _, cs := range st.Zapret.CustomStrategies {
			if cs.ID != req.ID {
				out = append(out, cs)
			}
		}
		st.Zapret.CustomStrategies = out
	default:
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
		return
	}
	err := s.saveVPNStoreLocked(st)
	zCopy := st.Zapret
	s.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// Reload running nfqws if active
	_, _ = runCmd(25*time.Second, "/usr/local/sbin/r28s-zapretctl", "apply")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "zapret": zCopy})
}

func (s *Server) readConfigMap() map[string]any {
	b, err := os.ReadFile(s.cfgPath)
	if err != nil {
		b, _ = os.ReadFile("/etc/r28s/config.default.json")
	}
	m := map[string]any{}
	if len(b) > 0 {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (s *Server) handleLanguageGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	m := s.readConfigMap()
	s.mu.Unlock()
	lang := "ru"
	if v, ok := m["language"].(string); ok && supportedLanguages[v] {
		lang = v
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"language":  lang,
		"supported": []string{"ru", "en", "zh", "es", "de", "fr", "pt", "it", "tr", "ja"},
	})
}

func (s *Server) handleLanguagePost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Language string `json:"language"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !supportedLanguages[req.Language] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported language"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.readConfigMap()
	m["language"] = req.Language
	if err := s.writeConfigMap(m); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "language": req.Language})
}
