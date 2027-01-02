package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxAPKUploadBytes = 256 << 20 // 256 MiB
	maxCfgUploadBytes = 32 << 20  // 32 MiB
)

var (
	rePkgName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._]{1,127}$`)
	reHostname  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)
	reIface     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,20}$`)
	reHostOrIP  = regexp.MustCompile(`^[A-Za-z0-9.-]{1,128}$`)
	reMAC       = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}$`)
	reSafeText  = regexp.MustCompile(`^[A-Za-z0-9._:/@%+\-=, ]{1,128}$`)
	reImageName = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,160}$`)
	reKeyCode   = regexp.MustCompile(`^(HOME|BACK|APP_SWITCH|ENTER|DEL|POWER|WAKEUP|MENU|VOLUME_UP|VOLUME_DOWN|[0-9]{1,3})$`)
)

func isValidIPv4(s string) bool {
	ip := net.ParseIP(strings.TrimSpace(s))
	return ip != nil && ip.To4() != nil
}

func isValidCIDRorIPv4(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if ip, _, err := net.ParseCIDR(s); err == nil {
		return ip != nil && ip.To4() != nil
	}
	return isValidIPv4(s)
}

func validateHostArg(s string) bool {
	return reHostOrIP.MatchString(s) && !strings.HasPrefix(s, "-")
}

func validateIfaceArg(s string) bool {
	return reIface.MatchString(s) && !strings.HasPrefix(s, "-")
}

func isValidPackage(s string) bool {
	return rePkgName.MatchString(s) && !strings.Contains(s, "..")
}

func isValidImageName(s string) bool {
	return reImageName.MatchString(s) && !strings.HasPrefix(s, "-") && !strings.Contains(s, "..")
}

func childEnvWithHome() []string {
	const stdPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	env := os.Environ()
	hasHome := false
	hasPath := false
	for i, kv := range env {
		if strings.HasPrefix(kv, "HOME=") {
			val := strings.TrimPrefix(kv, "HOME=")
			if val == "" || val == "/" {
				env[i] = "HOME=/root"
			}
			hasHome = true
		} else if strings.HasPrefix(kv, "PATH=") {
			val := strings.TrimPrefix(kv, "PATH=")
			if val == "" {
				env[i] = "PATH=" + stdPath
			} else if !strings.Contains(":"+val+":", ":/usr/local/sbin:") {
				env[i] = "PATH=" + stdPath + ":" + val
			}
			hasPath = true
		}
	}
	if !hasHome {
		env = append(env, "HOME=/root")
	}
	if !hasPath {
		env = append(env, "PATH="+stdPath)
	}
	return env
}

func cmdErrMsg(out []byte, err error) string {
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Истекло время ожидания ответа от службы роутера (timeout)"
	}
	if err != nil {
		return err.Error()
	}
	return "Неизвестная ошибка службы"
}

func writeCmdError(w http.ResponseWriter, r *http.Request, out []byte, err error) {
	msg := cmdErrMsg(out, err)
	log.Printf("[500] %s %s: %s", r.Method, r.URL.Path, msg)
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": msg})
}

func runCmd(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = childEnvWithHome()
	return cmd.CombinedOutput()
}

func runCmdStdin(timeout time.Duration, stdin string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = childEnvWithHome()
	cmd.Stdin = strings.NewReader(stdin)
	return cmd.CombinedOutput()
}

func runCmdStdout(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = childEnvWithHome()
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if errBuf.Len() > 0 {
			return errBuf.Bytes(), err
		}
		return out.Bytes(), err
	}
	return out.Bytes(), nil
}

