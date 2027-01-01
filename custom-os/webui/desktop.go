package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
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

const (
	maxFSReadBytes     = 512 * 1024
	maxFSWriteBytes    = 1024 * 1024
	maxFSUploadBytes   = 128 << 20
	maxFSCopyBytes     = 128 << 20
	maxWallpaperBytes  = 8 << 20
	maxShortcutBytes   = 8 * 1024
	maxTermSessions    = 6
	termRingBufSize    = 64 * 1024
	desktopDirPath     = "/root/Desktop"
	usbMountRoot       = "/mnt/usb"
	wallpaperStoreDir  = "/var/lib/r28s"
	defaultUIMode      = "desktop"
	defaultTimezoneStr = "Europe/Moscow"
)

var (
	reTimezone      = regexp.MustCompile(`^[A-Za-z0-9_/+.-]{1,64}$`)
	reUSBDevName    = regexp.MustCompile(`^(sd[a-z][0-9]{0,2}|nvme[0-9]n[0-9]p[0-9]+|mmcblk[0-9]p[0-9]+)$`)
	reHexAccent     = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	reSlugNonWord   = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	reWallpaperPath = regexp.MustCompile(`^(/api/desktop/wallpaper(\?[A-Za-z0-9_=&.-]*)?)?$`)

	allowedTaskServices = map[string]bool{
		"r28s-network":   true,
		"r28s-firewall":  true,
		"r28s-vpn":       true,
		"r28s-zapret":    true,
		"r28s-vpn-watch": true,
		"dnsmasq":        true,
		"sshd":           true,
		"chronyd":        true,
		"containerd":     true,
		"docker":         true,
	}

	taskServiceOrder = []string{
		"r28s-network",
		"r28s-firewall",
		"r28s-vpn",
		"r28s-zapret",
		"r28s-vpn-watch",
		"dnsmasq",
		"sshd",
		"chronyd",
		"containerd",
		"docker",
	}

	allowedWallpapers = map[string]bool{
		"aurora":    true,
		"midnight":  true,
		"cybergrid": true,
		"forest":    true,
		"sunset":    true,
		"minimal":   true,
		"custom":    true,
	}

	protectedSysPaths = map[string]bool{
		"/":      true,
		"/bin":   true,
		"/sbin":  true,
		"/usr":   true,
		"/lib":   true,
		"/lib64": true,
		"/etc":   true,
		"/proc":  true,
		"/sys":   true,
		"/dev":   true,
		"/boot":  true,
		"/var":   true,
		"/run":   true,
		"/root":  true,
	}
)

// ==================== CUSTOM IP BLOCKLIST VALIDATION ====================

func sanitizeCustomIPBlocklists(in []CustomIPBlocklist) ([]CustomIPBlocklist, error) {
	if len(in) > 25 {
		return nil, fmt.Errorf("максимум 25 пользовательских IP-блоклистов")
	}
	out := make([]CustomIPBlocklist, 0, len(in))
	seen := map[string]bool{}
	for idx, raw := range in {
		name := strings.TrimSpace(raw.Name)
		if name == "" || len(name) > 80 {
			return nil, fmt.Errorf("некорректное название списка #%d (1–80 символов)", idx+1)
		}
		urlStr := strings.TrimSpace(raw.URL)
		if len(urlStr) == 0 || len(urlStr) > 512 {
			return nil, fmt.Errorf("некорректный URL списка %q", name)
		}
		if !(strings.HasPrefix(urlStr, "http://") || strings.HasPrefix(urlStr, "https://")) {
			return nil, fmt.Errorf("URL списка %q должен начинаться с http:// или https://", name)
		}
		if strings.ContainsAny(urlStr, " \t\r\n'\"\\") {
			return nil, fmt.Errorf("URL списка %q содержит недопустимые символы", name)
		}
		cat := strings.TrimSpace(raw.Category)
		if cat == "" {
			cat = "custom"
		}
		if len(cat) > 32 {
			cat = cat[:32]
		}
		desc := strings.TrimSpace(raw.Description)
		if len(desc) > 160 {
			desc = desc[:160]
		}
		id := strings.TrimSpace(raw.ID)
		if id == "" || !reCustomBLID.MatchString(id) {
			slug := strings.Trim(reSlugNonWord.ReplaceAllString(strings.ToLower(name), "-"), "-")
			if slug == "" {
				slug = fmt.Sprintf("list-%d", idx+1)
			}
			if len(slug) > 36 {
				slug = slug[:36]
			}
			id = slug
			if seen[id] {
				id = fmt.Sprintf("%s-%d", slug, idx+1)
			}
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, CustomIPBlocklist{
			ID:          id,
			Name:        name,
			URL:         urlStr,
			Category:    cat,
			Description: desc,
			Enabled:     raw.Enabled,
		})
	}
	return out, nil
}

// ==================== UI PREFS & FIRST-RUN SETUP WIZARD ====================

func defaultDesktopMap() map[string]any {
	return map[string]any{
		"wallpaper":        "aurora",
		"accent":           "#4f8cff",
		"icon_size":        "md",
		"custom_wallpaper": "",
		"icons_pos":        map[string]any{},
	}
}

