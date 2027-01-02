package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidationHelpers(t *testing.T) {
	if !isValidPackage("com.google.android.gms") {
		t.Fatal("expected valid package")
	}
	for _, bad := range []string{"", "a", "../etc/passwd", "pkg;rm -rf /", "com.foo..bar"} {
		if isValidPackage(bad) {
			t.Fatalf("expected invalid package for %q", bad)
		}
	}
	if !isValidIPv4("192.168.10.1") || isValidIPv4("999.1.1.1") || isValidIPv4("1.2.3.4;id") {
		t.Fatal("isValidIPv4 check failed")
	}
	if !isValidCIDRorIPv4("10.0.0.2/24") || isValidCIDRorIPv4("") || isValidCIDRorIPv4("bad/99") || isValidCIDRorIPv4("2001:db8::/32") {
		t.Fatal("isValidCIDRorIPv4 check failed")
	}
	if !reHostname.MatchString("nanocore-router") || reHostname.MatchString("bad host;id") {
		t.Fatal("reHostname check failed")
	}
	if !reMAC.MatchString("AA:BB:CC:DD:EE:FF") || reMAC.MatchString("ZZ:BB:CC:DD:EE:FF") {
		t.Fatal("reMAC check failed")
	}
	for _, good := range []string{"redroid/redroid:11.0.0-latest", "redroid/redroid:12.0.0_64only-latest", "dockerhub.timeweb.cloud/redroid/redroid:11.0.0-latest"} {
		if !isValidImageName(good) {
			t.Fatalf("expected valid image name for %q", good)
		}
	}
	for _, bad := range []string{"", "-bad", "foo..bar", "img;id"} {
		if isValidImageName(bad) {
			t.Fatalf("expected invalid image name for %q", bad)
		}
	}
}

