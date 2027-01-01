package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopPathProtection(t *testing.T) {
	for _, p := range []string{"/", "/etc", "/bin", "/usr", "/root", "/var", "/etc/shadow", "/boot/boot.scr", "/bin/sh"} {
		if !isProtectedSystemPath(p) {
			t.Fatalf("expected %q to be protected", p)
		}
	}
	if isProtectedSystemPath("/root/Desktop/test.txt") {
		t.Fatal("expected /root/Desktop/test.txt to be editable")
	}
	if _, err := cleanFSPath("relative/path"); err == nil {
		t.Fatal("expected relative path to be rejected")
	}
	if _, err := cleanFSPath("/tmp/bad\x00name"); err == nil {
		t.Fatal("expected NUL path to be rejected")
	}
}

func TestCustomIPBlocklistValidation(t *testing.T) {
	valid, err := sanitizeCustomIPBlocklists([]CustomIPBlocklist{
		{Name: "My Feed", URL: "https://example.com/ips.txt", Enabled: true},
	})
	if err != nil || len(valid) != 1 || valid[0].ID == "" || valid[0].Category != "custom" {
		t.Fatalf("expected valid custom blocklist, got %+v err=%v", valid, err)
	}
	if _, err := sanitizeCustomIPBlocklists([]CustomIPBlocklist{
		{Name: "Bad", URL: "ftp://example.com/ips.txt"},
	}); err == nil {
		t.Fatal("expected non-http URL to be rejected")
	}
	if _, err := sanitizeCustomIPBlocklists([]CustomIPBlocklist{
		{Name: "BadSpace", URL: "https://example.com/bad url.txt"},
	}); err == nil {
		t.Fatal("expected URL with space to be rejected")
	}
}

func TestDesktopFSMkdirWriteReadRenameCopyDeleteAndPrefs(t *testing.T) {
	dir := t.TempDir()
	srv, err := newServer(filepath.Join(dir, "config.json"), filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatalf("newServer failed: %v", err)
	}

	okBody, _ := json.Marshal(map[string]string{"username": defaultUser, "password": defaultPass})
	req := httptest.NewRequest("POST", "/api/login", bytes.NewReader(okBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	cookie := rec.Result().Cookies()[0]

	callJSON := func(method, target string, payload any) *httptest.ResponseRecorder {
		var body []byte
		if payload != nil {
			body, _ = json.Marshal(payload)
		}
		r := httptest.NewRequest(method, target, bytes.NewReader(body))
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}

	// Prefs GET/POST
	w := callJSON("GET", "/api/ui/prefs", nil)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"ui_mode":"desktop"`)) {
		t.Fatalf("unexpected prefs: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("POST", "/api/setup/complete", map[string]any{"skip": true, "language": "en", "ui_mode": "desktop"})
	if w.Code != http.StatusOK {
		t.Fatalf("setup complete failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("POST", "/api/setup/complete", map[string]any{"skip": false, "language": "ru", "ui_mode": "desktop", "hostname": "nanocore-router", "lan_ip": "192.168.10.1", "wifi_pass": "123"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short wifi_pass, got %d %s", w.Code, w.Body.String())
	}
	w = callJSON("POST", "/api/setup/complete", map[string]any{"skip": false, "language": "en", "ui_mode": "desktop", "hostname": "nanocore-router", "lan_ip": "192.168.10.1", "wifi_enabled": true, "wifi_ssid": "NanoCore-Router"})
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("setup complete full failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("GET", "/api/ui/prefs", nil)
	if !bytes.Contains(w.Body.Bytes(), []byte(`"setup_completed":true`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"language":"en"`)) {
		t.Fatalf("expected setup_completed=true and en lang: %s", w.Body.String())
	}
	// After setup_completed=true, changing password without current_password must be forbidden
	w = callJSON("POST", "/api/setup/complete", map[string]any{"skip": false, "new_password": "newsecretpassword"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 changing password after setup without current_password, got %d %s", w.Code, w.Body.String())
	}

	// FS round-trip
	workDir := filepath.Join(dir, "fs-test")
	w = callJSON("POST", "/api/fs/mkdir", map[string]string{"path": workDir})
	if w.Code != http.StatusOK {
		t.Fatalf("mkdir failed: %d %s", w.Code, w.Body.String())
	}
	filePath := filepath.Join(workDir, "hello.txt")
	w = callJSON("POST", "/api/fs/write", map[string]string{"path": filePath, "content": "hello r28s"})
	if w.Code != http.StatusOK {
		t.Fatalf("write failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("GET", "/api/fs/read?path="+url.QueryEscape(filePath), nil)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("hello r28s")) {
		t.Fatalf("read failed: %d %s", w.Code, w.Body.String())
	}
	copyPath := filepath.Join(workDir, "copy.txt")
	w = callJSON("POST", "/api/fs/copy", map[string]string{"from": filePath, "to": copyPath})
	if w.Code != http.StatusOK {
		t.Fatalf("copy failed: %d %s", w.Code, w.Body.String())
	}
	// Self-copy must fail without truncating the file
	w = callJSON("POST", "/api/fs/copy", map[string]string{"from": filePath, "to": filePath})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for self-copy, got %d", w.Code)
	}
	// HTML download?inline=1 must force attachment + sandbox CSP
	htmlPath := filepath.Join(workDir, "x.html")
	_ = os.WriteFile(htmlPath, []byte("<script>alert(1)</script>"), 0644)
	w = callJSON("GET", "/api/fs/download?inline=1&path="+url.QueryEscape(htmlPath), nil)
	if w.Code != http.StatusOK || !bytes.Contains([]byte(w.Header().Get("Content-Disposition")), []byte("attachment")) || w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected safe attachment download for html, cd=%q csp=%q", w.Header().Get("Content-Disposition"), w.Header().Get("Content-Security-Policy"))
	}
	renPath := filepath.Join(workDir, "renamed.txt")
	w = callJSON("POST", "/api/fs/rename", map[string]string{"from": copyPath, "to": renPath})
	if w.Code != http.StatusOK {
		t.Fatalf("rename failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("POST", "/api/fs/shortcut", map[string]string{"dir": workDir, "name": "My VPN", "icon": "🛡️", "target_type": "app", "target": "vpn"})
	if w.Code != http.StatusOK {
		t.Fatalf("shortcut failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("GET", "/api/fs/list?path="+url.QueryEscape(workDir), nil)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"is_shortcut":true`)) {
		t.Fatalf("list failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("POST", "/api/fs/delete", map[string]string{"path": "/etc"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deleting /etc, got %d", w.Code)
	}
	w = callJSON("POST", "/api/fs/delete", map[string]string{"path": renPath})
	if w.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", w.Code, w.Body.String())
	}

	// Tasks endpoint & protected kill
	w = callJSON("GET", "/api/tasks", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("tasks list failed: %d %s", w.Code, w.Body.String())
	}
	w = callJSON("POST", "/api/tasks/kill", map[string]any{"pid": 1, "signal": "SIGTERM"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 killing PID 1, got %d", w.Code)
	}
	w = callJSON("POST", "/api/tasks/kill", map[string]any{"pid": os.Getpid(), "signal": "SIGTERM"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 killing self, got %d", w.Code)
	}
}