func normalizeDesktopMap(raw any) map[string]any {
	out := defaultDesktopMap()
	m, ok := raw.(map[string]any)
	if !ok {
		return out
	}
	if wp, ok := m["wallpaper"].(string); ok && allowedWallpapers[wp] {
		out["wallpaper"] = wp
	}
	if acc, ok := m["accent"].(string); ok && reHexAccent.MatchString(acc) {
		out["accent"] = acc
	}
	if sz, ok := m["icon_size"].(string); ok && (sz == "sm" || sz == "md" || sz == "lg") {
		out["icon_size"] = sz
	}
	if cw, ok := m["custom_wallpaper"].(string); ok {
		if reWallpaperPath.MatchString(strings.TrimSpace(cw)) {
			out["custom_wallpaper"] = strings.TrimSpace(cw)
		} else {
			out["custom_wallpaper"] = ""
		}
	}
	if pos, ok := m["icons_pos"].(map[string]any); ok {
		out["icons_pos"] = pos
	}
	return out
}

func applyTimezone(tz string) {
	if !reTimezone.MatchString(tz) || strings.Contains(tz, "..") {
		return
	}
	zoneFile := filepath.Join("/usr/share/zoneinfo", tz)
	if st, err := os.Stat(zoneFile); err == nil && !st.IsDir() {
		_ = os.Remove("/etc/localtime")
		_ = os.Symlink(zoneFile, "/etc/localtime")
		_ = os.WriteFile("/etc/timezone", []byte(tz+"\n"), 0644)
	}
}

func (s *Server) isDefaultWebUIPass() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return subtle.ConstantTimeCompare([]byte(hashPassword(s.auth.SaltHex, defaultPass)), []byte(s.auth.HashHex)) == 1
}

func (s *Server) handleUIPrefsGet(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfigMap()
	setupDone, _ := cfg["setup_completed"].(bool)
	uiMode, _ := cfg["ui_mode"].(string)
	if uiMode != "desktop" && uiMode != "classic" {
		uiMode = defaultUIMode
	}
	lang, _ := cfg["language"].(string)
	if !supportedLanguages[lang] {
		lang = "ru"
	}
	tz, _ := cfg["timezone"].(string)
	if tz == "" {
		tz = defaultTimezoneStr
	}
	hostname, _ := cfg["hostname"].(string)
	wanMode, _ := cfg["wan_mode"].(string)
	lanIP, _ := cfg["lan_ip"].(string)
	wifiEn, _ := cfg["wifi_enabled"].(bool)
	wifiSSID, _ := cfg["wifi_ssid"].(string)
	wifiBand, _ := cfg["wifi_band"].(string)
	adblockEn, _ := cfg["adblock_enabled"].(bool)
	idsEn := true
	if secMap, ok := cfg["security"].(map[string]any); ok {
		if v, ok := secMap["ids_enabled"].(bool); ok {
			idsEn = v
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"setup_completed":    setupDone,
		"ui_mode":            uiMode,
		"language":           lang,
		"timezone":           tz,
		"hostname":           hostname,
		"wan_mode":           wanMode,
		"lan_ip":             lanIP,
		"wifi_enabled":       wifiEn,
		"wifi_ssid":          wifiSSID,
		"wifi_band":          wifiBand,
		"ids_enabled":        idsEn,
		"adblock_enabled":    adblockEn,
		"default_webui_pass": s.isDefaultWebUIPass(),
		"desktop":            normalizeDesktopMap(cfg["desktop"]),
	})
}