func writeRawJSON(w http.ResponseWriter, status int, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		msg := string(trimmed)
		if msg == "" {
			msg = "Пустой или некорректный JSON-ответ службы"
		}
		log.Printf("[500] writeRawJSON invalid output: %q", msg)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": msg})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(trimmed)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIPFromReq(r)
	if locked, mins := s.checkLoginLocked(ip); locked {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": fmt.Sprintf("Слишком много попыток входа. Повторите через %d мин.", mins)})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	s.mu.Lock()
	a := s.auth
	s.mu.Unlock()
	gotHash := hashPassword(a.SaltHex, req.Password)
	userOK := subtle.ConstantTimeCompare([]byte(req.Username), []byte(a.Username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(gotHash), []byte(a.HashHex)) == 1
	if !userOK || !passOK {
		s.recordLoginFailure(ip)
		time.Sleep(300 * time.Millisecond)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid credentials"})
		return
	}
	s.recordLoginSuccess(ip)
	exp := time.Now().Add(sessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.signToken(a.Username, exp),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": a.Username})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"authenticated": false})
		return
	}
	s.mu.Lock()
	u := s.auth.Username
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "username": u, "version": appVersion, "os_name": "NanoCore OS"})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		Next    string `json:"next"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if len(req.Next) < 6 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Пароль должен быть не короче 6 символов"})
		return
	}
	s.mu.Lock()
	if subtle.ConstantTimeCompare([]byte(hashPassword(s.auth.SaltHex, req.Current)), []byte(s.auth.HashHex)) != 1 {
		s.mu.Unlock()
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Неверный текущий пароль"})
		return
	}
	salt, err := randomHex(16)
	if err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	secret, err := randomHex(32)
	if err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.auth.SaltHex = salt
	s.auth.HashHex = hashPassword(salt, req.Next)
	s.auth.Secret = secret
	newAuth := s.auth
	s.mu.Unlock()
	if err := saveAuth(s.authPath, newAuth); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	exp := time.Now().Add(sessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.signToken(newAuth.Username, exp),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSysinfo(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(20*time.Second, "/usr/local/sbin/r28s-sysinfo")
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	src := r.URL.Query().Get("source")
	allowed := map[string]string{
		"webui":    "/var/log/r28s/webui.err",
		"security": "/var/log/r28s/security.log",
		"hostapd":  "/var/log/r28s/hostapd.log",
		"netapply": "/var/log/r28s/netapply.log",
		"fwapply":  "/var/log/r28s/fwapply.log",
		"dnsmasq":  "/var/log/r28s/dnsmasq.log",
		"singbox":  "/var/log/r28s/sing-box.log",
		"openvpn":  "/var/log/r28s/openvpn.log",
		"zapret":   "/var/log/r28s/zapret.log",
		"docker":   "/var/log/docker.log",
		"microg":   "/var/log/r28s/microg-install.log",
		"dmesg":    "__dmesg__",
	}
	path, ok := allowed[src]
	if !ok {
		path = "__dmesg__"
	}
	if path == "__dmesg__" {
		out, _ := runCmdStdout(5*time.Second, "dmesg")
		lines := strings.Split(string(out), "\n")
		if len(lines) > 160 {
			lines = lines[len(lines)-160:]
		}
		writeJSON(w, http.StatusOK, map[string]any{"source": "dmesg", "text": strings.Join(lines, "\n")})
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"source": src, "text": "(лог пока пуст)"})
		return
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src, "text": strings.Join(lines, "\n")})
}

func (s *Server) handleConntrack(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(5*time.Second, "conntrack", "-L")
	if err != nil {
		// Fallback to /proc/net/nf_conntrack
		if b, e2 := os.ReadFile("/proc/net/nf_conntrack"); e2 == nil {
			out = b
		}
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) > 120 {
		lines = lines[:120]
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": strings.Join(lines, "\n")})
}

func (s *Server) handleSystemAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action  string `json:"action"`
		Service string `json:"service"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	switch req.Action {
	case "reboot":
		go func() {
			time.Sleep(500 * time.Millisecond)
			_ = exec.Command("reboot").Run()
		}()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Перезагрузка..."})
	case "poweroff":
		go func() {
			time.Sleep(500 * time.Millisecond)
			_ = exec.Command("poweroff").Run()
		}()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Выключение..."})
	case "restart-service":
		allowedSvc := map[string]bool{
			"r28s-network": true, "r28s-firewall": true, "r28s-vpn-watch": true,
			"dnsmasq": true, "sshd": true, "chronyd": true, "docker": true,
		}
		if !allowedSvc[req.Service] {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "service not allowed"})
			return
		}
		out, err := runCmd(30*time.Second, "rc-service", req.Service, "restart")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": string(out)})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown action"})
	}
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(s.cfgPath)
	if err != nil {
		b, err = os.ReadFile("/etc/r28s/config.default.json")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "config missing"})
			return
		}
	}
	writeRawJSON(w, http.StatusOK, b)
}