func TestVPNURIAndSingBoxBuilder(t *testing.T) {
	vlessURI := "vless://11111111-2222-3333-4444-555555555555@example.com:443?type=ws&security=reality&sni=example.org&pbk=PUBKEY&sid=abcd&fp=chrome&path=%2Fws#TestNode"
	p, err := parseVPNURI(vlessURI, "")
	if err != nil {
		t.Fatalf("parseVPNURI vless failed: %v", err)
	}
	if p.Protocol != "vless" || p.Host != "example.com" || p.Port != 443 || p.Security != "reality" || p.Name != "TestNode" {
		t.Fatalf("unexpected vless profile: %+v", p)
	}

	if _, err := parseVPNURI("trojan://secret@t.example.com:8443?sni=t.example.com#Tr", ""); err != nil {
		t.Fatalf("parseVPNURI trojan failed: %v", err)
	}
	if _, err := parseVPNURI("ss://YWVzLTI1Ni1nY206cGFzcw==@ss.example.com:8388#SS", ""); err != nil {
		t.Fatalf("parseVPNURI ss failed: %v", err)
	}
	if _, err := parseVPNURI("hy2://pw@h.example.com:443?sni=h.example.com#HY", ""); err != nil {
		t.Fatalf("parseVPNURI hy2 failed: %v", err)
	}
	if tp, err := parseVPNURI("tuic://11111111-2222-3333-4444-555555555555:pw@tu.example.com:443?sni=tu.example.com&alpn=h3&congestion_control=bbr#TUIC", ""); err != nil || tp.Protocol != "tuic" {
		t.Fatalf("parseVPNURI tuic failed: %+v %v", tp, err)
	}
	if wp, err := parseVPNURI("wireguard://PRIVKEY=@198.51.100.10:51820?publickey=PUBKEY&address=10.0.0.2/32&mtu=1380&reserved=1,2,3#WG", ""); err != nil || wp.Protocol != "wireguard" || len(wp.Reserved) != 3 {
		t.Fatalf("parseVPNURI wireguard failed: %+v %v", wp, err)
	}
	if sp, err := parseVPNURI("socks5://user:pass@198.51.100.20:1080#S5", ""); err != nil || sp.Protocol != "socks" || sp.Username != "user" {
		t.Fatalf("parseVPNURI socks5 failed: %+v %v", sp, err)
	}
	if _, err := parseVPNURI("ftp://bad.example.com:21", ""); err == nil {
		t.Fatal("expected invalid scheme error")
	}

	batch := parseNodesFromText("# comment\n" + vlessURI + "\ntrojan://secret@t.example.com:8443?sni=t.example.com#Tr\n")
	if len(batch) != 2 {
		t.Fatalf("expected 2 batch nodes, got %d", len(batch))
	}

	rulesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rulesDir, "adblock-ads_all.srs"), []byte("srs"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rulesDir, "geosite-category-ru.srs"), []byte("srs"), 0600); err != nil {
		t.Fatal(err)
	}

	st := defaultVPNClientStore()
	rp := RouteProfile{
		ID:         "default",
		Name:       "Default",
		Final:      "proxy",
		Direct:     "domain_suffix:.ru\nip:1.1.1.1",
		Proxy:      "domain:example.com",
		Block:      "domain_keyword:ads",
		GeoPresets: []string{"ru_direct", "youtube_proxy"},
	}
	ad := VPNAdFilter{
		Enabled:      true,
		ApplyDnsmasq: true,
		Categories:   []string{"ads_all", "adguard"}, // only ads_all exists on disk
		CustomBlock:  []string{"bad.ads.example"},
		CustomAllow:  []string{"ok.example"},
	}
	clients := []ClientRoute{{IP: "192.168.10.50", Name: "TV", Action: "direct"}}

	cfgBytes, err := buildSingBoxConfig([]VPNProfile{p}, rp, st.Settings, ad, clients, rulesDir, "192.168.10.1")
	if err != nil {
		t.Fatalf("buildSingBoxConfig failed: %v", err)
	}
	if !json.Valid(cfgBytes) {
		t.Fatalf("invalid sing-box json: %s", string(cfgBytes))
	}
	for _, want := range []string{
		`"type": "vless"`,
		`"type": "tcp"`,
		`"listen": "192.168.10.1"`,
		`"stack": "gvisor"`,
		`"packet_encoding": "xudp"`,
		`"default_domain_resolver": "dns-direct"`,
		`"route_exclude_address"`,
		`"192.168.0.0/16"`,
		`"action": "reject"`,
		`"adblock-ads_all"`,
		`"geosite-category-ru"`,
		`"source_ip_cidr"`,
		`"192.168.10.50/32"`,
	} {
		if !bytes.Contains(cfgBytes, []byte(want)) {
			t.Fatalf("missing expected sing-box 1.12 field %s in:\n%s", want, string(cfgBytes))
		}
	}
	for _, forbid := range []string{`"outbound": "block"`, `"type": "block"`, `"adblock-adguard"`, `"geosite-youtube"`, `"0.0.0.0"`} {
		if bytes.Contains(cfgBytes, []byte(forbid)) {
			t.Fatalf("unexpected legacy/missing rule_set field %s in:\n%s", forbid, string(cfgBytes))
		}
	}

	// Verify VLESS Reality default fingerprint, vision-udp443 normalization, WS ?ed=, and xhttp error
	vr, err := parseVPNURI("vless://11111111-2222-3333-4444-555555555555@198.51.100.1:443?type=ws&security=reality&sni=example.org&pbk=PUB&sid=ab&flow=xtls-rprx-vision-udp443&path=%2Fws%3Fed%3D2048#VR", "")
	if err != nil {
		t.Fatalf("parseVPNURI reality failed: %v", err)
	}
	vrBytes, err := buildSingBoxConfig([]VPNProfile{vr}, rp, st.Settings, ad, nil, rulesDir, "192.168.10.1")
	if err != nil {
		t.Fatalf("buildSingBoxConfig reality failed: %v", err)
	}
	if bytes.Contains(vrBytes, []byte(`"198.51.100.1/32"`)) {
		t.Fatalf("VPN server IP must not be added to route_exclude_address:\n%s", string(vrBytes))
	}
	for _, want := range []string{
		`"flow": "xtls-rprx-vision"`,
		`"fingerprint": "chrome"`,
		`"packet_encoding": "xudp"`,
		`"max_early_data": 2048`,
		`"early_data_header_name": "Sec-WebSocket-Protocol"`,
		`"path": "/ws"`,
	} {
		if !bytes.Contains(vrBytes, []byte(want)) {
			t.Fatalf("missing expected VLESS Reality/WS field %s in:\n%s", want, string(vrBytes))
		}
	}
	if _, err := buildSingleOutbound("x", VPNProfile{Protocol: "vless", Host: "198.51.100.1", Port: 443, UUID: "u", Transport: "xhttp"}); err == nil {
		t.Fatal("expected error for unsupported xhttp transport")
	}

	// Verify WireGuard uses sing-box 1.12 top-level "endpoints"
	wgProf, err := parseVPNURI("wireguard://PRIVKEY=@198.51.100.10:51820?publickey=PUBKEY&address=10.0.0.2/32&mtu=1380&reserved=1,2,3#WG", "")
	if err != nil {
		t.Fatalf("parseVPNURI wireguard failed: %v", err)
	}
	wgBytes, err := buildSingBoxConfig([]VPNProfile{wgProf}, rp, st.Settings, ad, nil, rulesDir, "192.168.10.1")
	if err != nil {
		t.Fatalf("buildSingBoxConfig wireguard failed: %v", err)
	}
	for _, want := range []string{`"endpoints"`, `"type": "wireguard"`, `"peers"`, `"allowed_ips"`, `"reserved"`} {
		if !bytes.Contains(wgBytes, []byte(want)) {
			t.Fatalf("missing expected WireGuard endpoint field %s in:\n%s", want, string(wgBytes))
		}
	}

	// Verify urltest failover group when multiple profiles passed
	foBytes, err := buildSingBoxConfig(batch, rp, st.Settings, ad, nil, rulesDir, "192.168.10.1")
	if err != nil {
		t.Fatalf("buildSingBoxConfig failover failed: %v", err)
	}
	if !bytes.Contains(foBytes, []byte(`"type": "urltest"`)) || !bytes.Contains(foBytes, []byte(`"node-0"`)) || !bytes.Contains(foBytes, []byte(`"node-1"`)) {
		t.Fatalf("expected urltest failover group, got:\n%s", string(foBytes))
	}
}

