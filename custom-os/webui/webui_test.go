package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	if !isValidCIDRorIPv4("10.0.0.2/24") || !isValidCIDRorIPv4("") || isValidCIDRorIPv4("bad/99") {
		t.Fatal("isValidCIDRorIPv4 check failed")
	}
	if !reHostname.MatchString("r28s-router") || reHostname.MatchString("bad host;id") {
		t.Fatal("reHostname check failed")
	}
	if !reMAC.MatchString("AA:BB:CC:DD:EE:FF") || reMAC.MatchString("ZZ:BB:CC:DD:EE:FF") {
		t.Fatal("reMAC check failed")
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
	if _, err := parseVPNURI("ftp://bad.example.com:21", ""); err == nil {
		t.Fatal("expected invalid scheme error")
	}

	st := defaultVPNClientStore()
	rp := RouteProfile{
		ID:     "default",
		Name:   "Default",
		Final:  "proxy",
		Direct: "domain_suffix:.ru\nip:1.1.1.1",
		Proxy:  "domain:example.com",
		Block:  "domain_keyword:ads",
	}
	cfgBytes, err := buildSingBoxConfig(p, rp, st.Settings)
	if err != nil {
		t.Fatalf("buildSingBoxConfig failed: %v", err)
	}
	if !json.Valid(cfgBytes) {
		t.Fatalf("invalid sing-box json: %s", string(cfgBytes))
	}
	if !bytes.Contains(cfgBytes, []byte(`"type": "vless"`)) || !bytes.Contains(cfgBytes, []byte(`"domain_suffix"`)) {
		t.Fatalf("missing expected sing-box fields: %s", string(cfgBytes))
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
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("R28S-OS")) {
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

	// Diagnostics USB tools (lsusb, lsblk) and invalid tool rejection
	for _, tool := range []string{"lsusb", "lsblk"} {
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
