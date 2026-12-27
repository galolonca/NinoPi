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
	if !isValidIPv4("192.168.28.1") || isValidIPv4("999.1.1.1") || isValidIPv4("1.2.3.4;id") {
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
}