func (s *Server) handleUIPrefsPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UIMode         string         `json:"ui_mode"`
		SetupCompleted *bool          `json:"setup_completed"`
		Timezone       string         `json:"timezone"`
		Desktop        map[string]any `json:"desktop"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	cfg := s.readConfigMap()
	if req.UIMode != "" {
		if req.UIMode != "desktop" && req.UIMode != "classic" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ui_mode must be desktop or classic"})
			return
		}
		cfg["ui_mode"] = req.UIMode
	}
	if req.SetupCompleted != nil {
		cfg["setup_completed"] = *req.SetupCompleted
	}
	if req.Timezone != "" {
		if !reTimezone.MatchString(req.Timezone) || strings.Contains(req.Timezone, "..") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный часовой пояс"})
			return
		}
		cfg["timezone"] = req.Timezone
		applyTimezone(req.Timezone)
	}
	if req.Desktop != nil {
		cur := normalizeDesktopMap(cfg["desktop"])
		if wp, ok := req.Desktop["wallpaper"].(string); ok && allowedWallpapers[wp] {
			cur["wallpaper"] = wp
		}
		if acc, ok := req.Desktop["accent"].(string); ok && reHexAccent.MatchString(acc) {
			cur["accent"] = acc
		}
		if sz, ok := req.Desktop["icon_size"].(string); ok && (sz == "sm" || sz == "md" || sz == "lg") {
			cur["icon_size"] = sz
		}
		if pos, ok := req.Desktop["icons_pos"].(map[string]any); ok {
			cur["icons_pos"] = pos
		}
		cfg["desktop"] = cur
	}
	if err := s.writeConfigMap(cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.handleUIPrefsGet(w, r)
}

func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Language        string `json:"language"`
		UIMode          string `json:"ui_mode"`
		Hostname        string `json:"hostname"`
		Timezone        string `json:"timezone"`
		WANMode         string `json:"wan_mode"`
		WANIP           string `json:"wan_ip"`
		WANGW           string `json:"wan_gw"`
		PPPoEUser       string `json:"pppoe_user"`
		PPPoEPass       string `json:"pppoe_pass"`
		WiFiEnabled     *bool  `json:"wifi_enabled"`
		WiFiSSID        string `json:"wifi_ssid"`
		WiFiPass        string `json:"wifi_pass"`
		WiFiBand        string `json:"wifi_band"`
		LANIP           string `json:"lan_ip"`
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
		IDSEnabled      *bool  `json:"ids_enabled"`
		AdblockEnabled  *bool  `json:"adblock_enabled"`
		Skip            bool   `json:"skip"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}

	cfg := s.readConfigMap()
	lang := "ru"
	if curLang, ok := cfg["language"].(string); ok && supportedLanguages[curLang] {
		lang = curLang
	}
	if req.Language != "" {
		if !supportedLanguages[req.Language] {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Неподдерживаемый язык"})
			return
		}
		lang = req.Language
		cfg["language"] = lang
	}
	uiMode := defaultUIMode
	if curMode, ok := cfg["ui_mode"].(string); ok && (curMode == "desktop" || curMode == "classic") {
		uiMode = curMode
	}
	if req.UIMode != "" {
		if req.UIMode != "desktop" && req.UIMode != "classic" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный режим оболочки"})
			return
		}
		uiMode = req.UIMode
		cfg["ui_mode"] = uiMode
	}

	needNet := false
	needFW := false
	adblockChanged := false
	adblockAct := ""

	if !req.Skip {
		if req.Hostname != "" {
			if !reHostname.MatchString(req.Hostname) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное имя хоста"})
				return
			}
			if prev, _ := cfg["hostname"].(string); prev != req.Hostname {
				cfg["hostname"] = req.Hostname
				needNet = true
			}
		}
		if req.Timezone != "" {
			if !reTimezone.MatchString(req.Timezone) || strings.Contains(req.Timezone, "..") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный часовой пояс"})
				return
			}
			cfg["timezone"] = req.Timezone
			applyTimezone(req.Timezone)
		}
		if req.WANMode != "" {
			if req.WANMode != "dhcp" && req.WANMode != "static" && req.WANMode != "pppoe" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный режим WAN"})
				return
			}
			if prev, _ := cfg["wan_mode"].(string); prev != req.WANMode {
				cfg["wan_mode"] = req.WANMode
				needNet = true
			}
		}
		if req.WANIP != "" {
			if !isValidCIDRorIPv4(req.WANIP) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IP WAN"})
				return
			}
			cfg["wan_ip"] = strings.TrimSpace(req.WANIP)
			needNet = true
		}
		if req.WANGW != "" {
			if !isValidIPv4(req.WANGW) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный шлюз WAN"})
				return
			}
			cfg["wan_gw"] = strings.TrimSpace(req.WANGW)
			needNet = true
		}
		if req.PPPoEUser != "" {
			if strings.ContainsAny(req.PPPoEUser, "\r\n") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Недопустимые символы в логине PPPoE"})
				return
			}
			cfg["pppoe_user"] = req.PPPoEUser
			needNet = true
		}
		if req.PPPoEPass != "" {
			if strings.ContainsAny(req.PPPoEPass, "\r\n") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Недопустимые символы в пароле PPPoE"})
				return
			}
			cfg["pppoe_pass"] = req.PPPoEPass
			needNet = true
		}
		if req.LANIP != "" {
			if !isValidIPv4(req.LANIP) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный IP LAN"})
				return
			}
			if prev, _ := cfg["lan_ip"].(string); prev != req.LANIP {
				cfg["lan_ip"] = req.LANIP
				needNet = true
				needFW = true
			}
		}
		if req.WiFiEnabled != nil {
			prev, _ := cfg["wifi_enabled"].(bool)
			if prev != *req.WiFiEnabled {
				cfg["wifi_enabled"] = *req.WiFiEnabled
				needNet = true
			}
		}
		if req.WiFiSSID != "" {
			if len(req.WiFiSSID) > 32 || strings.ContainsAny(req.WiFiSSID, "\r\n") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "SSID не длиннее 32 символов и без переносов строк"})
				return
			}
			if prev, _ := cfg["wifi_ssid"].(string); prev != req.WiFiSSID {
				cfg["wifi_ssid"] = req.WiFiSSID
				needNet = true
			}
		}
		if req.WiFiPass != "" {
			if len(req.WiFiPass) < 8 || len(req.WiFiPass) > 63 || strings.ContainsAny(req.WiFiPass, "\r\n") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Пароль Wi-Fi должен быть 8–63 символа без переносов строк"})
				return
			}
			if prev, _ := cfg["wifi_pass"].(string); prev != req.WiFiPass {
				cfg["wifi_pass"] = req.WiFiPass
				needNet = true
			}
		}
		if req.WiFiBand != "" {
			if req.WiFiBand != "2.4g" && req.WiFiBand != "5g" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректный диапазон Wi-Fi"})
				return
			}
			if prev, _ := cfg["wifi_band"].(string); prev != req.WiFiBand {
				cfg["wifi_band"] = req.WiFiBand
				needNet = true
			}
		}
		if req.IDSEnabled != nil {
			secMap, ok := cfg["security"].(map[string]any)
			if !ok {
				secMap = map[string]any{}
			}
			prev, _ := secMap["ids_enabled"].(bool)
			if prev != *req.IDSEnabled {
				secMap["ids_enabled"] = *req.IDSEnabled
				cfg["security"] = secMap
				needFW = true
			}
		}
		if req.AdblockEnabled != nil {
			prev, _ := cfg["adblock_enabled"].(bool)
			if prev != *req.AdblockEnabled {
				cfg["adblock_enabled"] = *req.AdblockEnabled
				adblockChanged = true
				adblockAct = "disable"
				if *req.AdblockEnabled {
					adblockAct = "enable"
				}
			}
		}
		if req.NewPassword != "" {
			alreadyDone, _ := cfg["setup_completed"].(bool)
			if alreadyDone {
				s.mu.Lock()
				match := subtle.ConstantTimeCompare([]byte(hashPassword(s.auth.SaltHex, req.CurrentPassword)), []byte(s.auth.HashHex)) == 1
				s.mu.Unlock()
				if !match {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "Для смены пароля укажите текущий пароль"})
					return
				}
			}
			if len(req.NewPassword) < 6 {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Новый пароль должен быть не короче 6 символов"})
				return
			}
			salt, err := randomHex(16)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			secret, err := randomHex(32)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			s.mu.Lock()
			s.auth.SaltHex = salt
			s.auth.HashHex = hashPassword(salt, req.NewPassword)
			s.auth.Secret = secret
			newAuth := s.auth
			s.mu.Unlock()
			if err := saveAuth(s.authPath, newAuth); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			exp := time.Now().Add(sessionTTL)
			http.SetCookie(w, &http.Cookie{
				Name:     sessionCookieName,
				Value:    s.signToken(newAuth.Username, exp.Unix()),
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				MaxAge:   int(sessionTTL.Seconds()),
				Expires:  exp,
			})
		}
	}

	cfg["setup_completed"] = true
	if err := s.writeConfigMap(cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if needNet || needFW || adblockChanged {
		doNet, doFW, doAB, abAct := needNet, needFW, adblockChanged, adblockAct
		go func() {
			time.Sleep(400 * time.Millisecond)
			if doNet {
				_, _ = runCmd(30*time.Second, "/usr/local/sbin/r28s-netapply")
			}
			if doFW {
				_, _ = runCmd(20*time.Second, "/usr/local/sbin/r28s-fwapply")
			}
			if doAB {
				_, _ = runCmd(30*time.Second, "/usr/local/sbin/r28s-adblock", abAct)
			}
		}()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"ui_mode":      uiMode,
		"language":     lang,
		"applying_net": needNet || needFW || adblockChanged,
	})
}