func (s *Server) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "read failed"})
		return
	}
	var incoming map[string]any
	if err := json.Unmarshal(body, &incoming); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	// Merge ONLY allowed network/Wi-Fi/general fields so security/android/desktop are never clobbered
	allowedKeys := map[string]bool{
		"hostname": true, "language": true, "webui_port": true,
		"wan_if": true, "wan_mode": true, "wan_ip": true, "wan_gw": true, "wan_dns": true,
		"pppoe_user": true, "pppoe_pass": true,
		"lan_if": true, "lan_ip": true, "lan_cidr": true, "dhcp_start": true, "dhcp_end": true,
		"port_forwards": true,
		"wifi_enabled": true, "wifi_if": true, "wifi_ssid": true, "wifi_pass": true,
		"wifi_band": true, "wifi_standard": true, "wifi_channel": true, "wifi_width": true,
		"wifi_country": true, "wifi_txpower": true, "wifi_security": true, "wifi_pmf": true,
		"wifi_hidden": true, "wifi_isolate": true, "wifi_max_sta": true,
		"wifi_beacon_int": true, "wifi_dtim": true, "wifi_wmm": true, "wifi_short_gi": true,
		"wifi_mac_mode": true, "wifi_mac_list": true,
	}
	cfg := s.readConfigMap()
	for k, v := range incoming {
		if allowedKeys[k] {
			cfg[k] = v
		}
	}
	if h, ok := cfg["hostname"].(string); ok && h != "" && !reHostname.MatchString(h) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный hostname"})
		return
	}
	if m, ok := cfg["wan_mode"].(string); ok && m != "" && m != "dhcp" && m != "static" && m != "pppoe" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный режим WAN"})
		return
	}
	if v, ok := cfg["wan_dns"].(string); ok && strings.TrimSpace(v) != "" {
		for _, item := range strings.Split(v, ",") {
			ip := strings.TrimSpace(item)
			if ip != "" && !isValidIPv4(ip) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный DNS IPv4: " + ip})
				return
			}
		}
	}
	for _, k := range []string{"pppoe_user", "pppoe_pass"} {
		if v, ok := cfg[k].(string); ok && strings.ContainsAny(v, "\r\n") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Недопустимые переносы строк в " + k})
			return
		}
	}
	for _, k := range []string{"wan_if", "lan_if", "wifi_if"} {
		if v, ok := cfg[k].(string); ok && v != "" && !validateIfaceArg(v) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный интерфейс: " + k})
			return
		}
	}
	for _, k := range []string{"lan_ip", "dhcp_start", "dhcp_end", "wan_gw"} {
		if v, ok := cfg[k].(string); ok && v != "" && !isValidIPv4(v) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IPv4: " + k})
			return
		}
	}
	if v, ok := cfg["wan_ip"].(string); ok && strings.TrimSpace(v) != "" && !isValidCIDRorIPv4(v) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный wan_ip"})
		return
	}
	if v, ok := cfg["lan_cidr"].(float64); ok && (int(v) < 8 || int(v) > 30) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Маска LAN (CIDR) должна быть 8–30"})
		return
	}
	if v, ok := cfg["webui_port"].(float64); ok && v != 0 && (int(v) < 1 || int(v) > 65535) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Порт WebUI должен быть 1–65535"})
		return
	}
	if rawPF, ok := cfg["port_forwards"].([]any); ok {
		cleanPF := make([]any, 0, len(rawPF))
		for _, item := range rawPF {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			proto, _ := m["proto"].(string)
			if proto != "tcp" && proto != "udp" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Протокол проброса портов должен быть tcp или udp"})
				return
			}
			destIP, _ := m["dest_ip"].(string)
			if !isValidIPv4(destIP) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IP назначения в пробросе портов: " + destIP})
				return
			}
			extP, _ := m["ext_port"].(float64)
			dstP, _ := m["dest_port"].(float64)
			if int(extP) < 1 || int(extP) > 65535 || int(dstP) < 1 || int(dstP) > 65535 {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Порты проброса должны быть 1–65535"})
				return
			}
			cleanPF = append(cleanPF, map[string]any{
				"proto":     proto,
				"ext_port":  int(extP),
				"dest_ip":   strings.TrimSpace(destIP),
				"dest_port": int(dstP),
			})
		}
		cfg["port_forwards"] = cleanPF
	}
	// Validate fine-grained Wi-Fi settings
	if v, ok := cfg["wifi_band"].(string); ok && v != "" && v != "2.4g" && v != "5g" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный диапазон Wi-Fi (2.4g / 5g)"})
		return
	}
	if v, ok := cfg["wifi_standard"].(string); ok && v != "" {
		switch v {
		case "n", "ac", "ax", "legacy":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный стандарт Wi-Fi"})
			return
		}
	}
	if v, ok := cfg["wifi_width"].(float64); ok && v != 0 {
		switch int(v) {
		case 20, 40, 80, 160:
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректная ширина канала Wi-Fi"})
			return
		}
	}
	if v, ok := cfg["wifi_country"].(string); ok && v != "" {
		up := strings.ToUpper(strings.TrimSpace(v))
		if len(up) != 2 || up[0] < 'A' || up[0] > 'Z' || up[1] < 'A' || up[1] > 'Z' {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Код страны Wi-Fi должен состоять из 2 латинских букв"})
			return
		}
		cfg["wifi_country"] = up
	}
	if v, ok := cfg["wifi_security"].(string); ok && v != "" {
		switch v {
		case "open", "wpa2", "wpa2_wpa3", "wpa3":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный тип шифрования Wi-Fi"})
			return
		}
	}
	if v, ok := cfg["wifi_pmf"].(string); ok && v != "" {
		switch v {
		case "disabled", "optional", "required":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное значение PMF"})
			return
		}
	}
	if v, ok := cfg["wifi_mac_mode"].(string); ok && v != "" {
		switch v {
		case "disabled", "allow", "deny":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный режим MAC-фильтра"})
			return
		}
	}
	if rawList, ok := cfg["wifi_mac_list"].([]any); ok {
		clean := make([]string, 0, len(rawList))
		for _, item := range rawList {
			ms, _ := item.(string)
			ms = strings.TrimSpace(ms)
			if ms == "" {
				continue
			}
			if !reMAC.MatchString(ms) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный MAC в фильтре: " + ms})
				return
			}
			clean = append(clean, strings.ToUpper(ms))
		}
		cfg["wifi_mac_list"] = clean
	}
	if v, ok := cfg["wifi_ssid"].(string); ok {
		if strings.ContainsAny(v, "\r\n") || len(v) > 32 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "SSID должен быть не длиннее 32 байт и без переносов строк"})
			return
		}
	}
	if v, ok := cfg["wifi_pass"].(string); ok && strings.ContainsAny(v, "\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Пароль Wi-Fi не должен содержать переносы строк"})
		return
	}
	if en, _ := cfg["wifi_enabled"].(bool); en {
		sec, _ := cfg["wifi_security"].(string)
		if sec == "" {
			sec = "wpa2"
		}
		pw, _ := cfg["wifi_pass"].(string)
		if sec != "open" && len(pw) < 8 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Пароль Wi-Fi должен быть не короче 8 символов"})
			return
		}
	}
	checkRange := func(key string, min, max int, label string) bool {
		if v, ok := cfg[key].(float64); ok {
			if int(v) < min || int(v) > max {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("%s: допустимо %d–%d", label, min, max)})
				return false
			}
		}
		return true
	}
	if !checkRange("wifi_channel", 0, 165, "Канал Wi-Fi") ||
		!checkRange("wifi_txpower", 0, 30, "Мощность Wi-Fi") ||
		!checkRange("wifi_max_sta", 1, 128, "Макс. клиентов Wi-Fi") ||
		!checkRange("wifi_beacon_int", 50, 1000, "Beacon interval") ||
		!checkRange("wifi_dtim", 1, 10, "DTIM") {
		return
	}
	if err := s.writeConfigMap(cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out1, err1 := runCmd(30*time.Second, "/usr/local/sbin/r28s-netapply")
	out2, err2 := runCmd(20*time.Second, "/usr/local/sbin/r28s-fwapply")
	if err1 != nil || err2 != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"warning": strings.TrimSpace(string(out1) + "\n" + string(out2)),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdblockGet(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-adblock", "status")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": string(out)})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdblockPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	switch req.Action {
	case "enable", "disable", "update":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid action"})
		return
	}
	out, err := runCmdStdout(90*time.Second, "/usr/local/sbin/r28s-adblock", req.Action)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": string(out)})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleVPNGet(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-vpnctl", "status")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": string(out)})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleVPNPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action   string `json:"action"`
		Content  string `json:"content"`
		Enabled  bool   `json:"enabled"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 512*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	allowed := map[string]bool{
		"wg-save": true, "wg-genkey": true, "wg-up": true, "wg-down": true, "wg-autostart": true,
		"awg-save": true, "awg-up": true, "awg-down": true, "awg-autostart": true,
		"singbox-save": true, "singbox-start": true, "singbox-stop": true,
		"ovpn-save": true, "ovpn-start": true, "ovpn-stop": true, "ovpn-autostart": true, "ovpn-auth-save": true,
	}
	if !allowed[req.Action] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid vpn action"})
		return
	}
	if req.Action == "wg-genkey" {
		out, err := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-vpnctl", "wg-genkey")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		writeRawJSON(w, http.StatusOK, out)
		return
	}
	switch req.Action {
	case "wg-autostart", "awg-autostart", "ovpn-autostart":
		s.mu.Lock()
		st := s.loadVPNStoreLocked()
		switch req.Action {
		case "wg-autostart":
			st.WGAutoStart = req.Enabled
		case "awg-autostart":
			st.AWGAutoStart = req.Enabled
		case "ovpn-autostart":
			st.OVPNAutoStart = req.Enabled
		}
		err := s.saveVPNStoreLocked(st)
		s.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		statusOut, _ := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-vpnctl", "status")
		writeRawJSON(w, http.StatusOK, statusOut)
		return
	case "ovpn-auth-save":
		if strings.ContainsAny(req.Username, "\r\n") || strings.ContainsAny(req.Password, "\r\n") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Логин/пароль не должны содержать переносы строк"})
			return
		}
		authFile := "/etc/openvpn/auth.txt"
		if req.Username == "" && req.Password == "" {
			_ = os.Remove(authFile)
		} else {
			if err := os.MkdirAll("/etc/openvpn", 0700); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			content := req.Username + "\n" + req.Password + "\n"
			if err := os.WriteFile(authFile, []byte(content), 0600); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
		}
		statusOut, _ := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-vpnctl", "status")
		writeRawJSON(w, http.StatusOK, statusOut)
		return
	}
	var (
		out []byte
		err error
	)
	if strings.HasSuffix(req.Action, "-save") {
		out, err = runCmdStdin(15*time.Second, req.Content, "/usr/local/sbin/r28s-vpnctl", req.Action)
	} else {
		s.vpnOpMu.Lock()
		out, err = runCmd(30*time.Second, "/usr/local/sbin/r28s-vpnctl", req.Action)
		s.vpnOpMu.Unlock()
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
		return
	}
	st, _ := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-vpnctl", "status")
	writeRawJSON(w, http.StatusOK, st)
}

func (s *Server) handleDockerStatus(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(25*time.Second, "/usr/local/sbin/r28s-dockerctl", "status")
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleDockerAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	switch req.Action {
	case "start", "stop", "restart", "ensure", "autostart-on", "autostart-off", "prune":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid docker action"})
		return
	}
	out, err := runCmdStdout(60*time.Second, "/usr/local/sbin/r28s-dockerctl", req.Action)
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleAndroidStatus(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(25*time.Second, "/usr/local/sbin/r28s-androidctl", "status")
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleAndroidAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		Image  string `json:"image"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	args := []string{}
	timeout := 120 * time.Second
	switch req.Action {
	case "start", "restart":
		args = append(args, req.Action)
		if req.Image != "" {
			if !isValidImageName(req.Image) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное имя образа"})
				return
			}
			args = append(args, req.Image)
		}
		timeout = 5 * time.Minute
	case "reinstall":
		args = append(args, "reinstall")
		if req.Image != "" {
			if !isValidImageName(req.Image) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное имя образа"})
				return
			}
			args = append(args, req.Image)
		}
		timeout = 6 * time.Minute
	case "adb-wake":
		args = append(args, "adb-wake")
		timeout = 45 * time.Second
	case "stop", "reset":
		args = append(args, req.Action)
	case "install-microg":
		args = append(args, "install-microg")
		timeout = 4 * time.Minute
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid action"})
		return
	}
	out, err := runCmdStdout(timeout, "/usr/local/sbin/r28s-androidctl", args...)
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleAndroidAPKUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAPKUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Ошибка чтения multipart-потока: " + err.Error()})
		return
	}
	var (
		tmpPath string
		found   bool
	)
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	for {
		part, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Ошибка загрузки файла: " + perr.Error()})
			return
		}
		if part.FormName() != "apk" {
			_ = part.Close()
			continue
		}
		fname := part.FileName()
		if !strings.HasSuffix(strings.ToLower(fname), ".apk") {
			_ = part.Close()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Поддерживаются только файлы .apk"})
			return
		}
		tmpDir := "/var/lib/r28s/apks"
		_ = os.MkdirAll(tmpDir, 0700)
		tmpFile, terr := os.CreateTemp(tmpDir, "upload-*.apk")
		if terr != nil {
			// Recover if rootfs slipped read-only; try persistent /var/tmp before RAM /tmp
			_, _ = runCmd(5*time.Second, "mount", "-o", "remount,rw", "/")
			_ = os.MkdirAll(tmpDir, 0700)
			tmpFile, terr = os.CreateTemp(tmpDir, "upload-*.apk")
			if terr != nil {
				for _, fallbackDir := range []string{"/var/tmp/r28s-apks", "/tmp/r28s-apks"} {
					_ = os.MkdirAll(fallbackDir, 0700)
					tmpFile, terr = os.CreateTemp(fallbackDir, "upload-*.apk")
					if terr == nil {
						break
					}
				}
				if terr != nil {
					_ = part.Close()
					writeCmdError(w, r, []byte("Не удалось сохранить APK (SD-карта в режиме только для чтения и нет места): "+terr.Error()), terr)
					return
				}
			}
		}
		tmpPath = tmpFile.Name()
		_, cerr := io.Copy(tmpFile, part)
		_ = part.Close()
		_ = tmpFile.Close()
		if cerr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": cerr.Error()})
			return
		}
		found = true
		break
	}
	if !found {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Не найден файл apk"})
		return
	}

	out, err := runCmd(5*time.Minute, "/usr/local/sbin/r28s-androidctl", "install-apk", tmpPath)
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": strings.TrimSpace(string(out))})
}