func TestAuthAndStaticUI(t *testing.T) {
	dir := t.TempDir()
	srv, err := newServer(filepath.Join(dir, "config.json"), filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatalf("newServer failed: %v", err)
	}

	// Unauthenticated /api/sysinfo must return 401
	req := httptest.NewRequest("GET", "/api/sysinfo", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Root HTML must be served
	req = httptest.NewRequest("GET", "/", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("NanoCore OS")) {
		t.Fatalf("expected embedded index.html, got code=%d len=%d", rec.Code, rec.Body.Len())
	}

	// Wrong login must fail
	badBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "wrong"})
	req = httptest.NewRequest("POST", "/api/login", bytes.NewReader(badBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %d", rec.Code)
	}

	// Valid default login must succeed and issue HttpOnly cookie
	okBody, _ := json.Marshal(map[string]string{"username": defaultUser, "password": defaultPass})
	req = httptest.NewRequest("POST", "/api/login", bytes.NewReader(okBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid login, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", cookies)
	}

	// /api/me with valid cookie must report authenticated
	req = httptest.NewRequest("GET", "/api/me", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"authenticated":true`)) {
		t.Fatalf("expected authenticated /api/me, got %d %s", rec.Code, rec.Body.String())
	}

	// Language GET (unauthenticated) & POST (authenticated)
	req = httptest.NewRequest("GET", "/api/language", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"language":"ru"`)) {
		t.Fatalf("expected default ru language, got %d %s", rec.Code, rec.Body.String())
	}
	langBad, _ := json.Marshal(map[string]string{"language": "xx"})
	req = httptest.NewRequest("POST", "/api/language", bytes.NewReader(langBad))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid language, got %d", rec.Code)
	}
	langOK, _ := json.Marshal(map[string]string{"language": "en"})
	req = httptest.NewRequest("POST", "/api/language", bytes.NewReader(langOK))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for en language, got %d", rec.Code)
	}

	// VPN Client manual add/state/remove round-trip
	addBody, _ := json.Marshal(map[string]string{
		"action": "add",
		"name":   "MyNode",
		"uri":    "vless://11111111-2222-3333-4444-555555555555@example.com:443?type=tcp&security=none#MyNode",
	})
	req = httptest.NewRequest("POST", "/api/vpnclient/manual", bytes.NewReader(addBody))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 adding manual profile, got %d %s", rec.Code, rec.Body.String())
	}
	var addResp struct {
		Profile VPNProfile `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &addResp)
	if addResp.Profile.ID == "" {
		t.Fatalf("expected profile id in response: %s", rec.Body.String())
	}

	req = httptest.NewRequest("GET", "/api/vpnclient/state", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("MyNode")) {
		t.Fatalf("expected MyNode in vpnclient state, got %d %s", rec.Code, rec.Body.String())
	}

	delBody, _ := json.Marshal(map[string]string{"action": "remove", "id": addResp.Profile.ID})
	req = httptest.NewRequest("POST", "/api/vpnclient/manual", bytes.NewReader(delBody))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 removing profile, got %d", rec.Code)
	}

	// Ad-filter & device routes API round-trips
	afBody, _ := json.Marshal(map[string]any{
		"action": "save",
		"ad_filter": map[string]any{
			"enabled":       true,
			"apply_dnsmasq": true,
			"categories":    []string{"ads_all", "telemetry", "bogus"},
			"custom_block":  []string{"tracker.test"},
			"custom_allow":  []string{"safe.test"},
		},
	})
	req = httptest.NewRequest("POST", "/api/vpnclient/adfilter", bytes.NewReader(afBody))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("ads_all")) || bytes.Contains(rec.Body.Bytes(), []byte("bogus")) {
		t.Fatalf("unexpected adfilter response: %d %s", rec.Code, rec.Body.String())
	}

	crBody, _ := json.Marshal(map[string]any{
		"routes": []map[string]string{
			{"ip": "192.168.10.25", "name": "PC", "action": "proxy"},
			{"ip": "192.168.10.30", "name": "TV", "action": "direct"},
		},
	})
	req = httptest.NewRequest("POST", "/api/vpnclient/clients", bytes.NewReader(crBody))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("192.168.10.25")) {
		t.Fatalf("unexpected client routes response: %d %s", rec.Code, rec.Body.String())
	}
	badCR, _ := json.Marshal(map[string]any{"routes": []map[string]string{{"ip": "999.1.1.1", "action": "proxy"}}})
	req = httptest.NewRequest("POST", "/api/vpnclient/clients", bytes.NewReader(badCR))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid client route ip, got %d", rec.Code)
	}

	// Diagnostics tools (USB + hardware read-only buttons) and invalid tool rejection
	for _, tool := range []string{"lsusb", "lsblk", "hw", "services", "netinfo", "nft", "sbcheck", "modules", "mem"} {
		diagBody, _ := json.Marshal(map[string]string{"tool": tool})
		req = httptest.NewRequest("POST", "/api/diag", bytes.NewReader(diagBody))
		req.AddCookie(cookies[0])
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"output"`)) {
			t.Fatalf("expected 200 with output for diag tool %s, got %d %s", tool, rec.Code, rec.Body.String())
		}
	}
	badDiag, _ := json.Marshal(map[string]string{"tool": "bogus"})
	req = httptest.NewRequest("POST", "/api/diag", bytes.NewReader(badDiag))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bogus diag tool, got %d", rec.Code)
	}
}