// ==================== WALLPAPER UPLOAD / SERVE ====================

func (s *Server) findCustomWallpaperPath() string {
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp"} {
		p := filepath.Join(wallpaperStoreDir, "wallpaper"+ext)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func (s *Server) handleWallpaperGet(w http.ResponseWriter, r *http.Request) {
	p := s.findCustomWallpaperPath()
	if p == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, p)
}

func (s *Server) handleWallpaperUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWallpaperBytes)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Файл обоев слишком большой (макс. 8 МБ)"})
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	f, header, err := r.FormFile("wallpaper")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Файл не передан"})
		return
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxWallpaperBytes+1))
	if err != nil || len(data) > maxWallpaperBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Ошибка чтения файла (макс. 8 МБ)"})
		return
	}
	var ext string
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		ext = ".png"
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		ext = ".jpg"
	case len(data) > 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		ext = ".webp"
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Поддерживаются только PNG, JPG или WEBP (" + header.Filename + ")"})
		return
	}
	if err := os.MkdirAll(wallpaperStoreDir, 0755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	for _, oldExt := range []string{".png", ".jpg", ".jpeg", ".webp"} {
		_ = os.Remove(filepath.Join(wallpaperStoreDir, "wallpaper"+oldExt))
	}
	dst := filepath.Join(wallpaperStoreDir, "wallpaper"+ext)
	if err := os.WriteFile(dst, data, 0644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	cfg := s.readConfigMap()
	desk := normalizeDesktopMap(cfg["desktop"])
	desk["wallpaper"] = "custom"
	desk["custom_wallpaper"] = "/api/desktop/wallpaper?t=" + strconv.FormatInt(time.Now().Unix(), 10)
	cfg["desktop"] = desk
	_ = s.writeConfigMap(cfg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "desktop": desk})
}

