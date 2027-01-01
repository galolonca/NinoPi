package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const securityLogPath = "/var/log/r28s/security.log"

var (
	reSecCounter = regexp.MustCompile(`packets\s+(\d+).*?comment\s+"(sec_[a-z_]+)"`)
	reAutobanSet = regexp.MustCompile(`set\s+autoban_v4\s*\{[^{}]*?elements\s*=\s*\{([^}]*)\}`)
	reIPv4Token  = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	reCountryCC  = regexp.MustCompile(`^[A-Z]{2}$`)
	reSubCode    = regexp.MustCompile(`^[A-Za-z0-9._-]{0,128}$`)
	reCustomBLID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,48}$`)

	validIPFireProviders = map[string]bool{
		"emerging":                 true,
		"emerging_pro":             true,
		"community":                true,
		"registered":               true,
		"subscripted":              true,
		"etnetera_aggressive":      true,
		"oisf_trafficid":           true,
		"threatfox":                true,
		"tgreen":                   true,
		"julioliraup_antiphishing": true,
		"ipfire_dbl":               true,
	}

	validIDSZones = map[string]bool{
		"wan": true,
		"lan": true,
		"vpn": true,
	}

	validIPFireBlocklists = map[string]bool{
		"EMERGING_FWRULE":      true,
		"EMERGING_COMPROMISED": true,
		"SPAMHAUS_DROP":        true,
		"DSHIELD":              true,
		"FEODO_RECOMMENDED":    true,
		"CIARMY":               true,
		"TOR_ALL":              true,
		"TOR_EXIT":             true,
		"BOGON":                true,
		"BOGON_FULL":           true,
		"SHODAN":               true,
		"BLOCKLIST_DE":         true,
		"THREATVIEW_IO_IP":     true,
	}

	validDNSBLCategories = map[string]bool{
		"malware":  true,
		"phishing": true,
		"ads":      true,
		"doh":      true,
		"gambling": true,
		"porn":     true,
		"social":   true,
		"smart_tv": true,
	}
)

type IDSProvider struct {
	ID               string `json:"id"`
	Enabled          bool   `json:"enabled"`
	MonitorOnly      bool   `json:"monitor_only"`
	AutoUpdate       bool   `json:"autoupdate"`
	SubscriptionCode string `json:"subscription_code"`
}

type CustomIPBlocklist struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

type SecurityConfig struct {
	IDSEnabled         bool                `json:"ids_enabled"`
	IDSMode            string              `json:"ids_mode"`
	IDSUpdateInterval  string              `json:"ids_update_interval"`
	IDSMonitoredZones  []string            `json:"ids_monitored_zones"`
	IDSProviders       []IDSProvider       `json:"ids_providers"`
	FWInputAction      string              `json:"fw_input_action"`
	FWForwardAction    string              `json:"fw_forward_action"`
	FWOutgoingMode     string              `json:"fw_outgoing_mode"`
	SynFloodProtect    bool                `json:"syn_flood_protect"`
	SynRateLimit       int                 `json:"syn_rate_limit"`
	PortscanProtect    bool                `json:"portscan_protect"`
	InvalidDrop        bool                `json:"invalid_drop"`
	DropNewNotSyn      bool                `json:"drop_new_not_syn"`
	DropSambaWAN       bool                `json:"drop_samba_wan"`
	ICMPStealthWAN     bool                `json:"icmp_stealth_wan"`
	ICMPRateLimit      int                 `json:"icmp_rate_limit"`
	BruteforceProtect  bool                `json:"bruteforce_protect"`
	SSHRateLimit       int                 `json:"ssh_rate_limit"`
	WebUIMaxAttempts   int                 `json:"webui_max_attempts"`
	BanDurationMin     int                 `json:"ban_duration_min"`
	WANSSHAllow        bool                `json:"wan_ssh_allow"`
	WANWebUIRFC1918    bool                `json:"wan_webui_rfc1918"`
	LogBlocked         bool                `json:"log_blocked"`
	LogDropInput       bool                `json:"log_drop_input"`
	LogDropHostile     bool                `json:"log_drop_hostile"`
	StrictRPFilter     bool                `json:"strict_rp_filter"`
	IPBlocklistEnabled bool                `json:"ipblocklist_enabled"`
	IPBlocklists       []string            `json:"ipblocklists"`
	CustomIPBlocklists []CustomIPBlocklist `json:"custom_ipblocklists"`
	GeoblockEnabled    bool     `json:"geoblock_enabled"`
	GeoblockMode       string   `json:"geoblock_mode"`
	GeoblockOutbound   bool     `json:"geoblock_outbound"`
	GeoblockCountries  []string `json:"geoblock_countries"`
	DNSBLEnabled       bool     `json:"dnsbl_enabled"`
	DNSBLCategories    []string `json:"dnsbl_categories"`
	DNSRebindProtect   bool     `json:"dns_rebind_protect"`
	DNSForceLAN        bool     `json:"dns_force_lan"`
	Blacklist          []string `json:"blacklist"`
	Whitelist          []string `json:"whitelist"`
}

func defaultSecurityConfig() SecurityConfig {
	return SecurityConfig{
		IDSEnabled:        true,
		IDSMode:           "ips",
		IDSUpdateInterval: "daily",
		IDSMonitoredZones: []string{"wan"},
		IDSProviders: []IDSProvider{
			{ID: "emerging", Enabled: true, MonitorOnly: false, AutoUpdate: true, SubscriptionCode: ""},
		},
		FWInputAction:     "drop",
		FWForwardAction:    "drop",
		FWOutgoingMode:     "allowed",
		SynFloodProtect:    true,
		SynRateLimit:       40,
		PortscanProtect:    true,
		InvalidDrop:        true,
		DropNewNotSyn:      true,
		DropSambaWAN:       true,
		ICMPStealthWAN:     false,
		ICMPRateLimit:      10,
		BruteforceProtect:  true,
		SSHRateLimit:       5,
		WebUIMaxAttempts:   5,
		BanDurationMin:     30,
		WANSSHAllow:        false,
		WANWebUIRFC1918:    true,
		LogBlocked:         true,
		LogDropInput:       false,
		LogDropHostile:     true,
		StrictRPFilter:     true,
		IPBlocklistEnabled: false,
		IPBlocklists:       []string{"SPAMHAUS_DROP", "FEODO_RECOMMENDED", "DSHIELD"},
		CustomIPBlocklists: []CustomIPBlocklist{},
		GeoblockEnabled:    false,
		GeoblockMode:       "block",
		GeoblockOutbound:   false,
		GeoblockCountries:  []string{},
		DNSBLEnabled:       false,
		DNSBLCategories:    []string{"malware", "phishing"},
		DNSRebindProtect:   true,
		DNSForceLAN:        false,
		Blacklist:          []string{},
		Whitelist:          []string{"192.168.10.0/24", "127.0.0.1"},
	}
}

type failEntry struct {
	Count       int
	LockedUntil time.Time
	LastFail    time.Time
}

type loginGuard struct {
	mu      sync.Mutex
	entries map[string]*failEntry
}

func newLoginGuard() *loginGuard {
	return &loginGuard{entries: make(map[string]*failEntry)}
}

func clientIPFromReq(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

func ipInList(ipStr string, list []string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	for _, raw := range list {
		e := strings.TrimSpace(raw)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			if _, cidr, err := net.ParseCIDR(e); err == nil && cidr.Contains(ip) {
				return true
			}
		} else if parsed := net.ParseIP(e); parsed != nil && parsed.Equal(ip) {
			return true
		}
	}
	return false
}

func appendSecurityLog(tag, msg string) {
	if err := os.MkdirAll(filepath.Dir(securityLogPath), 0700); err != nil {
		return
	}
	f, err := os.OpenFile(securityLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	line := fmt.Sprintf("[%s] [%s] %s\n", time.Now().UTC().Format(time.RFC3339), tag, msg)
	_, _ = f.WriteString(line)
}

func (s *Server) writeConfigMap(cfg map[string]any) error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return withFileLock("/run/r28s-cfg.lock", func() error {
		if err := os.MkdirAll(filepath.Dir(s.cfgPath), 0700); err != nil {
			return err
		}
		pretty, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(s.cfgPath), "config-*.tmp")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(append(pretty, '\n')); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		_ = tmp.Chmod(0600)
		_ = tmp.Sync()
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		if err := os.Rename(tmpName, s.cfgPath); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		return nil
	})
}

func (s *Server) getSecurityConfig() SecurityConfig {
	sc := defaultSecurityConfig()
	cfg := s.readConfigMap()
	raw, ok := cfg["security"]
	if !ok {
		return sc
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return sc
	}
	_ = json.Unmarshal(b, &sc)
	if sc.SynRateLimit <= 0 {
		sc.SynRateLimit = 40
	}
	if sc.ICMPRateLimit <= 0 {
		sc.ICMPRateLimit = 10
	}
	if sc.SSHRateLimit <= 0 {
		sc.SSHRateLimit = 5
	}
	if sc.WebUIMaxAttempts <= 0 {
		sc.WebUIMaxAttempts = 5
	}
	if sc.BanDurationMin <= 0 {
		sc.BanDurationMin = 30
	}
	if sc.IDSMode != "ips" && sc.IDSMode != "ids" {
		sc.IDSMode = "ips"
	}
	if sc.IDSUpdateInterval != "daily" && sc.IDSUpdateInterval != "weekly" && sc.IDSUpdateInterval != "manual" {
		sc.IDSUpdateInterval = "daily"
	}
	if len(sc.IDSMonitoredZones) == 0 {
		sc.IDSMonitoredZones = []string{"wan"}
	}
	if sc.IDSProviders == nil {
		sc.IDSProviders = []IDSProvider{}
	}
	if sc.FWInputAction != "drop" && sc.FWInputAction != "reject" {
		sc.FWInputAction = "drop"
	}
	if sc.FWForwardAction != "drop" && sc.FWForwardAction != "reject" {
		sc.FWForwardAction = "drop"
	}
	if sc.FWOutgoingMode != "allowed" && sc.FWOutgoingMode != "blocked" {
		sc.FWOutgoingMode = "allowed"
	}
	if sc.GeoblockMode != "block" && sc.GeoblockMode != "allow" {
		sc.GeoblockMode = "block"
	}
	if sc.IPBlocklists == nil {
		sc.IPBlocklists = []string{}
	}
	if sc.CustomIPBlocklists == nil {
		sc.CustomIPBlocklists = []CustomIPBlocklist{}
	}
	if sc.GeoblockCountries == nil {
		sc.GeoblockCountries = []string{}
	}
	if sc.DNSBLCategories == nil {
		sc.DNSBLCategories = []string{}
	}
	if sc.Blacklist == nil {
		sc.Blacklist = []string{}
	}
	if sc.Whitelist == nil {
		sc.Whitelist = []string{}
	}
	return sc
}

func (s *Server) checkLoginLocked(ip string) (bool, int) {
	if ip == "127.0.0.1" || ip == "::1" || ip == "" {
		return false, 0
	}
	sc := s.getSecurityConfig()
	if !sc.BruteforceProtect || ipInList(ip, sc.Whitelist) {
		return false, 0
	}
	s.lg.mu.Lock()
	defer s.lg.mu.Unlock()
	ent, ok := s.lg.entries[ip]
	if !ok || ent.LockedUntil.IsZero() {
		return false, 0
	}
	rem := time.Until(ent.LockedUntil)
	if rem <= 0 {
		ent.LockedUntil = time.Time{}
		ent.Count = 0
		return false, 0
	}
	mins := int(rem.Minutes()) + 1
	return true, mins
}

func (s *Server) recordLoginFailure(ip string) {
	if ip == "127.0.0.1" || ip == "::1" || ip == "" {
		return
	}
	sc := s.getSecurityConfig()
	appendSecurityLog("LOGIN_FAIL", "Failed WebUI login from "+ip)
	if !sc.BruteforceProtect || ipInList(ip, sc.Whitelist) {
		return
	}
	s.lg.mu.Lock()
	now := time.Now()
	if len(s.lg.entries) > 256 {
		for k, v := range s.lg.entries {
			if (v.LockedUntil.IsZero() || now.After(v.LockedUntil)) && now.Sub(v.LastFail) > time.Duration(sc.BanDurationMin)*time.Minute {
				delete(s.lg.entries, k)
			}
		}
	}
	ent, ok := s.lg.entries[ip]
	if !ok && len(s.lg.entries) < 4096 {
		ent = &failEntry{}
		s.lg.entries[ip] = ent
	}
	if ent == nil {
		s.lg.mu.Unlock()
		return
	}
	if !ent.LastFail.IsZero() && now.Sub(ent.LastFail) > time.Duration(sc.BanDurationMin)*time.Minute {
		ent.Count = 0
	}
	ent.Count++
	ent.LastFail = now
	locked := false
	if ent.Count >= sc.WebUIMaxAttempts {
		ent.LockedUntil = now.Add(time.Duration(sc.BanDurationMin) * time.Minute)
		locked = true
	}
	s.lg.mu.Unlock()
	if locked {
		appendSecurityLog("AUTOBAN", fmt.Sprintf("WebUI brute-force ban for %s (%dm)", ip, sc.BanDurationMin))
		if isValidIPv4(ip) {
			elem := fmt.Sprintf("{ %s timeout %dm }", ip, sc.BanDurationMin)
			_, _ = runCmd(5*time.Second, "nft", "add", "element", "inet", "r28s", "autoban_v4", elem)
		}
	}
}

func (s *Server) recordLoginSuccess(ip string) {
	s.lg.mu.Lock()
	delete(s.lg.entries, ip)
	s.lg.mu.Unlock()
	appendSecurityLog("LOGIN_OK", "WebUI login succeeded from "+ip)
}

func (s *Server) clearLoginLockout(ip string) {
	s.lg.mu.Lock()
	delete(s.lg.entries, ip)
	s.lg.mu.Unlock()
}

func (s *Server) clearAllLoginLockouts() {
	s.lg.mu.Lock()
	s.lg.entries = make(map[string]*failEntry)
	s.lg.mu.Unlock()
}

func (s *Server) listLoginLockouts() []string {
	s.lg.mu.Lock()
	defer s.lg.mu.Unlock()
	now := time.Now()
	out := []string{}
	for ip, ent := range s.lg.entries {
		if ent.LockedUntil.After(now) {
			out = append(out, ip)
		}
	}
	return out
}

func isRootPasswordEmpty() bool {
	b, err := os.ReadFile("/etc/shadow")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "root:") {
			parts := strings.Split(line, ":")
			return len(parts) >= 2 && parts[1] == ""
		}
	}
	return false
}

func sanitizeCIDRList(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool)
	for _, raw := range in {
		e := strings.TrimSpace(raw)
		if e == "" {
			continue
		}
		if !isValidCIDRorIPv4(e) {
			return nil, fmt.Errorf("некорректный IP/CIDR: %s", e)
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Server) buildSecurityStatus() map[string]any {
	sc := s.getSecurityConfig()
	cfg := s.readConfigMap()

	// Counters & autoban set from live nftables
	counters := map[string]int64{
		"sec_blacklist": 0,
		"sec_autoban":   0,
		"sec_invalid":   0,
		"sec_portscan":  0,
		"sec_synflood":  0,
		"sec_ssh_brute": 0,
		"sec_ipbl":      0,
		"sec_geoblock":  0,
		"sec_smb":          0,
		"sec_newnotsyn":    0,
		"sec_provider":     0,
		"sec_provider_mon": 0,
	}
	autobanSet := make(map[string]bool)
	for _, ip := range s.listLoginLockouts() {
		autobanSet[ip] = true
	}
	if nftOut, err := runCmdStdout(5*time.Second, "nft", "list", "table", "inet", "r28s"); err == nil {
		txt := string(nftOut)
		for _, m := range reSecCounter.FindAllStringSubmatch(txt, -1) {
			if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				counters[m[2]] += n
			}
		}
		if sm := reAutobanSet.FindStringSubmatch(txt); len(sm) >= 2 {
			for _, ip := range reIPv4Token.FindAllString(sm[1], -1) {
				autobanSet[ip] = true
			}
		}
	}
	autoban := make([]string, 0, len(autobanSet))
	for ip := range autobanSet {
		autoban = append(autoban, ip)
	}

	// Audit checks
	s.mu.Lock()
	defPass := subtle.ConstantTimeCompare([]byte(hashPassword(s.auth.SaltHex, defaultPass)), []byte(s.auth.HashHex)) == 1
	s.mu.Unlock()
	rootEmpty := isRootPasswordEmpty()

	wifiSec, _ := cfg["wifi_security"].(string)
	if wifiSec == "" {
		wifiSec = "wpa2"
	}
	wifiEn, _ := cfg["wifi_enabled"].(bool)
	adblockEn, _ := cfg["adblock_enabled"].(bool)

	provActive := false
	if sc.IDSEnabled {
		for _, p := range sc.IDSProviders {
			if p.Enabled {
				provActive = true
				break
			}
		}
	}

	hasCustomIPBL := false
	for _, cb := range sc.CustomIPBlocklists {
		if cb.Enabled {
			hasCustomIPBL = true
			break
		}
	}

	audit := map[string]bool{
		"default_webui_pass": defPass,
		"root_empty_pass":    rootEmpty,
		"wan_ssh_closed":     !sc.WANSSHAllow,
		"wan_webui_closed":   !sc.WANWebUIRFC1918,
		"ids_active":         sc.IDSEnabled && sc.SynFloodProtect && sc.PortscanProtect,
		"providers_active":   provActive,
		"bruteforce_active":  sc.BruteforceProtect,
		"wifi_strong_sec":    !wifiEn || (wifiSec != "open"),
		"adblock_active":     adblockEn,
		"ipbl_active":        sc.IPBlocklistEnabled && (len(sc.IPBlocklists) > 0 || hasCustomIPBL),
		"geoblock_active":    sc.GeoblockEnabled && len(sc.GeoblockCountries) > 0,
		"dnsbl_active":       sc.DNSBLEnabled && len(sc.DNSBLCategories) > 0,
		"dns_rebind_active":  sc.DNSRebindProtect,
	}

	score := 0
	if !defPass {
		score += 15
	}
	if !rootEmpty {
		score += 15
	}
	if audit["wan_ssh_closed"] {
		score += 10
	}
	if audit["wan_webui_closed"] {
		score += 5
	}
	if audit["ids_active"] {
		score += 15
	}
	if audit["bruteforce_active"] {
		score += 10
	}
	if audit["wifi_strong_sec"] {
		score += 5
	}
	if audit["adblock_active"] || audit["dnsbl_active"] {
		score += 10
	}
	if audit["ipbl_active"] {
		score += 10
	}
	if audit["geoblock_active"] {
		score += 5
	}
	if score > 100 {
		score = 100
	}

	feeds := map[string]any{
		"ipblocklist": map[string]any{"entries": 0, "updated": "", "counts": map[string]any{}},
		"geoblock":    map[string]any{"entries": 0, "updated": "", "counts": map[string]any{}},
		"dnsbl":       map[string]any{"domains": 0, "updated": "", "counts": map[string]any{}},
		"providers":   map[string]any{"rules": 0, "ips": 0, "domains": 0, "updated": "", "per_provider": map[string]any{}},
	}
	if fOut, err := runCmdStdout(5*time.Second, "/usr/local/sbin/r28s-secfeeds", "status"); err == nil {
		var parsed map[string]any
		if json.Unmarshal(fOut, &parsed) == nil && len(parsed) > 0 {
			feeds = parsed
		}
	}

	sshRunning := false
	if _, err := runCmd(4*time.Second, "rc-service", "sshd", "status"); err == nil {
		sshRunning = true
	}

	// Security events (security.log + kernel [R28S-SEC] lines)
	events := []string{}
	if b, err := os.ReadFile(securityLogPath); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 80 {
			lines = lines[len(lines)-80:]
		}
		for _, l := range lines {
			if strings.TrimSpace(l) != "" {
				events = append(events, l)
			}
		}
	}
	if dOut, err := runCmdStdout(4*time.Second, "dmesg"); err == nil {
		for _, l := range strings.Split(string(dOut), "\n") {
			if strings.Contains(l, "[R28S-SEC]") {
				events = append(events, strings.TrimSpace(l))
			}
		}
	}
	if len(events) > 100 {
		events = events[len(events)-100:]
	}

	return map[string]any{
		"config":         sc,
		"audit_score":    score,
		"audit":          audit,
		"autoban":        autoban,
		"blacklist":      sc.Blacklist,
		"counters":       counters,
		"feeds":          feeds,
		"ssh_running":    sshRunning,
		"ssh_empty_pass": rootEmpty,
		"events":         strings.Join(events, "\n"),
	}
}

func (s *Server) handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildSecurityStatus())
}

func (s *Server) handleSecurityConfig(w http.ResponseWriter, r *http.Request) {
	var sc SecurityConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&sc); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if sc.SynRateLimit < 5 || sc.SynRateLimit > 1000 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Лимит SYN должен быть 5–1000/сек"})
		return
	}
	if sc.ICMPRateLimit < 1 || sc.ICMPRateLimit > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Лимит ICMP должен быть 1–500/сек"})
		return
	}
	if sc.SSHRateLimit < 1 || sc.SSHRateLimit > 60 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Лимит SSH должен быть 1–60/мин"})
		return
	}
	if sc.WebUIMaxAttempts < 1 || sc.WebUIMaxAttempts > 50 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Максимум попыток входа: 1–50"})
		return
	}
	if sc.BanDurationMin < 1 || sc.BanDurationMin > 10080 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Длительность бана: 1–10080 мин"})
		return
	}
	if sc.IDSMode == "" {
		sc.IDSMode = "ips"
	}
	if sc.IDSMode != "ips" && sc.IDSMode != "ids" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный режим IPS/IDS"})
		return
	}
	if sc.IDSUpdateInterval == "" {
		sc.IDSUpdateInterval = "daily"
	}
	if sc.IDSUpdateInterval != "daily" && sc.IDSUpdateInterval != "weekly" && sc.IDSUpdateInterval != "manual" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный интервал обновления провайдеров IPS"})
		return
	}
	cleanZones := make([]string, 0, len(sc.IDSMonitoredZones))
	seenZones := map[string]bool{}
	for _, z := range sc.IDSMonitoredZones {
		zl := strings.ToLower(strings.TrimSpace(z))
		if zl == "" {
			continue
		}
		if !validIDSZones[zl] {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректная зона IPS: " + z})
			return
		}
		if !seenZones[zl] {
			seenZones[zl] = true
			cleanZones = append(cleanZones, zl)
		}
	}
	if len(cleanZones) == 0 {
		cleanZones = []string{"wan"}
	}
	sc.IDSMonitoredZones = cleanZones

	cleanProv := make([]IDSProvider, 0, len(sc.IDSProviders))
	seenProv := map[string]bool{}
	for _, p := range sc.IDSProviders {
		pid := strings.ToLower(strings.TrimSpace(p.ID))
		if !validIPFireProviders[pid] {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный провайдер IPS: " + p.ID})
			return
		}
		code := strings.TrimSpace(p.SubscriptionCode)
		if !reSubCode.MatchString(code) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный код подписки для провайдера: " + pid})
			return
		}
		if !seenProv[pid] {
			seenProv[pid] = true
			cleanProv = append(cleanProv, IDSProvider{
				ID:               pid,
				Enabled:          p.Enabled,
				MonitorOnly:      p.MonitorOnly,
				AutoUpdate:       p.AutoUpdate,
				SubscriptionCode: code,
			})
		}
	}
	sc.IDSProviders = cleanProv
	if sc.FWInputAction == "" {
		sc.FWInputAction = "drop"
	}
	if sc.FWInputAction != "drop" && sc.FWInputAction != "reject" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректная политика INPUT"})
		return
	}
	if sc.FWForwardAction == "" {
		sc.FWForwardAction = "drop"
	}
	if sc.FWForwardAction != "drop" && sc.FWForwardAction != "reject" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректная политика FORWARD"})
		return
	}
	if sc.FWOutgoingMode == "" {
		sc.FWOutgoingMode = "allowed"
	}
	if sc.FWOutgoingMode != "allowed" && sc.FWOutgoingMode != "blocked" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректная политика OUTGOING"})
		return
	}
	if sc.GeoblockMode == "" {
		sc.GeoblockMode = "block"
	}
	if sc.GeoblockMode != "block" && sc.GeoblockMode != "allow" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный режим геоблокировки"})
		return
	}

	cleanBL := make([]string, 0, len(sc.IPBlocklists))
	seenBL := map[string]bool{}
	for _, k := range sc.IPBlocklists {
		u := strings.ToUpper(strings.TrimSpace(k))
		if validIPFireBlocklists[u] && !seenBL[u] {
			seenBL[u] = true
			cleanBL = append(cleanBL, u)
		}
	}
	sc.IPBlocklists = cleanBL

	cleanCustomBL, err := sanitizeCustomIPBlocklists(sc.CustomIPBlocklists)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sc.CustomIPBlocklists = cleanCustomBL

	cleanCC := make([]string, 0, len(sc.GeoblockCountries))
	seenCC := map[string]bool{}
	for _, c := range sc.GeoblockCountries {
		u := strings.ToUpper(strings.TrimSpace(c))
		if u == "" {
			continue
		}
		if !reCountryCC.MatchString(u) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный код страны: " + c})
			return
		}
		if !seenCC[u] {
			seenCC[u] = true
			cleanCC = append(cleanCC, u)
		}
	}
	sc.GeoblockCountries = cleanCC

	cleanDNSBL := make([]string, 0, len(sc.DNSBLCategories))
	seenDNSBL := map[string]bool{}
	for _, c := range sc.DNSBLCategories {
		l := strings.ToLower(strings.TrimSpace(c))
		if validDNSBLCategories[l] && !seenDNSBL[l] {
			seenDNSBL[l] = true
			cleanDNSBL = append(cleanDNSBL, l)
		}
	}
	sc.DNSBLCategories = cleanDNSBL

	bl, err := sanitizeCIDRList(sc.Blacklist)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	wl, err := sanitizeCIDRList(sc.Whitelist)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sc.Blacklist = bl
	sc.Whitelist = wl

	prev := s.getSecurityConfig()
	cfg := s.readConfigMap()
	cfg["security"] = sc
	if err := s.writeConfigMap(cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out, err := runCmd(20*time.Second, "/usr/local/sbin/r28s-fwapply")
	if prev.DNSRebindProtect != sc.DNSRebindProtect {
		_, _ = runCmd(25*time.Second, "/usr/local/sbin/r28s-netapply")
	}
	appendSecurityLog("CONFIG", "Security policy updated and firewall reloaded")
	resp := s.buildSecurityStatus()
	if err != nil {
		resp["warning"] = strings.TrimSpace(string(out))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSecurityFeeds(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	switch req.Action {
	case "update-providers", "update-ipbl", "update-geo", "update-dnsbl", "update-all":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown feed action"})
		return
	}
	out, err := runCmd(120*time.Second, "/usr/local/sbin/r28s-secfeeds", req.Action)
	appendSecurityLog("FEEDS", fmt.Sprintf("Action %s executed (err=%v)", req.Action, err))
	resp := s.buildSecurityStatus()
	if err != nil {
		resp["warning"] = strings.TrimSpace(string(out))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSecurityBan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		IP     string `json:"ip"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	sc := s.getSecurityConfig()
	target := strings.TrimSpace(req.IP)

	switch req.Action {
	case "ban":
		if target == "" || !isValidCIDRorIPv4(target) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IP/CIDR"})
			return
		}
		if target == "127.0.0.1" || target == "127.0.0.1/32" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Нельзя заблокировать localhost"})
			return
		}
		sc.Blacklist, _ = sanitizeCIDRList(append(sc.Blacklist, target))
		cfg := s.readConfigMap()
		cfg["security"] = sc
		if err := s.writeConfigMap(cfg); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		_, _ = runCmd(5*time.Second, "nft", "add", "element", "inet", "r28s", "blacklist_v4", "{ "+target+" }")
		_, _ = runCmd(20*time.Second, "/usr/local/sbin/r28s-fwapply")
		appendSecurityLog("BAN", "Manually banned "+target)
	case "unban":
		if target == "" || !isValidCIDRorIPv4(target) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IP/CIDR"})
			return
		}
		nextBL := make([]string, 0, len(sc.Blacklist))
		for _, e := range sc.Blacklist {
			if e != target {
				nextBL = append(nextBL, e)
			}
		}
		sc.Blacklist = nextBL
		cfg := s.readConfigMap()
		cfg["security"] = sc
		_ = s.writeConfigMap(cfg)
		s.clearLoginLockout(target)
		_, _ = runCmd(5*time.Second, "nft", "delete", "element", "inet", "r28s", "autoban_v4", "{ "+target+" }")
		_, _ = runCmd(20*time.Second, "/usr/local/sbin/r28s-fwapply")
		appendSecurityLog("UNBAN", "Unbanned "+target)
	case "clear-autoban":
		s.clearAllLoginLockouts()
		_, _ = runCmd(5*time.Second, "nft", "flush", "set", "inet", "r28s", "autoban_v4")
		appendSecurityLog("CLEAR_AUTOBAN", "Cleared all dynamic autobans and WebUI lockouts")
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
		return
	}
	writeJSON(w, http.StatusOK, s.buildSecurityStatus())
}