func TestSecurityBruteforceAndAPI(t *testing.T) {
	dir := t.TempDir()
	srv, err := newServer(filepath.Join(dir, "config.json"), filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatalf("newServer failed: %v", err)
	}

	// Authenticate from localhost (exempt from brute-force)
	okBody, _ := json.Marshal(map[string]string{"username": defaultUser, "password": defaultPass})
	req := httptest.NewRequest("POST", "/api/login", bytes.NewReader(okBody))
	req.RemoteAddr = "127.0.0.1:50000"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", rec.Code)
	}
	cookie := rec.Result().Cookies()[0]

	// Initial security status
	req = httptest.NewRequest("GET", "/api/security/status", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"audit_score"`)) {
		t.Fatalf("expected security status 200, got %d %s", rec.Code, rec.Body.String())
	}

	// Set IPFire-style security config with webui_max_attempts=3
	sc := defaultSecurityConfig()
	sc.WebUIMaxAttempts = 3
	sc.BanDurationMin = 15
	sc.IDSMode = "ids"
	sc.IDSUpdateInterval = "daily"
	sc.IDSMonitoredZones = []string{"wan", "vpn"}
	sc.IDSProviders = []IDSProvider{
		{ID: "emerging", Enabled: true, MonitorOnly: false, AutoUpdate: true, SubscriptionCode: ""},
		{ID: "ipfire_dbl", Enabled: true, MonitorOnly: true, AutoUpdate: false, SubscriptionCode: ""},
	}
	sc.FWOutgoingMode = "blocked"
	sc.IPBlocklists = []string{"SPAMHAUS_DROP", "FEODO_RECOMMENDED"}
	sc.GeoblockCountries = []string{"KP", "IR"}
	sc.DNSBLCategories = []string{"malware", "phishing", "doh"}
	sc.Whitelist = []string{"127.0.0.1"}
	scBody, _ := json.Marshal(sc)
	req = httptest.NewRequest("POST", "/api/security/config", bytes.NewReader(scBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving security config, got %d %s", rec.Code, rec.Body.String())
	}

	// Reject invalid ids_mode, invalid provider ID, invalid interval, invalid country code, unknown feed & docker action
	badProv := sc
	badProv.IDSProviders = []IDSProvider{{ID: "not_real", Enabled: true}}
	bpBody, _ := json.Marshal(badProv)
	req = httptest.NewRequest("POST", "/api/security/config", bytes.NewReader(bpBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid provider id, got %d", rec.Code)
	}
	badInt := sc
	badInt.IDSUpdateInterval = "hourly"
	biBody, _ := json.Marshal(badInt)
	req = httptest.NewRequest("POST", "/api/security/config", bytes.NewReader(biBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ids_update_interval, got %d", rec.Code)
	}
	badDocker, _ := json.Marshal(map[string]string{"action": "bogus"})
	req = httptest.NewRequest("POST", "/api/docker/action", bytes.NewReader(badDocker))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid docker action, got %d", rec.Code)
	}
	badMode := sc
	badMode.IDSMode = "bogus"
	bmBody, _ := json.Marshal(badMode)
	req = httptest.NewRequest("POST", "/api/security/config", bytes.NewReader(bmBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ids_mode, got %d", rec.Code)
	}
	badCC := sc
	badCC.GeoblockCountries = []string{"123"}
	bcBody, _ := json.Marshal(badCC)
	req = httptest.NewRequest("POST", "/api/security/config", bytes.NewReader(bcBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid geoblock country, got %d", rec.Code)
	}
	badFeed, _ := json.Marshal(map[string]string{"action": "bogus"})
	req = httptest.NewRequest("POST", "/api/security/feeds", bytes.NewReader(badFeed))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid feed action, got %d", rec.Code)
	}

	// Reject bad IP in ban API
	badBan, _ := json.Marshal(map[string]string{"action": "ban", "ip": "999.999.1.1"})
	req = httptest.NewRequest("POST", "/api/security/ban", bytes.NewReader(badBan))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad ban ip, got %d", rec.Code)
	}

	// Ban & unban valid IP
	goodBan, _ := json.Marshal(map[string]string{"action": "ban", "ip": "198.51.100.7"})
	req = httptest.NewRequest("POST", "/api/security/ban", bytes.NewReader(goodBan))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("198.51.100.7")) {
		t.Fatalf("expected 200 banning valid ip, got %d %s", rec.Code, rec.Body.String())
	}
	unbanBody, _ := json.Marshal(map[string]string{"action": "unban", "ip": "198.51.100.7"})
	req = httptest.NewRequest("POST", "/api/security/ban", bytes.NewReader(unbanBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 unbanning valid ip, got %d", rec.Code)
	}

	// Brute-force lockout from 203.0.113.9:12345 after 3 failed attempts
	badLogin, _ := json.Marshal(map[string]string{"username": defaultUser, "password": "wrong"})
	for i := 0; i < 3; i++ {
		req = httptest.NewRequest("POST", "/api/login", bytes.NewReader(badLogin))
		req.RemoteAddr = "203.0.113.9:12345"
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}
	// 4th attempt must be HTTP 429 even with valid password
	req = httptest.NewRequest("POST", "/api/login", bytes.NewReader(okBody))
	req.RemoteAddr = "203.0.113.9:12345"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after lockout, got %d %s", rec.Code, rec.Body.String())
	}

	// Unban restores login
	unbanAttacker, _ := json.Marshal(map[string]string{"action": "unban", "ip": "203.0.113.9"})
	req = httptest.NewRequest("POST", "/api/security/ban", bytes.NewReader(unbanAttacker))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 unbanning attacker, got %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/api/login", bytes.NewReader(okBody))
	req.RemoteAddr = "203.0.113.9:12345"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after unban, got %d", rec.Code)
	}
}

func TestWiFiConfigValidation(t *testing.T) {
	dir := t.TempDir()
	srv, err := newServer(filepath.Join(dir, "config.json"), filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatalf("newServer failed: %v", err)
	}
	okBody, _ := json.Marshal(map[string]string{"username": defaultUser, "password": defaultPass})
	req := httptest.NewRequest("POST", "/api/login", bytes.NewReader(okBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	cookie := rec.Result().Cookies()[0]

	badCases := []map[string]any{
		{"wifi_band": "6g"},
		{"wifi_security": "wep"},
		{"wifi_mac_list": []string{"NOT-A-MAC"}},
		{"wifi_enabled": true, "wifi_security": "wpa3", "wifi_pass": "short"},
	}
	for _, bc := range badCases {
		b, _ := json.Marshal(bc)
		req = httptest.NewRequest("POST", "/api/config", bytes.NewReader(b))
		req.AddCookie(cookie)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %v, got %d %s", bc, rec.Code, rec.Body.String())
		}
	}

	good := map[string]any{
		"hostname":      "r28s-router",
		"wifi_enabled":  true,
		"wifi_if":       "wlan0",
		"wifi_ssid":     "NanoPi-5G",
		"wifi_pass":     "StrongPass123",
		"wifi_band":     "5g",
		"wifi_standard": "ax",
		"wifi_channel":  36,
		"wifi_width":    80,
		"wifi_country":  "ru",
		"wifi_txpower":  20,
		"wifi_security": "wpa3",
		"wifi_pmf":      "required",
		"wifi_mac_mode": "allow",
		"wifi_mac_list": []string{"aa:bb:cc:dd:ee:ff"},
	}
	b, _ := json.Marshal(good)
	req = httptest.NewRequest("POST", "/api/config", bytes.NewReader(b))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid 5GHz WPA3 config, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestCmdErrMsg(t *testing.T) {
	if got := cmdErrMsg([]byte("  boom details  \n"), errors.New("exit status 1")); got != "boom details" {
		t.Fatalf("expected trimmed output, got %q", got)
	}
	if got := cmdErrMsg(nil, context.DeadlineExceeded); !strings.Contains(got, "timeout") {
		t.Fatalf("expected timeout message, got %q", got)
	}
	if got := cmdErrMsg([]byte("   "), errors.New("generic failure")); got != "generic failure" {
		t.Fatalf("expected generic error fallback, got %q", got)
	}

	t.Setenv("HOME", "")
	t.Setenv("PATH", "/bin:/usr/bin")
	env := childEnvWithHome()
	foundHome := false
	foundPath := false
	for _, kv := range env {
		if kv == "HOME=/root" {
			foundHome = true
		}
		if strings.HasPrefix(kv, "PATH=") && strings.Contains(kv, "/usr/local/sbin") {
			foundPath = true
		}
	}
	if !foundHome {
		t.Fatalf("expected HOME=/root in childEnvWithHome(), got %v", env)
	}
	if !foundPath {
		t.Fatalf("expected /usr/local/sbin in PATH from childEnvWithHome(), got %v", env)
	}
}

func TestAutobanRegexAndZapretArgsAndSubscriptions(t *testing.T) {
	nftSample := `
table inet r28s {
    set autoban_v4 {
        type ipv4_addr
        flags dynamic,timeout
        timeout 30m
    }
    set syn_meter {
        type ipv4_addr
        elements = { 198.51.100.77 timeout 10s }
    }
}`
	if reAutobanSet.MatchString(nftSample) {
		t.Fatalf("reAutobanSet must not cross into syn_meter")
	}

	if err := validateZapretArgs("--filter-tcp=443 --dpi-desync=multisplit --dpi-desync-fake-tls=/usr/local/share/zapret/fake/tls_clienthello_www_google_com.bin"); err != nil {
		t.Fatalf("expected safe zapret args, got %v", err)
	}
	if err := validateZapretArgs("--filter-tcp=443 --dpi-desync=multisplit --dpi-desync-fake-tls=${FAKE_DIR}/tls_clienthello_www_google_com.bin --dpi-desync-split-seqovl=${SEQOVL_SZ}"); err != nil {
		t.Fatalf("expected safe placeholder zapret args, got %v", err)
	}
	for _, bad := range []string{
		"--dpi-desync-fake-tls=/etc/r28s/auth.json",
		"--dpi-desync-split-seqovl-pattern=/etc/shadow",
		"--debug=@/tmp/pwn",
		"--qnum=1",
		"--uid=0",
		"--filter-tcp=443 $(id)",
		"--filter-tcp=443;id",
		"--hostlist=/tmp/evil.txt",
	} {
		if err := validateZapretArgs(bad); err == nil {
			t.Fatalf("expected zapret arg validation error for %q", bad)
		}
	}

	// Normalize Zapret hosts
	if got, err := normalizeZapretHost("https://YouTube.com/watch?v=1"); err != nil || got != "youtube.com" {
		t.Fatalf("normalizeZapretHost url failed: got=%q err=%v", got, err)
	}
	if got, err := normalizeZapretHost("*.discord.gg"); err != nil || got != "discord.gg" {
		t.Fatalf("normalizeZapretHost wildcard failed: got=%q err=%v", got, err)
	}
	if _, err := normalizeZapretHost("not a domain!!"); err == nil {
		t.Fatal("expected invalid zapret host error")
	}

	// Default Zapret hosts and safe IPv6/ICMP defaults
	defStore := defaultVPNClientStore()
	if defStore.Zapret.DisableIPv6 || defStore.Zapret.FilterICMP {
		t.Fatalf("expected DisableIPv6 and FilterICMP false by default, got %+v", defStore.Zapret)
	}
	hasYT := false
	for _, h := range defStore.Zapret.HostsUser {
		if h == "youtube.com" {
			hasYT = true
			break
		}
	}
	if !hasYT {
		t.Fatal("expected youtube.com in default Zapret HostsUser")
	}

	// Shadowsocks URI with trailing slash and plugin query param
	ssPlug, err := parseVPNURI("ss://YWVzLTI1Ni1nY206cGFzcw%3D%3D@ss.example.com:8388/?plugin=obfs-local%3Bobfs%3Dhttp#SSPlug", "")
	if err != nil {
		t.Fatalf("parseVPNURI ss plugin failed: %v", err)
	}
	if ssPlug.Plugin != "obfs-local" || ssPlug.PluginOpts != "obfs=http" || ssPlug.Host != "ss.example.com" || ssPlug.Port != 8388 {
		t.Fatalf("unexpected ss plugin profile: %+v", ssPlug)
	}

	// Failover profile isolation by ActiveSubID
	foStore := defaultVPNClientStore()
	foStore.ActiveMode = "failover"
	foStore.ActiveSubID = "sub-b"
	foStore.Subscriptions = []VPNSubscription{
		{ID: "sub-a", Nodes: []VPNProfile{{ID: "a1", Name: "A1"}}},
		{ID: "sub-b", Nodes: []VPNProfile{{ID: "b1", Name: "B1"}, {ID: "b2", Name: "B2"}}},
	}
	foStore.ActiveFailoverIDs = []string{"b2"}
	gotFO := resolveActiveProfiles(foStore)
	if len(gotFO) != 1 || gotFO[0].ID != "b2" {
		t.Fatalf("expected failover isolated to b2 in sub-b, got %+v", gotFO)
	}

	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("vless://11111111-2222-3333-4444-555555555555@example.com:443?type=tcp&security=tls#SubNode\n"))
	}))
	defer subSrv.Close()
	nodes, err := fetchSubscriptionNodes(subSrv.URL)
	if err == nil || len(nodes) > 0 {
		t.Fatalf("expected SSRF block on loopback subscription URL, got nodes=%+v err=%v", nodes, err)
	}

	d := normalizeDesktopMap(map[string]any{"custom_wallpaper": `") ; background: url("https://evil.example`})
	if d["custom_wallpaper"] != "" {
		t.Fatalf("expected unsafe custom_wallpaper stripped, got %q", d["custom_wallpaper"])
	}
	dOK := normalizeDesktopMap(map[string]any{"custom_wallpaper": "/api/desktop/wallpaper?t=12345"})
	if dOK["custom_wallpaper"] != "/api/desktop/wallpaper?t=12345" {
		t.Fatalf("expected valid custom_wallpaper kept, got %q", dOK["custom_wallpaper"])
	}
}