// ==================== FILE MANAGER & SHORTCUTS ====================

func cleanFSPath(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("недопустимый путь")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = desktopDirPath
	}
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("путь должен быть абсолютным")
	}
	return filepath.Clean(raw), nil
}

func isProtectedSystemPath(p string) bool {
	c := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(c); err == nil {
		c = filepath.Clean(resolved)
	}
	if protectedSysPaths[c] || c == filepath.Dir(c) {
		return true
	}
	for _, pref := range []string{"/bin", "/sbin", "/usr", "/lib", "/lib64", "/boot", "/proc", "/sys", "/dev"} {
		if strings.HasPrefix(c, pref+"/") {
			return true
		}
	}
	switch c {
	case "/etc/shadow", "/etc/passwd", "/etc/group", "/etc/fstab", "/etc/inittab", "/etc/r28s/auth.json":
		return true
	}
	return false
}

type fsShortcut struct {
	Name       string `json:"name"`
	Icon       string `json:"icon"`
	TargetType string `json:"target_type"`
	Target     string `json:"target"`
}

type fsEntry struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"`
	IsDir      bool        `json:"is_dir"`
	Size       int64       `json:"size"`
	Mode       string      `json:"mode"`
	ModTime    string      `json:"mod_time"`
	Ext        string      `json:"ext"`
	IsShortcut bool        `json:"is_shortcut"`
	Shortcut   *fsShortcut `json:"shortcut,omitempty"`
}

func (s *Server) handleFSList(w http.ResponseWriter, r *http.Request) {
	p, err := cleanFSPath(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if p == desktopDirPath {
		_ = os.MkdirAll(desktopDirPath, 0755)
	}
	dirents, err := os.ReadDir(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	entries := make([]fsEntry, 0, len(dirents))
	for _, de := range dirents {
		info, err := de.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(p, de.Name())
		ext := strings.ToLower(filepath.Ext(de.Name()))
		ent := fsEntry{
			Name:    de.Name(),
			Path:    full,
			IsDir:   de.IsDir(),
			Size:    info.Size(),
			Mode:    info.Mode().String(),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
			Ext:     ext,
		}
		if !de.IsDir() && strings.HasSuffix(strings.ToLower(de.Name()), ".r28s.json") && info.Size() <= maxShortcutBytes {
			if b, err := os.ReadFile(full); err == nil {
				var sc fsShortcut
				if json.Unmarshal(b, &sc) == nil && sc.Target != "" {
					if sc.Name == "" {
						sc.Name = strings.TrimSuffix(de.Name(), ".r28s.json")
					}
					ent.IsShortcut = true
					ent.Shortcut = &sc
				}
			}
		}
		entries = append(entries, ent)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    p,
		"parent":  parent,
		"entries": entries,
	})
}

func (s *Server) handleFSRead(w http.ResponseWriter, r *http.Request) {
	p, err := cleanFSPath(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	if st.IsDir() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Это папка, а не файл"})
		return
	}
	if !st.Mode().IsRegular() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Чтение спецфайлов запрещено"})
		return
	}
	if st.Size() > maxFSReadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Файл слишком большой для текстового редактора (> 512 КБ)"})
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	isBin := bytes.IndexByte(b, 0) >= 0
	content := ""
	if !isBin {
		content = string(b)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      p,
		"name":      filepath.Base(p),
		"size":      st.Size(),
		"is_binary": isBin,
		"content":   content,
	})
}

func (s *Server) handleFSDownload(w http.ResponseWriter, r *http.Request) {
	p, err := cleanFSPath(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Файл не найден"})
		return
	}
	name := filepath.Base(p)
	ext := strings.ToLower(filepath.Ext(name))
	disp := "attachment"
	safeInline := map[string]string{
		".png":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".webp": "image/webp",
		".gif":  "image/gif",
		".pdf":  "application/pdf",
		".txt":  "text/plain; charset=utf-8",
		".log":  "text/plain; charset=utf-8",
		".json": "text/plain; charset=utf-8",
		".conf": "text/plain; charset=utf-8",
	}
	if r.URL.Query().Get("inline") == "1" {
		if ct, ok := safeInline[ext]; ok {
			disp = "inline"
			w.Header().Set("Content-Type", ct)
		}
	}
	if disp == "attachment" {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	http.ServeFile(w, r, p)
}

func (s *Server) handleFSWrite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxFSWriteBytes+4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	p, err := cleanFSPath(req.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(req.Content) > maxFSWriteBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Содержимое превышает 1 МБ"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	perm := os.FileMode(0644)
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
		perm = st.Mode().Perm()
	}
	tmp := p + ".r28s-tmp"
	if err := os.WriteFile(tmp, []byte(req.Content), perm); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": p, "size": len(req.Content)})
}

func (s *Server) handleFSMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	p, err := cleanFSPath(req.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := os.MkdirAll(p, 0755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": p})
}

func (s *Server) handleFSRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	from, err := cleanFSPath(req.From)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	to, err := cleanFSPath(req.To)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if isProtectedSystemPath(from) || isProtectedSystemPath(to) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Защищённый системный путь"})
		return
	}
	if err := os.Rename(from, to); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": to})
}