func (s *Server) handleAndroidApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action  string `json:"action"`
		Package string `json:"package"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !isValidPackage(req.Package) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное имя пакета"})
		return
	}
	var cmdArg string
	timeout := 30 * time.Second
	switch req.Action {
	case "launch":
		cmdArg = "launch-apk"
		timeout = 3 * time.Minute
	case "uninstall":
		cmdArg = "uninstall-apk"
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid action"})
		return
	}
	out, err := runCmd(timeout, "/usr/local/sbin/r28s-androidctl", cmdArg, req.Package)
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAndroidScreen(w http.ResponseWriter, r *http.Request) {
	png, err := runCmdStdout(10*time.Second, "/usr/local/sbin/r28s-androidctl", "screencap")
	if err != nil || len(png) < 8 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "экран недоступен"})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}

func (s *Server) handleAndroidInput(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		X      int    `json:"x"`
		Y      int    `json:"y"`
		X2     int    `json:"x2"`
		Y2     int    `json:"y2"`
		Dur    int    `json:"dur"`
		Text   string `json:"text"`
		Key    string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	var args []string
	switch req.Action {
	case "tap":
		if req.X < 0 || req.Y < 0 || req.X > 4096 || req.Y > 4096 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid coords"})
			return
		}
		args = []string{"input", "tap", strconv.Itoa(req.X), strconv.Itoa(req.Y)}
	case "swipe":
		dur := req.Dur
		if dur <= 0 || dur > 5000 {
			dur = 250
		}
		args = []string{
			"input", "swipe",
			strconv.Itoa(req.X), strconv.Itoa(req.Y),
			strconv.Itoa(req.X2), strconv.Itoa(req.Y2),
			strconv.Itoa(dur),
		}
	case "text":
		if !reSafeText.MatchString(req.Text) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Разрешены только латиница, цифры и базовые символы"})
			return
		}
		args = []string{"input", "text", req.Text}
	case "key":
		if !reKeyCode.MatchString(req.Key) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid key"})
			return
		}
		args = []string{"input", "key", req.Key}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid input action"})
		return
	}
	out, err := runCmd(10*time.Second, "/usr/local/sbin/r28s-androidctl", args...)
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAndroidRoute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool     `json:"enabled"`
		Mode    string   `json:"mode"`
		IPs     []string `json:"ips"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !req.Enabled {
		out, err := runCmdStdout(20*time.Second, "/usr/local/sbin/r28s-androidctl", "route-disable")
		if err != nil {
			writeCmdError(w, r, out, err)
			return
		}
		writeRawJSON(w, http.StatusOK, out)
		return
	}
	mode := req.Mode
	if mode != "ips" {
		mode = "all"
	}
	cleanIPs := make([]string, 0, len(req.IPs))
	for _, raw := range req.IPs {
		ip := strings.TrimSpace(raw)
		if ip == "" {
			continue
		}
		if !isValidIPv4(ip) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IP: " + ip})
			return
		}
		cleanIPs = append(cleanIPs, ip)
	}
	out, err := runCmdStdout(20*time.Second, "/usr/local/sbin/r28s-androidctl", "route-enable", mode, strings.Join(cleanIPs, ","))
	if err != nil {
		writeCmdError(w, r, out, err)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func (s *Server) handleDiag(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tool   string `json:"tool"`
		Target string `json:"target"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	var (
		out []byte
		err error
	)
	switch req.Tool {
	case "ping":
		if !validateHostArg(req.Target) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный адрес"})
			return
		}
		out, err = runCmd(15*time.Second, "ping", "-c", "4", "-W", "2", "--", req.Target)
	case "traceroute":
		if !validateHostArg(req.Target) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный адрес"})
			return
		}
		out, err = runCmd(25*time.Second, "mtr", "-r", "-c", "3", "--", req.Target)
	case "dns":
		if !validateHostArg(req.Target) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный домен"})
			return
		}
		out, err = runCmd(10*time.Second, "dig", "+short", req.Target)
	case "wol":
		if !reMAC.MatchString(req.Target) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный MAC-адрес"})
			return
		}
		out, err = runCmd(5*time.Second, "busybox", "ether-wake", "-i", "br-lan", req.Target)
	case "lsusb":
		out, err = runCmd(10*time.Second, "sh", "-c", "lsusb -t 2>&1; echo '---'; lsusb 2>&1")
	case "lsblk":
		out, err = runCmd(10*time.Second, "lsblk", "-o", "NAME,SIZE,FSTYPE,MOUNTPOINT,MODEL,TRAN")
	case "hw":
		out, err = runCmd(10*time.Second, "sh", "-c", "dmesg | grep -iE 'gmac|stmmac|mdio|phy|aic8800|sdio|usb|r8169|oom|cgroup' | tail -n 80")
	case "services":
		out, err = runCmd(10*time.Second, "rc-status", "-a")
	case "netinfo":
		out, err = runCmd(10*time.Second, "sh", "-c", "ip -br addr; echo '--- ROUTES ---'; ip route show; echo '--- RULES ---'; ip rule show")
	case "nft":
		out, err = runCmd(10*time.Second, "sh", "-c", "nft list table inet r28s 2>&1 | head -n 80")
	case "sbcheck":
		out, err = runCmd(10*time.Second, "sing-box", "check", "-c", "/etc/sing-box/config.json")
	case "modules":
		out, err = runCmd(10*time.Second, "sh", "-c", "lsmod 2>&1; echo '--- WI-FI ---'; iw dev 2>&1; echo '--- WG/AWG ---'; wg show 2>&1; awg show 2>&1")
	case "mem":
		out, err = runCmd(10*time.Second, "sh", "-c", "free -m; echo '--- SWAP ---'; swapon --show 2>&1; echo '--- TOP RSS ---'; ps -o pid,rss,comm | sort -k2 -rn | head -n 20")
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown tool"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": err == nil, "output": string(out)})
}

func validateBackupTar(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("некорректный gzip-архив: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	allowedPrefixes := []string{
		"etc/r28s", "etc/wireguard", "etc/amnezia", "etc/sing-box",
		"etc/openvpn", "etc/dnsmasq.d", "etc/hostapd", "etc/ssh/sshd_config",
		"etc/timezone", "var/lib/r28s", "root/Desktop",
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("ошибка чтения tar-архива: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			return fmt.Errorf("запрещённый тип записи в архиве: %s", hdr.Name)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			return fmt.Errorf("небезопасный путь в архиве: %s", hdr.Name)
		}
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." {
			continue
		}
		ok := false
		for _, pref := range allowedPrefixes {
			if clean == pref || strings.HasPrefix(clean, pref+"/") {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("недопустимый путь в архиве: %s", hdr.Name)
		}
	}
	return nil
}

func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	data, err := runCmdStdout(30*time.Second, "/usr/local/sbin/r28s-backup", "export", "-")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": string(data)})
		return
	}
	fname := fmt.Sprintf("nanocore-backup-%s.tar.gz", time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+fname+"\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxCfgUploadBytes)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, _, err := r.FormFile("backup")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Файл backup не найден"})
		return
	}
	defer file.Close()
	tmpFile, err := os.CreateTemp("/tmp", "r28s-restore-*.tar.gz")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmpFile, file); err != nil {
		tmpFile.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	tmpFile.Close()
	if err := validateBackupTar(tmpPath); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Небезопасный или повреждённый бэкап: " + err.Error()})
		return
	}
	out, err := runCmd(30*time.Second, "/usr/local/sbin/r28s-backup", "restore", tmpPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
		return
	}
	_ = s.reloadAuth()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