func (s *Server) handleSecuritySSH(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action   string `json:"action"`
		Enable   bool   `json:"enable"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	switch req.Action {
	case "toggle":
		if req.Enable {
			_, _ = runCmd(15*time.Second, "rc-update", "add", "sshd", "default")
			if out, err := runCmd(15*time.Second, "rc-service", "sshd", "start"); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
				return
			}
			appendSecurityLog("SSH", "SSH service enabled")
		} else {
			_, _ = runCmd(15*time.Second, "rc-service", "sshd", "stop")
			_, _ = runCmd(15*time.Second, "rc-update", "del", "sshd", "default")
			appendSecurityLog("SSH", "SSH service disabled")
		}
	case "set-root-pass":
		if len(req.Password) < 6 || strings.ContainsAny(req.Password, "\r\n:") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Пароль root должен быть не короче 6 символов (без ':' и переносов)"})
			return
		}
		if out, err := runCmdStdin(10*time.Second, "root:"+req.Password+"\n", "chpasswd"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		if b, err := os.ReadFile("/etc/ssh/sshd_config"); err == nil {
			txt := regexp.MustCompile(`(?m)^#*PermitEmptyPasswords.*$`).ReplaceAllString(string(b), "PermitEmptyPasswords no")
			_ = os.WriteFile("/etc/ssh/sshd_config", []byte(txt), 0644)
		}
		if _, err := runCmd(3*time.Second, "pgrep", "-x", "sshd"); err == nil {
			_, _ = runCmd(15*time.Second, "rc-service", "sshd", "restart")
		}
		appendSecurityLog("SSH", "Root password set; PermitEmptyPasswords disabled")
	case "clear-root-pass":
		if out, err := runCmd(10*time.Second, "passwd", "-d", "root"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		if b, err := os.ReadFile("/etc/ssh/sshd_config"); err == nil {
			txt := regexp.MustCompile(`(?m)^#*PermitEmptyPasswords.*$`).ReplaceAllString(string(b), "PermitEmptyPasswords yes")
			_ = os.WriteFile("/etc/ssh/sshd_config", []byte(txt), 0644)
		}
		if _, err := runCmd(3*time.Second, "pgrep", "-x", "sshd"); err == nil {
			_, _ = runCmd(15*time.Second, "rc-service", "sshd", "restart")
		}
		appendSecurityLog("SSH", "Root password cleared; PermitEmptyPasswords enabled")
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
		return
	}
	writeJSON(w, http.StatusOK, s.buildSecurityStatus())
}

func (s *Server) handleWiFiStatus(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(12*time.Second, "/usr/local/sbin/r28s-wifictl", "status")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"interfaces":      []any{},
			"hostapd_running": false,
			"reg_country":     "",
			"clients":         []any{},
			"hostapd_log":     "",
		})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleWiFiScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Iface string `json:"iface"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	iface := strings.TrimSpace(req.Iface)
	if iface == "" {
		iface = "wlan0"
	}
	if !validateIfaceArg(iface) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный Wi-Fi интерфейс"})
		return
	}
	out, err := runCmdStdout(25*time.Second, "/usr/local/sbin/r28s-wifictl", "scan", iface)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"networks":        []any{},
			"recommended_24g": 6,
			"recommended_5g":  36,
			"warning":         strings.TrimSpace(string(out)),
		})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}