func copyFileBounded(src, dst string, total *int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	*total += st.Size()
	if *total > maxFSCopyBytes {
		return fmt.Errorf("превышен лимит копирования (128 МБ)")
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, maxFSCopyBytes+1)); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyEntryRecursive(src, dst string, depth int, total *int64) error {
	if depth > 16 {
		return fmt.Errorf("слишком глубокая вложенность папок")
	}
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !st.IsDir() {
		return copyFileBounded(src, dst, total)
	}
	if err := os.MkdirAll(dst, st.Mode().Perm()); err != nil {
		return err
	}
	items, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, it := range items {
		if err := copyEntryRecursive(filepath.Join(src, it.Name()), filepath.Join(dst, it.Name()), depth+1, total); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleFSCopy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	from, err := cleanFSPath(req.From)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	to, err := cleanFSPath(req.To)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if from == to || strings.HasPrefix(to+"/", from+"/") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Нельзя копировать файл или папку саму в себя"})
		return
	}
	if isProtectedSystemPath(to) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Защищённый системный путь"})
		return
	}
	var total int64
	if err := copyEntryRecursive(from, to, 0, &total); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": to, "bytes": total})
}

func (s *Server) handleFSDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	p, err := cleanFSPath(req.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if isProtectedSystemPath(p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Нельзя удалить защищённый системный каталог"})
		return
	}
	if err := os.RemoveAll(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleFSUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFSUploadBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Ошибка загрузки: " + err.Error()})
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	dir, err := cleanFSPath(r.FormValue("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	f, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Файл не выбран"})
		return
	}
	defer f.Close()

	base := filepath.Base(header.Filename)
	if base == "" || base == "." || base == ".." {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное имя файла"})
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	dst := filepath.Join(dir, base)
	out, err := os.Create(dst)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	n, err := io.Copy(out, f)
	_ = out.Close()
	if err != nil {
		_ = os.Remove(dst)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dst, "size": n})
}

func (s *Server) handleFSShortcut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir        string `json:"dir"`
		Name       string `json:"name"`
		Icon       string `json:"icon"`
		TargetType string `json:"target_type"`
		Target     string `json:"target"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	dir := req.Dir
	if strings.TrimSpace(dir) == "" {
		dir = desktopDirPath
	}
	dir, err := cleanFSPath(dir)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(req.Name)
	target := strings.TrimSpace(req.Target)
	if name == "" || target == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Укажите название и цель ярлыка"})
		return
	}
	tt := req.TargetType
	if tt != "app" && tt != "path" && tt != "url" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target_type должен быть app, path или url"})
		return
	}
	if tt == "url" && !(strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "URL должен начинаться с http:// или https://"})
		return
	}
	icon := strings.TrimSpace(req.Icon)
	if icon == "" {
		icon = "🔗"
	}
	slug := strings.Trim(reSlugNonWord.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if slug == "" {
		slug = "shortcut_" + strconv.FormatInt(time.Now().Unix(), 10)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	sc := fsShortcut{Name: name, Icon: icon, TargetType: tt, Target: target}
	b, _ := json.MarshalIndent(sc, "", "  ")
	dst := filepath.Join(dir, slug+".r28s.json")
	if err := os.WriteFile(dst, append(b, '\n'), 0644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dst, "shortcut": sc})
}

func (s *Server) handleFSUSBList(w http.ResponseWriter, r *http.Request) {
	out, err := runCmdStdout(6*time.Second, "lsblk", "-J", "-b", "-o", "NAME,SIZE,FSTYPE,LABEL,MOUNTPOINT,TRAN,RM,MODEL,TYPE")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"blockdevices": []any{}, "error": strings.TrimSpace(string(out))})
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}

func isRootDiskPartition(dev string) bool {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && (fields[1] == "/" || fields[1] == "/boot") {
			src := strings.TrimPrefix(fields[0], "/dev/")
			if src == dev {
				return true
			}
			// Also block sibling partitions on the same mmcblk disk as rootfs
			if strings.HasPrefix(src, "mmcblk") && strings.HasPrefix(dev, "mmcblk") {
				if idx := strings.IndexByte(src, 'p'); idx > 0 && strings.HasPrefix(dev, src[:idx]) {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) handleFSUSBAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		Dev    string `json:"dev"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	dev := strings.TrimPrefix(strings.TrimSpace(req.Dev), "/dev/")
	if !reUSBDevName.MatchString(dev) || isRootDiskPartition(dev) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Недопустимое или системное устройство"})
		return
	}
	devPath := "/dev/" + dev
	mntPath := filepath.Join(usbMountRoot, dev)
	switch req.Action {
	case "mount":
		if err := os.MkdirAll(mntPath, 0755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		out, err := runCmd(15*time.Second, "mount", devPath, mntPath)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mountpoint": mntPath})
	case "umount":
		_, _ = runCmd(5*time.Second, "sync")
		out, err := runCmd(15*time.Second, "umount", devPath)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "action must be mount or umount"})
	}
}

// ==================== TASK MANAGER & SERVICES ====================

type procEntry struct {
	PID       int    `json:"pid"`
	PPID      int    `json:"ppid"`
	Name      string `json:"name"`
	State     string `json:"state"`
	RSSKB     int64  `json:"rss_kb"`
	Cmdline   string `json:"cmdline"`
	Protected bool   `json:"protected"`
}

func readProcEntries() []procEntry {
	des, err := os.ReadDir("/proc")
	if err != nil {
		return []procEntry{}
	}
	selfPID := os.Getpid()
	out := make([]procEntry, 0, 64)
	for _, de := range des {
		if !de.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(de.Name())
		if err != nil || pid <= 0 {
			continue
		}
		statusBytes, err := os.ReadFile(filepath.Join("/proc", de.Name(), "status"))
		if err != nil {
			continue
		}
		pe := procEntry{PID: pid, Protected: pid <= 1 || pid == selfPID}
		for _, line := range strings.Split(string(statusBytes), "\n") {
			switch {
			case strings.HasPrefix(line, "Name:"):
				pe.Name = strings.TrimSpace(strings.TrimPrefix(line, "Name:"))
			case strings.HasPrefix(line, "State:"):
				fields := strings.Fields(strings.TrimPrefix(line, "State:"))
				if len(fields) > 0 {
					pe.State = fields[0]
				}
			case strings.HasPrefix(line, "PPid:"):
				pe.PPID, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "PPid:")))
			case strings.HasPrefix(line, "VmRSS:"):
				fields := strings.Fields(strings.TrimPrefix(line, "VmRSS:"))
				if len(fields) > 0 {
					pe.RSSKB, _ = strconv.ParseInt(fields[0], 10, 64)
				}
			}
		}
		if cmdBytes, err := os.ReadFile(filepath.Join("/proc", de.Name(), "cmdline")); err == nil && len(cmdBytes) > 0 {
			cleaned := strings.ReplaceAll(string(cmdBytes), "\x00", " ")
			pe.Cmdline = strings.TrimSpace(cleaned)
			if len(pe.Cmdline) > 160 {
				pe.Cmdline = pe.Cmdline[:160]
			}
		}
		if pe.Cmdline == "" {
			pe.Cmdline = "[" + pe.Name + "]"
		}
		out = append(out, pe)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RSSKB != out[j].RSSKB {
			return out[i].RSSKB > out[j].RSSKB
		}
		return out[i].PID < out[j].PID
	})
	if len(out) > 150 {
		out = out[:150]
	}
	return out
}

func readOpenRCStatuses() []map[string]any {
	res := make([]map[string]any, 0, len(taskServiceOrder))
	for _, svc := range taskServiceOrder {
		state := "stopped"
		if out, err := runCmd(3*time.Second, "rc-service", svc, "status"); err == nil {
			state = "started"
		} else {
			low := strings.ToLower(string(out))
			if strings.Contains(low, "crashed") {
				state = "crashed"
			} else if strings.Contains(low, "does not exist") {
				state = "missing"
			}
		}
		res = append(res, map[string]any{"name": svc, "state": state})
	}
	return res
}

func (s *Server) handleTasksList(w http.ResponseWriter, r *http.Request) {
	procs := readProcEntries()
	svcs := readOpenRCStatuses()
	writeJSON(w, http.StatusOK, map[string]any{
		"processes": procs,
		"services":  svcs,
	})
}

func (s *Server) handleTasksKill(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PID    int    `json:"pid"`
		Signal string `json:"signal"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if req.PID <= 1 || req.PID == os.Getpid() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Нельзя завершить системный процесс или веб-панель"})
		return
	}
	sig := strings.ToUpper(strings.TrimSpace(req.Signal))
	if sig != "SIGKILL" && sig != "KILL" {
		sig = "SIGTERM"
	}
	if err := killProcessByPID(req.PID, sig); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pid": req.PID, "signal": sig})
}

func (s *Server) handleTasksService(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
		Action  string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !allowedTaskServices[req.Service] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Сервис не разрешён"})
		return
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Некорректное действие"})
		return
	}
	out, err := runCmd(30*time.Second, "rc-service", req.Service, req.Action)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": strings.TrimSpace(string(out))})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "services": readOpenRCStatuses()})
}

// ==================== WEB TERMINAL (PTY + SSE) ====================

type termSession struct {
	id         string
	pty        ptyHandle
	cmd        *exec.Cmd
	mu         sync.Mutex
	ring       []byte
	subs       map[chan []byte]struct{}
	closed     bool
	lastActive time.Time
}

func (ts *termSession) appendAndBroadcast(chunk []byte) {
	cp := make([]byte, len(chunk))
	copy(cp, chunk)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.lastActive = time.Now()
	ts.ring = append(ts.ring, cp...)
	if len(ts.ring) > termRingBufSize {
		ts.ring = append([]byte(nil), ts.ring[len(ts.ring)-termRingBufSize:]...)
	}
	for ch := range ts.subs {
		select {
		case ch <- cp:
		default:
		}
	}
}

func (ts *termSession) close() {
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		return
	}
	ts.closed = true
	subs := ts.subs
	ts.subs = nil
	ts.mu.Unlock()
	for ch := range subs {
		close(ch)
	}
	_ = ts.pty.Close()
	if ts.cmd != nil && ts.cmd.Process != nil {
		killProcessGroup(ts.cmd.Process.Pid)
		_ = ts.cmd.Process.Kill()
		_, _ = ts.cmd.Process.Wait()
	}
}

type termManager struct {
	mu       sync.Mutex
	sessions map[string]*termSession
	stopCh   chan struct{}
	once     sync.Once
}

func newTermManager() *termManager {
	tm := &termManager{
		sessions: make(map[string]*termSession),
		stopCh:   make(chan struct{}),
	}
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-tm.stopCh:
				return
			case <-ticker.C:
				tm.reapIdle(30 * time.Minute)
			}
		}
	}()
	return tm
}

func (tm *termManager) CloseAll() {
	tm.once.Do(func() { close(tm.stopCh) })
	var all []*termSession
	tm.mu.Lock()
	for id, ts := range tm.sessions {
		all = append(all, ts)
		delete(tm.sessions, id)
	}
	tm.mu.Unlock()
	for _, ts := range all {
		ts.close()
	}
}

func (tm *termManager) reapIdle(maxIdle time.Duration) {
	var stale []*termSession
	now := time.Now()
	tm.mu.Lock()
	for id, ts := range tm.sessions {
		ts.mu.Lock()
		idle := now.Sub(ts.lastActive) > maxIdle || ts.closed
		ts.mu.Unlock()
		if idle {
			stale = append(stale, ts)
			delete(tm.sessions, id)
		}
	}
	tm.mu.Unlock()
	for _, ts := range stale {
		ts.close()
	}
}

func (tm *termManager) get(id string) *termSession {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.sessions[id]
}

func (tm *termManager) remove(id string) *termSession {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	ts := tm.sessions[id]
	delete(tm.sessions, id)
	return ts
}

func (s *Server) handleTermOpen(w http.ResponseWriter, r *http.Request) {
	s.termMgr.mu.Lock()
	if len(s.termMgr.sessions) >= maxTermSessions {
		s.termMgr.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Достигнут лимит сессий терминала (6)"})
		return
	}
	s.termMgr.mu.Unlock()

	shell := "/bin/bash"
	args := []string{"-l"}
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
		args = nil
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = "/root"
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "HOME=/root", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")

	pty, err := startPTYCommand(cmd, 90, 26)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	id, err := randomHex(8)
	if err != nil {
		_ = pty.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	ts := &termSession{
		id:         id,
		pty:        pty,
		cmd:        cmd,
		subs:       make(map[chan []byte]struct{}),
		lastActive: time.Now(),
	}
	s.termMgr.mu.Lock()
	s.termMgr.sessions[id] = ts
	s.termMgr.mu.Unlock()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := pty.Read(buf)
			if n > 0 {
				ts.appendAndBroadcast(buf[:n])
			}
			if err != nil {
				break
			}
		}
		s.termMgr.remove(id)
		ts.close()
	}()

	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) handleTermStream(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	ts := s.termMgr.get(id)
	if ts == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Сессия терминала не найдена"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "streaming unsupported"})
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := make(chan []byte, 64)
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		return
	}
	snapshot := append([]byte(nil), ts.ring...)
	ts.subs[ch] = struct{}{}
	ts.lastActive = time.Now()
	ts.mu.Unlock()

	defer func() {
		ts.mu.Lock()
		if ts.subs != nil {
			delete(ts.subs, ch)
		}
		ts.mu.Unlock()
	}()

	if len(snapshot) > 0 {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.StdEncoding.EncodeToString(snapshot))
		flusher.Flush()
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case data, open := <-ch:
			if !open {
				_, _ = fmt.Fprint(w, "event: close\ndata: eof\n\n")
				flusher.Flush()
				return
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.StdEncoding.EncodeToString(data))
			flusher.Flush()
		}
	}
}

func (s *Server) handleTermInput(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		Data string `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	ts := s.termMgr.get(req.ID)
	if ts == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Сессия терминала не найдена"})
		return
	}
	ts.mu.Lock()
	ts.lastActive = time.Now()
	closed := ts.closed
	ts.mu.Unlock()
	if closed {
		writeJSON(w, http.StatusGone, map[string]any{"error": "Сессия закрыта"})
		return
	}
	if _, err := ts.pty.Write([]byte(req.Data)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTermResize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	ts := s.termMgr.get(req.ID)
	if ts == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Сессия не найдена"})
		return
	}
	if req.Cols < 20 {
		req.Cols = 20
	}
	if req.Cols > 300 {
		req.Cols = 300
	}
	if req.Rows < 8 {
		req.Rows = 8
	}
	if req.Rows > 100 {
		req.Rows = 100
	}
	_ = ts.pty.Resize(uint16(req.Cols), uint16(req.Rows))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTermClose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if ts := s.termMgr.remove(req.ID); ts != nil {
		ts.close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
