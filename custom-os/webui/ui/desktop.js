"use strict";

/* NanoCore OS v3.1.0 — Classic Desktop OS, File Manager, Terminal, Task Manager & First-Run Setup Wizard */
(function () {
  const BUILTIN_APPS = [
    { id: "dash", title: "Дашборд", icon: "📊", kind: "tab", tab: "dash", pinned: true },
    { id: "files", title: "Проводник", icon: "📁", kind: "native", pinned: true },
    { id: "terminal", title: "Терминал", icon: "💻", kind: "native", pinned: true },
    { id: "vpn", title: "VPN Клиент", icon: "🛡️", kind: "tab", tab: "vpn", pinned: true },
    { id: "android", title: "Android APK", icon: "🤖", kind: "tab", tab: "android", pinned: true },
    { id: "net", title: "Сеть и Wi-Fi", icon: "🌐", kind: "tab", tab: "net", pinned: true },
    { id: "sec", title: "Безопасность", icon: "🔒", kind: "tab", tab: "sec", pinned: true },
    { id: "tasks", title: "Диспетчер задач", icon: "⚙️", kind: "native", pinned: true },
    { id: "editor", title: "Блокнот", icon: "📝", kind: "native", pinned: true },
    { id: "diag", title: "Диагностика", icon: "🩺", kind: "tab", tab: "diag", pinned: false },
    { id: "sys", title: "Система", icon: "🧰", kind: "tab", tab: "sys", pinned: false },
    { id: "settings", title: "Настройки", icon: "🎨", kind: "native", pinned: true },
  ];

  const WALLPAPERS = [
    { id: "aurora", name: "Северное сияние" },
    { id: "midnight", name: "Полночь" },
    { id: "cybergrid", name: "Кибер-сетка" },
    { id: "forest", name: "Тёмный лес" },
    { id: "sunset", name: "Закат" },
    { id: "minimal", name: "Минимализм" },
  ];

  const TIMEZONES = [
    "UTC",
    "Europe/Moscow",
    "Europe/Kaliningrad",
    "Europe/Samara",
    "Asia/Yekaterinburg",
    "Asia/Omsk",
    "Asia/Novosibirsk",
    "Asia/Krasnoyarsk",
    "Asia/Irkutsk",
    "Asia/Yakutsk",
    "Asia/Vladivostok",
    "Asia/Kamchatka",
    "Europe/Kyiv",
    "Europe/Minsk",
    "Asia/Almaty",
    "Asia/Tashkent",
    "Europe/London",
    "Europe/Dublin",
    "Europe/Lisbon",
    "Europe/Paris",
    "Europe/Berlin",
    "Europe/Madrid",
    "Europe/Rome",
    "Europe/Warsaw",
    "Europe/Istanbul",
    "Asia/Dubai",
    "Asia/Kolkata",
    "Asia/Bangkok",
    "Asia/Singapore",
    "Asia/Shanghai",
    "Asia/Tokyo",
    "Asia/Seoul",
    "Australia/Sydney",
    "America/New_York",
    "America/Chicago",
    "America/Denver",
    "America/Los_Angeles",
    "America/Sao_Paulo",
  ];

  let prefs = {
    setup_completed: true,
    ui_mode: "desktop",
    language: "ru",
    timezone: "Europe/Moscow",
    desktop: { wallpaper: "aurora", accent: "#4f8cff", icon_size: "md", custom_wallpaper: "", icons_pos: {} },
  };
  let desktopActive = false;
  let windows = new Map();
  let zTop = 600;
  let clockTimer = null;
  let trayTimer = null;
  let desktopEntries = [];
  let selectedIconKey = null;
  let fmClipboard = null; // { mode: "copy"|"cut", path: string }
  let wizStep = 1;
  let wizShell = "desktop";
  let wizBusy = false;

  function byId(id) { return document.getElementById(id); }

  function escHtml(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, (c) => (
      { "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;", "'": "&#39;" }[c]
    ));
  }

  function showToast(msg, isErr) {
    if (typeof window.toast === "function") window.toast(msg, isErr);
    else console[isErr ? "error" : "log"]("[NanoCore]", msg);
  }

  async function req(url, opts) {
    return window.api(url, opts);
  }

  function applyDesktopTheme() {
    const dv = byId("desktop-view");
    if (!dv) return;
    const d = prefs.desktop || {};
    const wp = d.wallpaper || "aurora";
    WALLPAPERS.forEach((w) => dv.classList.remove("wp-" + w.id));
    if (wp === "custom" && d.custom_wallpaper && /^\/api\/desktop\/wallpaper(\?[A-Za-z0-9_=&.-]*)?$/.test(d.custom_wallpaper)) {
      dv.style.backgroundImage = `url("${d.custom_wallpaper}")`;
    } else {
      dv.style.backgroundImage = "";
      dv.classList.add("wp-" + (WALLPAPERS.some((w) => w.id === wp) ? wp : "aurora"));
    }
    dv.classList.remove("ico-sm", "ico-md", "ico-lg");
    dv.classList.add("ico-" + (d.icon_size || "md"));
    if (d.accent && /^#[0-9A-Fa-f]{6}$/.test(d.accent)) {
      document.documentElement.style.setProperty("--primary", d.accent);
    }
  }

  async function saveDesktopPrefs(patch) {
    try {
      const updated = await req("/api/ui/prefs", { method: "POST", body: patch });
      prefs = Object.assign(prefs, updated);
      applyDesktopTheme();
      return updated;
    } catch (e) {
      showToast(e.message, true);
      return null;
    }
  }

  /* ==================== CLOCK & TRAY ==================== */
  function updateClock() {
    const el = byId("desk-clock");
    if (!el) return;
    const now = new Date();
    const t = now.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    const d = now.toLocaleDateString([], { day: "2-digit", month: "2-digit", year: "2-digit" });
    el.innerHTML = `<div>${escHtml(t)}</div><div class="muted">${escHtml(d)}</div>`;
  }

  async function updateTray() {
    if (!desktopActive || document.hidden) return;
    try {
      const sys = await req("/api/sysinfo");
      window.lastSys = sys;
      const cpu = Math.round(sys.cpu_pct || 0);
      const ram = sys.mem_total_mb ? Math.round((sys.mem_used_mb / sys.mem_total_mb) * 100) : 0;
      const tc = byId("tray-cpu");
      const tr = byId("tray-ram");
      if (tc) tc.textContent = `CPU ${cpu}%`;
      if (tr) tr.textContent = `RAM ${ram}%`;
    } catch (_) {}
    try {
      const vc = await req("/api/vpnclient/state");
      const tv = byId("tray-vpn");
      if (tv) {
        const on = !!(vc && vc.running);
        tv.textContent = on ? "VPN ON" : "VPN OFF";
        tv.classList.toggle("vpn-on", on);
      }
    } catch (_) {}
  }

  /* ==================== CONTEXT MENU ==================== */
  function closeContextMenu() {
    const old = document.querySelector(".desk-ctx");
    if (old) old.remove();
  }

  function openContextMenu(x, y, items) {
    closeContextMenu();
    closeStartMenu();
    const m = document.createElement("div");
    m.className = "desk-ctx";
    items.forEach((it) => {
      if (it.sep) {
        m.appendChild(document.createElement("hr"));
        return;
      }
      const b = document.createElement("button");
      b.type = "button";
      b.innerHTML = `<span>${escHtml(it.icon || "")}</span><span>${escHtml(it.label)}</span>`;
      b.onclick = () => { closeContextMenu(); it.action(); };
      m.appendChild(b);
    });
    document.body.appendChild(m);
    const rect = m.getBoundingClientRect();
    m.style.left = Math.min(x, window.innerWidth - rect.width - 8) + "px";
    m.style.top = Math.min(y, window.innerHeight - rect.height - 52) + "px";
  }

  /* ==================== START MENU ==================== */
  function closeStartMenu() {
    const sm = byId("desk-start-menu");
    if (sm) sm.classList.add("hidden");
  }

  function renderStartMenu(filter) {
    const grid = byId("sm-grid");
    if (!grid) return;
    const q = (filter || "").trim().toLowerCase();
    const list = BUILTIN_APPS.filter((a) => !q || a.title.toLowerCase().includes(q) || a.id.includes(q));
    grid.innerHTML = "";
    list.forEach((app) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "sm-app";
      btn.innerHTML = `<span class="ico">${app.icon}</span><span>${escHtml(app.title)}</span>`;
      btn.onclick = () => { closeStartMenu(); openApp(app.id); };
      grid.appendChild(btn);
    });
  }

  function toggleStartMenu() {
    const sm = byId("desk-start-menu");
    if (!sm) return;
    closeContextMenu();
    const show = sm.classList.contains("hidden");
    sm.classList.toggle("hidden", !show);
    if (show) {
      const inp = byId("sm-search");
      if (inp) { inp.value = ""; inp.focus(); }
      renderStartMenu("");
    }
  }

  /* ==================== DESKTOP ICONS (/root/Desktop) ==================== */
  function defaultIconCoords(idx) {
    const cellW = 98;
    const cellH = 98;
    const rows = Math.max(3, Math.floor((window.innerHeight - 76) / cellH));
    const col = Math.floor(idx / rows);
    const row = idx % rows;
    return { x: 12 + col * cellW, y: 12 + row * cellH };
  }

  function fileIconEmoji(ent) {
    if (ent.is_shortcut && ent.shortcut && ent.shortcut.icon) return ent.shortcut.icon;
    if (ent.is_dir) return "📁";
    const ext = (ent.ext || "").toLowerCase();
    if ([".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg"].includes(ext)) return "🖼️";
    if ([".sh", ".py", ".js", ".go", ".json", ".yaml", ".yml", ".conf"].includes(ext)) return "📄";
    if ([".txt", ".md", ".log"].includes(ext)) return "📝";
    if ([".tar", ".gz", ".tgz", ".zip", ".xz"].includes(ext)) return "📦";
    if (ext === ".apk") return "🤖";
    return "📃";
  }

  async function loadDesktopIcons() {
    const box = byId("desk-icons");
    if (!box) return;
    try {
      const r = await req("/api/fs/list?path=" + encodeURIComponent("/root/Desktop"));
      desktopEntries = Array.isArray(r.entries) ? r.entries : [];
    } catch (_) {
      desktopEntries = [];
    }
    renderDesktopIcons();
  }

  function renderDesktopIcons() {
    const box = byId("desk-icons");
    if (!box) return;
    box.innerHTML = "";
    const posMap = (prefs.desktop && prefs.desktop.icons_pos) || {};
    const items = [];
    BUILTIN_APPS.filter((a) => a.pinned).forEach((a) => {
      items.push({ key: "app:" + a.id, title: a.title, icon: a.icon, type: "app", ref: a });
    });
    desktopEntries.forEach((ent) => {
      items.push({
        key: "fs:" + ent.name,
        title: ent.is_shortcut && ent.shortcut ? ent.shortcut.name : ent.name,
        icon: fileIconEmoji(ent),
        type: ent.is_shortcut ? "shortcut" : "fs",
        ref: ent,
      });
    });

    items.forEach((it, idx) => {
      const el = document.createElement("div");
      el.className = "desk-icon" + (selectedIconKey === it.key ? " selected" : "");
      el.dataset.key = it.key;
      const saved = posMap[it.key];
      const pt = saved && typeof saved.x === "number" && typeof saved.y === "number" ? saved : defaultIconCoords(idx);
      el.style.left = Math.max(4, Math.min(pt.x, window.innerWidth - 96)) + "px";
      el.style.top = Math.max(4, Math.min(pt.y, window.innerHeight - 130)) + "px";
      el.innerHTML = `<div class="ico">${escHtml(it.icon)}</div><div class="lbl">${escHtml(it.title)}</div>`;

      const openItem = () => {
        if (it.type === "app") openApp(it.ref.id);
        else if (it.type === "shortcut") openShortcut(it.ref.shortcut);
        else if (it.ref.is_dir) openApp("files", { path: it.ref.path });
        else openFileSmart(it.ref);
      };

      el.onclick = (ev) => {
        ev.stopPropagation();
        closeContextMenu();
        closeStartMenu();
        selectedIconKey = it.key;
        box.querySelectorAll(".desk-icon").forEach((n) => n.classList.toggle("selected", n.dataset.key === it.key));
      };
      el.ondblclick = (ev) => { ev.stopPropagation(); openItem(); };
      el.onpointerup = (ev) => {
        if (ev.pointerType === "touch" && !ev.defaultPrevented && el.dataset.justDragged !== "1") {
          openItem();
        }
      };
      el.oncontextmenu = (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        const menu = [{ icon: "📂", label: "Открыть", action: openItem }];
        if (it.type === "fs" && !it.ref.is_dir) {
          menu.push({ icon: "📝", label: "Открыть в Блокноте", action: () => openApp("editor", { path: it.ref.path }) });
          menu.push({ icon: "⬇️", label: "Скачать", action: () => { window.open("/api/fs/download?path=" + encodeURIComponent(it.ref.path), "_blank"); } });
        }
        if (it.type === "fs" || it.type === "shortcut") {
          menu.push({ sep: true });
          menu.push({
            icon: "✏️",
            label: "Переименовать",
            action: async () => {
              const nv = prompt("Новое имя:", it.ref.name);
              if (!nv || nv === it.ref.name) return;
              const parent = it.ref.path.replace(/\/[^/]+$/, "");
              try {
                await req("/api/fs/rename", { method: "POST", body: { from: it.ref.path, to: parent + "/" + nv } });
                loadDesktopIcons();
              } catch (e) { showToast(e.message, true); }
            },
          });
          menu.push({
            icon: "🗑️",
            label: "Удалить",
            action: async () => {
              if (!confirm("Удалить «" + it.ref.name + "»?")) return;
              try {
                await req("/api/fs/delete", { method: "POST", body: { path: it.ref.path } });
                loadDesktopIcons();
              } catch (e) { showToast(e.message, true); }
            },
          });
        }
        openContextMenu(ev.clientX, ev.clientY, menu);
      };

      // Drag icon to reposition
      el.onpointerdown = (ev) => {
        if (ev.button !== 0) return;
        const startX = ev.clientX;
        const startY = ev.clientY;
        const origL = parseFloat(el.style.left) || 0;
        const origT = parseFloat(el.style.top) || 0;
        let moved = false;
        const onMove = (me) => {
          const dx = me.clientX - startX;
          const dy = me.clientY - startY;
          if (Math.hypot(dx, dy) > 5) moved = true;
          if (!moved) return;
          el.style.left = Math.max(4, Math.min(origL + dx, window.innerWidth - 96)) + "px";
          el.style.top = Math.max(4, Math.min(origT + dy, window.innerHeight - 130)) + "px";
        };
        const onUp = () => {
          window.removeEventListener("pointermove", onMove);
          window.removeEventListener("pointerup", onUp);
          window.removeEventListener("pointercancel", onUp);
          el.dataset.justDragged = moved ? "1" : "0";
          setTimeout(() => { el.dataset.justDragged = "0"; }, 50);
          if (moved) {
            if (!prefs.desktop) prefs.desktop = {};
            if (!prefs.desktop.icons_pos) prefs.desktop.icons_pos = {};
            prefs.desktop.icons_pos[it.key] = { x: Math.round(parseFloat(el.style.left)), y: Math.round(parseFloat(el.style.top)) };
            saveDesktopPrefs({ desktop: { icons_pos: prefs.desktop.icons_pos } });
          }
        };
        window.addEventListener("pointermove", onMove);
        window.addEventListener("pointerup", onUp);
        window.addEventListener("pointercancel", onUp);
      };

      box.appendChild(el);
    });
  }

  function openShortcut(sc) {
    if (!sc) return;
    if (sc.target_type === "app") openApp(sc.target);
    else if (sc.target_type === "url") {
      if (/^https?:\/\//i.test(String(sc.target || "").trim())) {
        window.open(String(sc.target).trim(), "_blank", "noopener");
      } else {
        showToast("Небезопасный URL ярлыка", true);
      }
    } else if (sc.target_type === "path") openApp("files", { path: sc.target });
  }

  function openFileSmart(ent) {
    const ext = (ent.ext || "").toLowerCase();
    if ([".png", ".jpg", ".jpeg", ".webp", ".gif"].includes(ext)) {
      window.open("/api/fs/download?inline=1&path=" + encodeURIComponent(ent.path), "_blank");
    } else {
      openApp("editor", { path: ent.path });
    }
  }

  /* ==================== WINDOW MANAGER ==================== */
  function focusWindow(winId) {
    windows.forEach((w, id) => {
      const act = id === winId;
      w.el.classList.toggle("focused", act);
      if (w.pill) w.pill.classList.toggle("active", act && !w.minimized);
    });
    const w = windows.get(winId);
    if (w) {
      w.minimized = false;
      w.el.classList.remove("minimized");
      w.el.style.zIndex = String(++zTop);
      if (w.pill) w.pill.classList.add("active");
    }
  }

  function focusTopVisibleWindow() {
    let bestId = null;
    let bestZ = -1;
    windows.forEach((win, id) => {
      if (win.minimized) return;
      const z = Number(win.el.style.zIndex || 0);
      if (z > bestZ) { bestZ = z; bestId = id; }
    });
    if (bestId) focusWindow(bestId);
  }

  function minimizeWindow(winId) {
    const w = windows.get(winId);
    if (!w) return;
    w.minimized = true;
    w.el.classList.add("minimized");
    w.el.classList.remove("focused");
    if (w.pill) w.pill.classList.remove("active");
    focusTopVisibleWindow();
  }

  function toggleMaximizeWindow(winId) {
    const w = windows.get(winId);
    if (!w) return;
    w.maximized = !w.maximized;
    w.el.classList.toggle("maximized", w.maximized);
    focusWindow(winId);
  }

  function returnTabHome(tabId) {
    const sec = byId("tab-" + tabId);
    const home = document.querySelector("#app-view > main.content");
    if (sec && home && sec.parentElement !== home) {
      home.appendChild(sec);
    }
  }

  function closeWindow(winId) {
    const w = windows.get(winId);
    if (!w) return;
    if (typeof w.canClose === "function" && !w.canClose()) return;
    if (typeof w.onClose === "function") {
      try { w.onClose(); } catch (_) {}
    }
    if (w.reparentTab) returnTabHome(w.reparentTab);
    w.el.remove();
    if (w.pill) w.pill.remove();
    windows.delete(winId);
    focusTopVisibleWindow();
  }

  function createWindow(opts) {
    const winId = opts.id;
    if (windows.has(winId)) {
      const existing = windows.get(winId);
      focusWindow(winId);
      if (typeof opts.onReuse === "function") opts.onReuse(existing);
      return existing;
    }

    const offset = (windows.size % 6) * 26;
    const vw = window.innerWidth;
    const vh = window.innerHeight - 44;
    const wWidth = Math.min(opts.width || 900, vw - 24);
    const wHeight = Math.min(opts.height || 580, vh - 24);
    const left = Math.max(8, Math.round((vw - wWidth) / 2) + offset - 40);
    const top = Math.max(8, Math.round((vh - wHeight) / 2) + offset - 20);

    const el = document.createElement("div");
    el.className = "desk-win";
    el.style.left = left + "px";
    el.style.top = top + "px";
    el.style.width = wWidth + "px";
    el.style.height = wHeight + "px";
    el.style.zIndex = String(++zTop);

    el.innerHTML = `
      <div class="win-bar">
        <div class="win-title"><span>${escHtml(opts.icon || "🗔")}</span><span>${escHtml(opts.title)}</span></div>
        <div class="win-ctrls">
          <button type="button" class="win-btn min" title="Свернуть">—</button>
          <button type="button" class="win-btn max" title="Развернуть">□</button>
          <button type="button" class="win-btn close" title="Закрыть">×</button>
        </div>
      </div>
      <div class="win-body"></div>
      <div class="win-resize"></div>
    `;

    const body = el.querySelector(".win-body");
    const bar = el.querySelector(".win-bar");
    const rz = el.querySelector(".win-resize");

    const pill = document.createElement("button");
    pill.type = "button";
    pill.className = "task-pill active";
    pill.innerHTML = `<span>${escHtml(opts.icon || "🗔")}</span><span>${escHtml(opts.title)}</span>`;
    pill.onclick = () => {
      const cur = windows.get(winId);
      if (!cur) return;
      if (!cur.minimized && cur.el.classList.contains("focused")) minimizeWindow(winId);
      else focusWindow(winId);
    };
    const tasksBar = byId("desk-tasks");
    if (tasksBar) tasksBar.appendChild(pill);

    const winObj = { id: winId, el, body, pill, minimized: false, maximized: false, reparentTab: opts.reparentTab || null, onClose: opts.onClose || null, canClose: opts.canClose || null };
    windows.set(winId, winObj);

    el.onpointerdown = () => { if (!el.classList.contains("focused")) focusWindow(winId); };
    el.querySelector(".win-btn.min").onclick = (e) => { e.stopPropagation(); minimizeWindow(winId); };
    el.querySelector(".win-btn.max").onclick = (e) => { e.stopPropagation(); toggleMaximizeWindow(winId); };
    el.querySelector(".win-btn.close").onclick = (e) => { e.stopPropagation(); closeWindow(winId); };
    bar.ondblclick = () => toggleMaximizeWindow(winId);

    // Drag window
    bar.onpointerdown = (ev) => {
      ev.stopPropagation();
      if (ev.target.closest(".win-btn") || winObj.maximized) return;
      focusWindow(winId);
      const sx = ev.clientX;
      const sy = ev.clientY;
      const ol = parseFloat(el.style.left) || 0;
      const ot = parseFloat(el.style.top) || 0;
      const onMove = (me) => {
        el.style.left = Math.max(0, Math.min(ol + me.clientX - sx, window.innerWidth - 120)) + "px";
        el.style.top = Math.max(0, Math.min(ot + me.clientY - sy, window.innerHeight - 80)) + "px";
      };
      const onUp = () => {
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        window.removeEventListener("pointercancel", onUp);
      };
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onUp);
      window.addEventListener("pointercancel", onUp);
    };

    // Resize window
    rz.onpointerdown = (ev) => {
      ev.stopPropagation();
      focusWindow(winId);
      if (winObj.maximized) return;
      const sx = ev.clientX;
      const sy = ev.clientY;
      const ow = el.offsetWidth;
      const oh = el.offsetHeight;
      const maxW = Math.max(320, window.innerWidth - el.offsetLeft - 8);
      const maxH = Math.max(220, window.innerHeight - el.offsetTop - 52);
      const onMove = (me) => {
        el.style.width = Math.max(320, Math.min(ow + me.clientX - sx, maxW)) + "px";
        el.style.height = Math.max(220, Math.min(oh + me.clientY - sy, maxH)) + "px";
      };
      const onUp = () => {
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        window.removeEventListener("pointercancel", onUp);
      };
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onUp);
      window.addEventListener("pointercancel", onUp);
    };

    byId("desk-windows").appendChild(el);
    focusWindow(winId);
    if (typeof opts.onInit === "function") opts.onInit(winObj);
    return winObj;
  }

  /* ==================== OPEN APPS ==================== */
  function openApp(appId, opts) {
    const app = BUILTIN_APPS.find((a) => a.id === appId);
    if (!app) return;
    if (!desktopActive) {
      if (app.kind === "tab" && typeof window.switchTab === "function") window.switchTab(app.tab);
      return;
    }
    if (app.kind === "tab") {
      const w = createWindow({
        id: "tab:" + app.tab,
        title: app.title,
        icon: app.icon,
        width: app.tab === "net" || app.tab === "vpn" || app.tab === "sec" ? 1040 : 940,
        height: 620,
        reparentTab: app.tab,
      });
      const sec = byId("tab-" + app.tab);
      if (sec && sec.parentElement !== w.body) w.body.appendChild(sec);
      if (typeof window.switchTab === "function") window.switchTab(app.tab);
      return;
    }
    if (appId === "files") openFileManager(opts && opts.path);
    if (appId === "editor") openTextEditor(opts && opts.path);
    if (appId === "terminal") openTerminal();
    if (appId === "tasks") openTaskManager();
    if (appId === "settings") openDesktopSettings();
  }

  /* ==================== APP 1: FILE MANAGER ==================== */
  function openFileManager(startPath) {
    if (windows.has("files")) {
      const existing = windows.get("files");
      focusWindow("files");
      if (startPath && typeof existing.fmLoadDir === "function") existing.fmLoadDir(startPath);
      return;
    }
    let curPath = startPath || "/root/Desktop";
    let selEntry = null;
    const w = createWindow({
      id: "files",
      title: "Проводник",
      icon: "📁",
      width: 900,
      height: 560,
    });
    w.body.innerHTML = `
      <div class="fm-wrap">
        <div class="fm-side">
          <div class="fm-side-title">Места</div>
          <button class="fm-place" data-dir="/root/Desktop">🖥 Рабочий стол</button>
          <button class="fm-place" data-dir="/root">🏠 /root</button>
          <button class="fm-place" data-dir="/etc/r28s">⚙️ /etc/r28s</button>
          <button class="fm-place" data-dir="/var/log/r28s">📜 Логи</button>
          <button class="fm-place" data-dir="/var/lib/r28s">💾 Данные</button>
          <button class="fm-place" data-dir="/mnt/usb">🔌 USB (/mnt/usb)</button>
          <button class="fm-place" data-dir="/">🖴 Корень (/)</button>
          <div class="fm-side-title">USB-накопители</div>
          <div id="fm-usb-list" class="small muted">Загрузка...</div>
        </div>
        <div class="fm-main">
          <div class="fm-bar">
            <button class="btn sm" id="fm-up">⬆</button>
            <button class="btn sm" id="fm-ref">↻</button>
            <input class="fm-path" id="fm-path-in" value="${escHtml(curPath)}" />
            <button class="btn sm primary" id="fm-go">→</button>
            <button class="btn sm" id="fm-mkdir">+ Папка</button>
            <button class="btn sm" id="fm-mkfile">+ Файл</button>
            <button class="btn sm" id="fm-shortcut">+ Ярлык</button>
            <label class="btn sm" style="margin:0;cursor:pointer">⬆ Загрузить<input type="file" id="fm-upload" style="display:none" /></label>
            <button class="btn sm hidden" id="fm-paste">Вставить</button>
          </div>
          <div id="fm-op-prog" class="op-panel compact hidden" style="margin:6px 10px 0"></div>
          <div class="fm-table-wrap">
            <table class="tbl compact">
              <thead><tr><th>Имя</th><th>Размер</th><th>Изменён</th><th>Права</th><th style="width:150px">Действия</th></tr></thead>
              <tbody id="fm-tbody"></tbody>
            </table>
          </div>
          <div class="fm-status"><span id="fm-stat-l">—</span><span id="fm-stat-r">—</span></div>
        </div>
      </div>
    `;

    const q = (s) => w.body.querySelector(s);

    async function loadUSB() {
      const box = q("#fm-usb-list");
      if (!box) return;
      try {
        const data = await req("/api/fs/usb");
        const parts = [];
        const walk = (arr, isUsb) => {
          (arr || []).forEach((d) => {
            const u = isUsb || d.tran === "usb" || d.rm === true || d.rm === 1 || d.rm === "1";
            if (u && (d.type === "part" || (d.type === "disk" && (!d.children || !d.children.length) && d.fstype))) parts.push(d);
            if (d.children) walk(d.children, u);
          });
        };
        walk(data.blockdevices, false);
        if (!parts.length) { box.innerHTML = `<div class="muted small" style="padding:4px">Нет USB-дисков</div>`; return; }
        box.innerHTML = "";
        parts.forEach((p) => {
          const item = document.createElement("div");
          item.className = "fm-usb-item";
          const sz = window.fmtBytes ? window.fmtBytes(Number(p.size || 0)) : (p.size || "");
          item.innerHTML = `<div><strong>/dev/${escHtml(p.name)}</strong> (${escHtml(sz)})</div><div class="muted">${escHtml(p.label || p.fstype || "disk")} ${p.mountpoint ? "→ " + escHtml(p.mountpoint) : ""}</div>`;
          const row = document.createElement("div");
          row.className = "row gap";
          row.style.marginTop = "4px";
          if (p.mountpoint) {
            const bOpen = document.createElement("button");
            bOpen.className = "btn sm primary"; bOpen.textContent = "Открыть";
            bOpen.onclick = () => loadDir(p.mountpoint);
            const bUm = document.createElement("button");
            bUm.className = "btn sm danger"; bUm.textContent = "Откл.";
            bUm.onclick = async () => {
              try {
                if (window.R28SProgress) {
                  await window.R28SProgress.run(
                    q("#fm-op-prog"),
                    `Отмонтирование /dev/${p.name}...`,
                    () => req("/api/fs/usb", { method: "POST", body: { action: "umount", dev: p.name } }),
                    { btn: bUm, okText: `Отмонтирован /dev/${p.name}` }
                  );
                } else {
                  await req("/api/fs/usb", { method: "POST", body: { action: "umount", dev: p.name } });
                }
                showToast("Отмонтирован " + p.name);
                loadUSB();
              } catch (e) { showToast(e.message, true); }
            };
            row.append(bOpen, bUm);
          } else {
            const bM = document.createElement("button");
            bM.className = "btn sm primary"; bM.textContent = "Монтировать";
            bM.onclick = async () => {
              try {
                const r = window.R28SProgress
                  ? await window.R28SProgress.run(
                      q("#fm-op-prog"),
                      `Монтирование /dev/${p.name}...`,
                      () => req("/api/fs/usb", { method: "POST", body: { action: "mount", dev: p.name } }),
                      { btn: bM, okText: (res) => `Смонтирован в ${res.mountpoint}` }
                    )
                  : await req("/api/fs/usb", { method: "POST", body: { action: "mount", dev: p.name } });
                showToast("Смонтирован в " + r.mountpoint);
                loadUSB();
                loadDir(r.mountpoint);
              } catch (e) { showToast(e.message, true); }
            };
            row.append(bM);
          }
          item.appendChild(row);
          box.appendChild(item);
        });
      } catch (e) {
        box.textContent = e.message;
      }
    }

    async function loadDir(p) {
      curPath = p || "/";
      q("#fm-path-in").value = curPath;
      w.body.querySelectorAll(".fm-place").forEach((b) => b.classList.toggle("active", b.dataset.dir === curPath));
      q("#fm-paste").classList.toggle("hidden", !fmClipboard);
      try {
        const r = await req("/api/fs/list?path=" + encodeURIComponent(curPath));
        curPath = r.path;
        q("#fm-path-in").value = curPath;
        const tb = q("#fm-tbody");
        tb.innerHTML = "";
        const entries = r.entries || [];
        q("#fm-stat-l").textContent = `Элементов: ${entries.length}`;
        q("#fm-stat-r").textContent = curPath;
        entries.forEach((ent) => {
          const tr = document.createElement("tr");
          tr.className = "fm-row" + (selEntry && selEntry.path === ent.path ? " selected" : "");
          const sz = ent.is_dir ? "—" : (window.fmtBytes ? window.fmtBytes(ent.size) : ent.size);
          const dt = (ent.mod_time || "").replace("T", " ").slice(0, 16);
          tr.innerHTML = `<td>${escHtml(fileIconEmoji(ent))} <strong>${escHtml(ent.name)}</strong></td><td>${escHtml(sz)}</td><td class="muted">${escHtml(dt)}</td><td class="muted"><code>${escHtml(ent.mode || "")}</code></td><td class="fm-acts"></td>`;
          tr.onclick = () => { selEntry = ent; tb.querySelectorAll(".fm-row").forEach((x) => x.classList.remove("selected")); tr.classList.add("selected"); };
          tr.ondblclick = () => {
            if (ent.is_shortcut) openShortcut(ent.shortcut);
            else if (ent.is_dir) loadDir(ent.path);
            else openFileSmart(ent);
          };
          const acts = tr.querySelector(".fm-acts");
          const mkBtn = (txt, title, cls, fn) => {
            const b = document.createElement("button");
            b.type = "button"; b.className = "btn sm " + (cls || ""); b.textContent = txt; b.title = title;
            b.onclick = (e) => { e.stopPropagation(); fn(); };
            acts.appendChild(b);
          };
          if (ent.is_dir) {
            mkBtn("📂", "Открыть", "", () => loadDir(ent.path));
          } else {
            mkBtn("✎", "Редактировать", "", () => openApp("editor", { path: ent.path }));
            mkBtn("⬇", "Скачать", "", () => window.open("/api/fs/download?path=" + encodeURIComponent(ent.path), "_blank"));
          }
          mkBtn("Ab", "Переименовать", "", async () => {
            const nv = prompt("Новое имя:", ent.name);
            if (!nv || nv === ent.name) return;
            const parent = ent.path.replace(/\/[^/]+$/, "");
            try {
              await req("/api/fs/rename", { method: "POST", body: { from: ent.path, to: parent + "/" + nv.trim() } });
              loadDir(curPath);
              if (curPath === "/root/Desktop") loadDesktopIcons();
            } catch (e) { showToast(e.message, true); }
          });
          mkBtn("⧉", "Копировать", "", () => { fmClipboard = { mode: "copy", path: ent.path }; q("#fm-paste").classList.remove("hidden"); showToast("Скопировано: " + ent.name); });
          mkBtn("×", "Удалить", "danger", async () => {
            if (!confirm("Удалить «" + ent.name + "»?")) return;
            try {
              await req("/api/fs/delete", { method: "POST", body: { path: ent.path } });
              loadDir(curPath);
              if (curPath === "/root/Desktop") loadDesktopIcons();
            } catch (e) { showToast(e.message, true); }
          });
          tb.appendChild(tr);
        });
      } catch (e) {
        showToast(e.message, true);
      }
    }

    w.body.querySelectorAll(".fm-place").forEach((b) => { b.onclick = () => loadDir(b.dataset.dir); });
    q("#fm-up").onclick = () => {
      if (curPath === "/") return;
      const parent = curPath.replace(/\/[^/]+$/, "") || "/";
      loadDir(parent);
    };
    q("#fm-ref").onclick = () => { loadDir(curPath); loadUSB(); };
    q("#fm-go").onclick = () => loadDir(q("#fm-path-in").value.trim());
    q("#fm-path-in").onkeydown = (e) => { if (e.key === "Enter") loadDir(q("#fm-path-in").value.trim()); };
    q("#fm-mkdir").onclick = async () => {
      const name = prompt("Имя новой папки:");
      if (!name) return;
      const dst = (curPath === "/" ? "" : curPath) + "/" + name.trim();
      try {
        await req("/api/fs/mkdir", { method: "POST", body: { path: dst } });
        loadDir(curPath);
        if (curPath === "/root/Desktop") loadDesktopIcons();
      } catch (e) { showToast(e.message, true); }
    };
    q("#fm-mkfile").onclick = async () => {
      const name = prompt("Имя нового файла (например note.txt):");
      if (!name) return;
      const dst = (curPath === "/" ? "" : curPath) + "/" + name.trim();
      try {
        await req("/api/fs/write", { method: "POST", body: { path: dst, content: "" } });
        loadDir(curPath);
        if (curPath === "/root/Desktop") loadDesktopIcons();
        openApp("editor", { path: dst });
      } catch (e) { showToast(e.message, true); }
    };
    q("#fm-shortcut").onclick = async () => {
      const name = prompt("Название ярлыка:");
      if (!name) return;
      const target = (prompt("Цель (URL https://..., путь /etc/... или id: dash/vpn/android/net/sec/terminal):", "https://") || "").trim();
      if (!target) return;
      const tType = /^https?:\/\//.test(target) ? "url" : (target.startsWith("/") ? "path" : "app");
      try {
        await req("/api/fs/shortcut", { method: "POST", body: { dir: curPath, name, icon: tType === "url" ? "🌐" : (tType === "path" ? "📁" : "⚡"), target_type: tType, target } });
        loadDir(curPath);
        if (curPath === "/root/Desktop") loadDesktopIcons();
      } catch (e) { showToast(e.message, true); }
    };
    q("#fm-paste").onclick = async () => {
      if (!fmClipboard) return;
      const base = fmClipboard.path.split("/").pop();
      const dst = (curPath === "/" ? "" : curPath) + "/" + base;
      if (dst === fmClipboard.path) {
        showToast("Файл уже находится в этой папке", true);
        return;
      }
      try {
        if (window.R28SProgress) {
          await window.R28SProgress.run(
            q("#fm-op-prog"),
            `Копирование ${base}...`,
            () => req("/api/fs/copy", { method: "POST", body: { from: fmClipboard.path, to: dst } }),
            { btn: q("#fm-paste"), okText: `Вставлено: ${base}` }
          );
        } else {
          await req("/api/fs/copy", { method: "POST", body: { from: fmClipboard.path, to: dst } });
        }
        showToast("Вставлено: " + base);
        loadDir(curPath);
        if (curPath === "/root/Desktop") loadDesktopIcons();
      } catch (e) { showToast(e.message, true); }
    };
    q("#fm-upload").onchange = async (e) => {
      const f = e.target.files && e.target.files[0];
      if (!f) return;
      const fd = new FormData();
      fd.append("path", curPath);
      fd.append("file", f);
      const prog = q("#fm-op-prog");
      try {
        if (window.uploadWithProgress && window.R28SProgress) {
          window.R28SProgress.start(prog, `Передача ${f.name}...`, { manual: true, pct: 0 });
          await window.uploadWithProgress("/api/fs/upload", fd, {
            onUploadProgress: (loaded, total, pct) => {
              const szTxt = window.fmtBytes ? `${window.fmtBytes(loaded)} / ${window.fmtBytes(total)}` : `${pct}%`;
              window.R28SProgress.update(prog, { text: `Передача ${f.name}: ${szTxt} (${pct}%)`, pct: Math.round(pct * 0.9) });
            },
            onUploadDone: () => {
              window.R28SProgress.update(prog, { text: `Сохранение ${f.name} на диск...`, pct: 95 });
            },
          });
          window.R28SProgress.done(prog, `Загружено: ${f.name}`);
        } else {
          showToast("Загрузка " + f.name + "...");
          await req("/api/fs/upload", { method: "POST", body: fd });
        }
        showToast("Загружено: " + f.name);
        loadDir(curPath);
        if (curPath === "/root/Desktop") loadDesktopIcons();
      } catch (err) {
        if (window.R28SProgress) window.R28SProgress.error(prog, err.message);
        showToast(err.message, true);
      }
      e.target.value = "";
    };

    w.fmLoadDir = loadDir;
    loadDir(curPath);
    loadUSB();
  }

  /* ==================== APP 2: TEXT EDITOR ==================== */
  function openTextEditor(startPath) {
    if (windows.has("editor")) {
      const existing = windows.get("editor");
      focusWindow("editor");
      if (startPath && typeof existing.edLoadFile === "function") existing.edLoadFile(startPath);
      return;
    }
    let curPath = startPath || "/root/Desktop/note.txt";
    let dirty = false;
    const w = createWindow({
      id: "editor",
      title: "Блокнот",
      icon: "📝",
      width: 760,
      height: 520,
      canClose: () => !dirty || confirm("В Блокноте есть несохранённые изменения. Закрыть без сохранения?"),
    });
    w.body.innerHTML = `
      <div class="ed-wrap">
        <div class="ed-bar">
          <input class="fm-path" id="ed-path" value="${escHtml(curPath)}" />
          <button class="btn sm" id="ed-open">Открыть</button>
          <button class="btn sm primary" id="ed-save">Сохранить</button>
          <span class="badge" id="ed-dirty">OK</span>
        </div>
        <textarea class="ed-area" id="ed-area" spellcheck="false"></textarea>
        <div class="ed-status"><span id="ed-info">Готов</span><span>Ctrl+S — сохранить</span></div>
      </div>
    `;
    const q = (s) => w.body.querySelector(s);
    const setDirty = (v) => { dirty = v; q("#ed-dirty").textContent = v ? "Изменён *" : "OK"; };

    async function loadFile(p) {
      curPath = p;
      q("#ed-path").value = p;
      try {
        const r = await req("/api/fs/read?path=" + encodeURIComponent(p));
        if (r.is_binary) {
          q("#ed-area").value = "";
          q("#ed-info").textContent = "Бинарный файл — редактирование отключено";
          return;
        }
        q("#ed-area").value = r.content || "";
        q("#ed-info").textContent = `${r.name} • ${r.size} Б`;
        setDirty(false);
      } catch (e) {
        q("#ed-info").textContent = "Новый файл: " + e.message;
      }
    }

    async function saveFile() {
      const p = q("#ed-path").value.trim();
      if (!p) return;
      try {
        const r = await req("/api/fs/write", { method: "POST", body: { path: p, content: q("#ed-area").value } });
        curPath = r.path;
        q("#ed-info").textContent = `Сохранено (${r.size} Б)`;
        setDirty(false);
        showToast("Сохранено: " + p);
        if (p.startsWith("/root/Desktop/")) loadDesktopIcons();
      } catch (e) { showToast(e.message, true); }
    }

    q("#ed-open").onclick = () => loadFile(q("#ed-path").value.trim());
    q("#ed-save").onclick = saveFile;
    q("#ed-area").oninput = () => setDirty(true);
    q("#ed-area").onkeydown = (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        saveFile();
      }
    };
    w.edLoadFile = loadFile;
    if (startPath) loadFile(startPath);
  }

  /* ==================== APP 3: WEB TERMINAL (PTY + SSE) ==================== */
  function ansiToHtml(text) {
    const colors = {
      30: "#555", 31: "#f87171", 32: "#4ade80", 33: "#facc15",
      34: "#60a5fa", 35: "#c084fc", 36: "#22d3ee", 37: "#e5e7eb",
      90: "#94a3b8", 91: "#fca5a5", 92: "#86efac", 93: "#fde047",
      94: "#93c5fd", 95: "#d8b4fe", 96: "#67e8f9", 97: "#fff",
    };
    // Strip OSC sequences and normalize CR/BS on current line
    let cleaned = text
      .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "")
      .replace(/\x1b\[[0-9;?]*[A-Za-z]/g, (seq) => (seq.endsWith("m") ? seq : ""));
    const lines = cleaned.split("\n").map((line) => {
      let buf = "";
      for (let i = 0; i < line.length; i++) {
        const ch = line[i];
        if (ch === "\r") buf = "";
        else if (ch === "\x08") buf = buf.slice(0, -1);
        else buf += ch;
      }
      return buf;
    });
    const parts = escHtml(lines.join("\n")).split(/(\x1b\[[0-9;]*m)/);
    let open = false;
    let out = "";
    for (const p of parts) {
      if (p.startsWith("\x1b[")) {
        const codes = p.slice(2, -1).split(";").map(Number);
        if (open) { out += "</span>"; open = false; }
        if (codes.includes(38) || codes.includes(48)) continue;
        const c = codes.find((x) => colors[x]);
        if (c) { out += `<span style="color:${colors[c]}">`; open = true; }
      } else {
        out += p;
      }
    }
    if (open) out += "</span>";
    return out;
  }

  function openTerminal() {
    if (windows.has("terminal")) {
      focusWindow("terminal");
      return;
    }
    let sessId = null;
    let es = null;
    let ro = null;
    let resizeTimer = null;
    let rawBuf = "";
    const utf8Dec = new TextDecoder("utf-8", { fatal: false });

    const w = createWindow({
      id: "terminal",
      title: "Терминал (SSH/PTY)",
      icon: "💻",
      width: 820,
      height: 500,
      onClose: () => {
        if (resizeTimer) { clearTimeout(resizeTimer); resizeTimer = null; }
        if (ro) { ro.disconnect(); ro = null; }
        if (es) { es.close(); es = null; }
        if (sessId) req("/api/term/close", { method: "POST", body: { id: sessId } }).catch(() => {});
      },
    });
    w.body.innerHTML = `
      <div class="term-wrap">
        <div class="term-quick">
          <button class="btn sm" data-cmd="ip a\n">ip a</button>
          <button class="btn sm" data-cmd="free -h\n">free -h</button>
          <button class="btn sm" data-cmd="rc-status -a\n">rc-status</button>
          <button class="btn sm" data-cmd="docker ps -a\n">docker ps</button>
          <button class="btn sm" data-cmd="dmesg | tail -n 30\n">dmesg</button>
          <button class="btn sm" id="tm-ctrlc">Ctrl+C</button>
          <button class="btn sm" id="tm-clr">Очистить</button>
        </div>
        <div class="term-screen" id="term-scr" tabindex="0">Подключение к терминалу...</div>
        <div class="term-input-bar">
          <input id="term-in" class="grow" placeholder="Введите команду и нажмите Enter..." />
          <button class="btn sm primary" id="term-send">Отправить</button>
        </div>
      </div>
    `;
    const scr = w.body.querySelector("#term-scr");
    const inp = w.body.querySelector("#term-in");

    const sendRaw = (data) => {
      if (!sessId) return;
      req("/api/term/input", { method: "POST", body: { id: sessId, data } }).catch(() => {});
    };

    const appendText = (chunk) => {
      rawBuf += chunk;
      if (rawBuf.length > 60000) rawBuf = rawBuf.slice(-50000);
      scr.innerHTML = ansiToHtml(rawBuf);
      scr.scrollTop = scr.scrollHeight;
    };

    w.body.querySelectorAll("[data-cmd]").forEach((b) => { b.onclick = () => sendRaw(b.dataset.cmd); });
    w.body.querySelector("#tm-ctrlc").onclick = () => sendRaw("\x03");
    w.body.querySelector("#tm-clr").onclick = () => { rawBuf = ""; scr.innerHTML = ""; };
    w.body.querySelector("#term-send").onclick = () => {
      sendRaw(inp.value + "\n");
      inp.value = "";
    };
    inp.onkeydown = (e) => {
      if (e.key === "Enter") { sendRaw(inp.value + "\n"); inp.value = ""; }
    };

    const sendResize = () => {
      if (!sessId) return;
      const cols = Math.max(20, Math.min(300, Math.floor((scr.clientWidth - 16) / 7.8)));
      const rows = Math.max(8, Math.min(100, Math.floor((scr.clientHeight - 16) / 16.5)));
      req("/api/term/resize", { method: "POST", body: { id: sessId, cols, rows } }).catch(() => {});
    };

    scr.onkeydown = (e) => {
      if (!sessId) return;
      if (e.ctrlKey && e.key.toLowerCase() === "c") {
        const sel = window.getSelection ? String(window.getSelection()) : "";
        if (sel) return;
        e.preventDefault(); sendRaw("\x03"); return;
      }
      if (e.ctrlKey && e.key.toLowerCase() === "v") return;
      if (e.ctrlKey && e.key.toLowerCase() === "d") { e.preventDefault(); sendRaw("\x04"); return; }
      if (e.ctrlKey && e.key.toLowerCase() === "l") { e.preventDefault(); sendRaw("\x0c"); return; }
      if (e.key === "Enter") { e.preventDefault(); sendRaw("\r"); }
      else if (e.key === "Backspace") { e.preventDefault(); sendRaw("\x7f"); }
      else if (e.key === "Tab") { e.preventDefault(); sendRaw("\t"); }
      else if (e.key === "Escape") { e.preventDefault(); sendRaw("\x1b"); }
      else if (e.key === "Delete") { e.preventDefault(); sendRaw("\x1b[3~"); }
      else if (e.key === "Home") { e.preventDefault(); sendRaw("\x1b[H"); }
      else if (e.key === "End") { e.preventDefault(); sendRaw("\x1b[F"); }
      else if (e.key === "PageUp") { e.preventDefault(); sendRaw("\x1b[5~"); }
      else if (e.key === "PageDown") { e.preventDefault(); sendRaw("\x1b[6~"); }
      else if (e.key === "ArrowUp") { e.preventDefault(); sendRaw("\x1b[A"); }
      else if (e.key === "ArrowDown") { e.preventDefault(); sendRaw("\x1b[B"); }
      else if (e.key === "ArrowRight") { e.preventDefault(); sendRaw("\x1b[C"); }
      else if (e.key === "ArrowLeft") { e.preventDefault(); sendRaw("\x1b[D"); }
      else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey) { e.preventDefault(); sendRaw(e.key); }
    };
    scr.onpaste = (e) => {
      const txt = e.clipboardData ? e.clipboardData.getData("text") : "";
      if (txt) { e.preventDefault(); sendRaw(txt); }
    };

    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(() => {
        if (resizeTimer) clearTimeout(resizeTimer);
        resizeTimer = setTimeout(sendResize, 120);
      });
      ro.observe(scr);
    }

    (async () => {
      try {
        const r = await req("/api/term/open", { method: "POST" });
        sessId = r.id;
        rawBuf = "";
        scr.textContent = "";
        sendResize();
        es = new EventSource("/api/term/stream?id=" + encodeURIComponent(sessId));
        es.onmessage = (ev) => {
          try {
            const bytes = Uint8Array.from(atob(ev.data), (c) => c.charCodeAt(0));
            appendText(utf8Dec.decode(bytes, { stream: true }));
          } catch (_) {}
        };
        es.onerror = () => {
          appendText("\n[Потеряно соединение с терминалом]\n");
          if (es) { es.close(); es = null; }
        };
        es.addEventListener("close", () => {
          appendText("\n[Сессия завершена]\n");
          if (es) { es.close(); es = null; }
        });
        scr.focus();
      } catch (e) {
        scr.textContent = "Ошибка запуска терминала: " + e.message;
      }
    })();
  }

  /* ==================== APP 4: TASK MANAGER ==================== */
  function openTaskManager() {
    if (windows.has("tasks")) {
      focusWindow("tasks");
      return;
    }
    let timer = null;
    const w = createWindow({
      id: "tasks",
      title: "Диспетчер задач",
      icon: "⚙️",
      width: 820,
      height: 540,
      onClose: () => { if (timer) { clearInterval(timer); timer = null; } },
    });
    w.body.innerHTML = `
      <div class="tm-wrap">
        <div class="row between wrap" style="margin:0;gap:8px">
          <div class="tm-tabs">
            <button class="btn sm primary" data-tmt="procs">Процессы</button>
            <button class="btn sm" data-tmt="svcs">Сервисы OpenRC</button>
          </div>
          <div class="row gap" style="margin:0">
            <input id="tm-filter" placeholder="Фильтр..." style="width:160px" />
            <button class="btn sm" id="tm-ref">Обновить</button>
          </div>
        </div>
        <div id="tm-op-prog" class="op-panel compact hidden" style="margin:0"></div>
        <div class="tm-pane active" id="tmt-procs">
          <div class="tbl-scroll">
            <table class="tbl compact">
              <thead><tr><th>PID</th><th>Имя</th><th>Сост.</th><th>RAM</th><th>Команда</th><th></th></tr></thead>
              <tbody id="tm-proc-tb"></tbody>
            </table>
          </div>
        </div>
        <div class="tm-pane" id="tmt-svcs">
          <div class="tbl-scroll">
            <table class="tbl compact">
              <thead><tr><th>Сервис</th><th>Состояние</th><th>Управление</th></tr></thead>
              <tbody id="tm-svc-tb"></tbody>
            </table>
          </div>
        </div>
      </div>
    `;
    const q = (s) => w.body.querySelector(s);
    let lastData = { processes: [], services: [] };

    function render() {
      const flt = (q("#tm-filter").value || "").trim().toLowerCase();
      const ptb = q("#tm-proc-tb");
      ptb.innerHTML = "";
      (lastData.processes || []).filter((p) => !flt || p.name.toLowerCase().includes(flt) || (p.cmdline || "").toLowerCase().includes(flt) || String(p.pid).includes(flt)).forEach((p) => {
        const tr = document.createElement("tr");
        const ramMb = ((p.rss_kb || 0) / 1024).toFixed(1) + " МБ";
        tr.innerHTML = `<td><code>${p.pid}</code></td><td><strong>${escHtml(p.name)}</strong></td><td>${escHtml(p.state)}</td><td>${ramMb}</td><td class="muted small">${escHtml(p.cmdline)}</td><td></td>`;
        const td = tr.lastElementChild;
        if (!p.protected) {
          const b = document.createElement("button");
          b.className = "btn sm"; b.textContent = "Стоп"; b.title = "SIGTERM";
          b.onclick = async () => {
            if (!confirm(`Завершить процесс ${p.name} (PID ${p.pid})?`)) return;
            try { await req("/api/tasks/kill", { method: "POST", body: { pid: p.pid, signal: "SIGTERM" } }); load(); }
            catch (e) { showToast(e.message, true); }
          };
          const bk = document.createElement("button");
          bk.className = "btn sm danger"; bk.textContent = "Убить"; bk.title = "SIGKILL"; bk.style.marginLeft = "4px";
          bk.onclick = async () => {
            if (!confirm(`Принудительно убить (SIGKILL) ${p.name} (PID ${p.pid})?`)) return;
            try { await req("/api/tasks/kill", { method: "POST", body: { pid: p.pid, signal: "SIGKILL" } }); load(); }
            catch (e) { showToast(e.message, true); }
          };
          td.appendChild(b);
          td.appendChild(bk);
        }
        ptb.appendChild(tr);
      });

      const stb = q("#tm-svc-tb");
      stb.innerHTML = "";
      (lastData.services || []).forEach((s) => {
        const tr = document.createElement("tr");
        const cls = s.state === "started" ? "ok" : (s.state === "crashed" ? "err" : "");
        tr.innerHTML = `<td><strong>${escHtml(s.name)}</strong></td><td><span class="badge ${cls}">${escHtml(s.state)}</span></td><td></td>`;
        const td = tr.lastElementChild;
        const wrap = document.createElement("div");
        wrap.className = "row gap"; wrap.style.margin = "0";
        ["start", "restart", "stop"].forEach((act) => {
          const b = document.createElement("button");
          b.className = "btn sm" + (act === "restart" ? " primary" : (act === "stop" ? " danger" : ""));
          b.textContent = act === "start" ? "Старт" : (act === "stop" ? "Стоп" : "Рестарт");
          b.onclick = async () => {
            try {
              if (window.R28SProgress) {
                await window.R28SProgress.run(
                  q("#tm-op-prog"),
                  `Сервис ${s.name}: ${act}...`,
                  () => req("/api/tasks/service", { method: "POST", body: { service: s.name, action: act } }),
                  { btn: b, okText: `${s.name}: ${act} — OK` }
                );
              } else {
                await req("/api/tasks/service", { method: "POST", body: { service: s.name, action: act } });
              }
              showToast(`${s.name}: ${act}`);
              load();
            } catch (e) { showToast(e.message, true); }
          };
          wrap.appendChild(b);
        });
        td.appendChild(wrap);
        stb.appendChild(tr);
      });
    }

    async function load() {
      try { lastData = await req("/api/tasks"); render(); } catch (_) {}
    }

    w.body.querySelectorAll("[data-tmt]").forEach((b) => {
      b.onclick = () => {
        w.body.querySelectorAll("[data-tmt]").forEach((x) => x.classList.toggle("primary", x === b));
        w.body.querySelectorAll(".tm-pane").forEach((p) => p.classList.toggle("active", p.id === "tmt-" + b.dataset.tmt));
      };
    });
    q("#tm-filter").oninput = render;
    q("#tm-ref").onclick = load;
    load();
    timer = setInterval(load, 4000);
  }

  /* ==================== APP 5: DESKTOP SETTINGS ==================== */
  function openDesktopSettings() {
    if (windows.has("settings")) {
      focusWindow("settings");
      return;
    }
    const w = createWindow({ id: "settings", title: "Настройки рабочего стола", icon: "🎨", width: 680, height: 540 });
    const d = prefs.desktop || {};
    w.body.innerHTML = `
      <div class="ds-wrap">
        <div class="card" style="margin:0">
          <h3>Режим оболочки и мастер первого запуска</h3>
          <div class="row wrap gap" style="margin:0">
            <button class="btn ${prefs.ui_mode === "desktop" ? "primary" : ""}" id="ds-mode-desk">🖥 Рабочий стол</button>
            <button class="btn ${prefs.ui_mode === "classic" ? "primary" : ""}" id="ds-mode-cls">📋 Классическая панель</button>
            <button class="btn" id="ds-open-wiz">✨ Мастер настройки</button>
          </div>
        </div>
        <div class="card" style="margin:0">
          <h3>Обои</h3>
          <div class="wp-grid" id="ds-wp-grid">
            ${WALLPAPERS.map((wp) => `<button type="button" class="wp-tile wp-${wp.id} ${d.wallpaper === wp.id ? "active" : ""}" data-wp="${wp.id}">${escHtml(wp.name)}</button>`).join("")}
          </div>
          <div class="row wrap gap">
            <label class="btn sm" style="margin:0;cursor:pointer">Загрузить свои обои (PNG/JPG/WEBP)<input type="file" id="ds-wp-up" accept="image/png,image/jpeg,image/webp" style="display:none" /></label>
          </div>
          <div id="ds-wp-prog" class="op-panel compact hidden"></div>
        </div>
        <div class="card" style="margin:0">
          <h3>Оформление и часовой пояс</h3>
          <div class="grid-3">
            <label>Цвет акцента <input type="color" id="ds-accent" value="${escHtml(d.accent || "#4f8cff")}" style="height:36px;padding:2px" /></label>
            <label>Размер значков
              <select id="ds-icosz">
                <option value="sm" ${d.icon_size === "sm" ? "selected" : ""}>Маленькие</option>
                <option value="md" ${(d.icon_size || "md") === "md" ? "selected" : ""}>Средние</option>
                <option value="lg" ${d.icon_size === "lg" ? "selected" : ""}>Крупные</option>
              </select>
            </label>
            <label>Часовой пояс
              <select id="ds-tz">${TIMEZONES.map((tz) => `<option value="${tz}" ${prefs.timezone === tz ? "selected" : ""}>${tz}</option>`).join("")}</select>
            </label>
          </div>
          <button class="btn primary" id="ds-save">Сохранить оформление</button>
        </div>
      </div>
    `;
    const q = (s) => w.body.querySelector(s);
    q("#ds-mode-desk").onclick = () => setUIMode("desktop", true);
    q("#ds-mode-cls").onclick = () => setUIMode("classic", true);
    q("#ds-open-wiz").onclick = () => openSetupWizard();
    w.body.querySelectorAll("[data-wp]").forEach((b) => {
      b.onclick = async () => {
        w.body.querySelectorAll("[data-wp]").forEach((x) => x.classList.toggle("active", x === b));
        await saveDesktopPrefs({ desktop: { wallpaper: b.dataset.wp } });
      };
    });
    q("#ds-wp-up").onchange = async (e) => {
      const f = e.target.files && e.target.files[0];
      if (!f) return;
      const fd = new FormData();
      fd.append("wallpaper", f);
      const prog = q("#ds-wp-prog");
      try {
        let r;
        if (window.uploadWithProgress && window.R28SProgress) {
          window.R28SProgress.start(prog, `Загрузка обоев ${f.name}...`, { manual: true, pct: 0 });
          r = await window.uploadWithProgress("/api/desktop/wallpaper", fd, {
            onUploadProgress: (loaded, total, pct) => {
              const szTxt = window.fmtBytes ? `${window.fmtBytes(loaded)} / ${window.fmtBytes(total)}` : `${pct}%`;
              window.R28SProgress.update(prog, { text: `Загрузка ${f.name}: ${szTxt} (${pct}%)`, pct: Math.round(pct * 0.9) });
            },
            onUploadDone: () => {
              window.R28SProgress.update(prog, { text: "Применение обоев...", pct: 95 });
            },
          });
          window.R28SProgress.done(prog, "Обои обновлены");
        } else {
          r = await req("/api/desktop/wallpaper", { method: "POST", body: fd });
        }
        prefs.desktop = r.desktop;
        applyDesktopTheme();
        showToast("Обои обновлены");
      } catch (err) {
        if (window.R28SProgress) window.R28SProgress.error(prog, err.message);
        showToast(err.message, true);
      }
      e.target.value = "";
    };
    q("#ds-save").onclick = async () => {
      await saveDesktopPrefs({
        timezone: q("#ds-tz").value,
        desktop: { accent: q("#ds-accent").value, icon_size: q("#ds-icosz").value },
      });
      showToast("Настройки сохранены");
    };
  }

  /* ==================== FIRST-RUN SETUP WIZARD ==================== */
  function setWizardError(msg) {
    const ov = byId("setup-wizard-modal");
    if (ov) ov.querySelectorAll(".wiz-invalid").forEach((n) => n.classList.remove("wiz-invalid"));
    const box = byId("wiz-error");
    if (!box) return;
    if (msg) {
      box.textContent = msg;
      box.classList.remove("hidden");
    } else {
      box.textContent = "";
      box.classList.add("hidden");
    }
  }

  function markWizInvalid(id, msg) {
    setWizardError(msg);
    const el = byId(id);
    if (el) {
      el.classList.add("wiz-invalid");
      if (typeof el.focus === "function") el.focus();
    }
    return false;
  }

  function validateWizardStep(step) {
    setWizardError("");
    if (step === 2) {
      const hn = (byId("wiz-hostname").value || "").trim();
      if (!/^[A-Za-z0-9][A-Za-z0-9-]{0,62}$/.test(hn)) {
        return markWizInvalid("wiz-hostname", "Некорректное имя хоста (только латиница, цифры и дефис, 1–63 символа).");
      }
      const ip = (byId("wiz-lan-ip").value || "").trim();
      const ipParts = ip.split(".");
      const ipOk = ipParts.length === 4 && ipParts.every((p) => /^\d{1,3}$/.test(p) && Number(p) >= 0 && Number(p) <= 255);
      if (!ipOk) {
        return markWizInvalid("wiz-lan-ip", "Некорректный IP-адрес LAN (пример: 192.168.10.1).");
      }
      if (byId("wiz-wifi-en").checked) {
        const ssid = (byId("wiz-wifi-ssid").value || "").trim();
        if (!ssid || ssid.length > 32) {
          return markWizInvalid("wiz-wifi-ssid", "Укажите имя сети Wi-Fi (SSID, от 1 до 32 символов).");
        }
      }
      const wp = byId("wiz-wifi-pass").value || "";
      if (wp && (wp.length < 8 || wp.length > 63)) {
        return markWizInvalid("wiz-wifi-pass", "Пароль Wi-Fi должен быть от 8 до 63 символов (или оставьте поле пустым).");
      }
    }
    if (step === 3) {
      const np = byId("wiz-new-pass").value || "";
      if (np && np.length < 6) {
        return markWizInvalid("wiz-new-pass", "Новый пароль веб-панели должен быть не короче 6 символов (или оставьте поле пустым).");
      }
    }
    return true;
  }

  function setWizardBusy(busy, skip) {
    wizBusy = busy;
    ["wiz-skip", "wiz-prev", "wiz-next", "wiz-finish", "wiz-close"].forEach((id) => {
      const el = byId(id);
      if (el) el.disabled = busy;
    });
    const fin = byId("wiz-finish");
    if (fin) fin.textContent = busy && !skip ? "Применение..." : "Применить и начать";
    const sk = byId("wiz-skip");
    if (sk) sk.textContent = busy && skip ? "Сохранение..." : "Пропустить";
  }

  function renderWizardStep() {
    const ov = byId("setup-wizard-modal");
    if (!ov) return;
    ov.querySelectorAll(".wiz-step-dot").forEach((d) => {
      const n = Number(d.dataset.step);
      d.classList.toggle("active", n === wizStep);
      d.classList.toggle("done", n < wizStep);
    });
    ov.querySelectorAll(".wiz-pane").forEach((p) => {
      p.classList.toggle("active", Number(p.dataset.step) === wizStep);
    });
    byId("wiz-prev").classList.toggle("hidden", wizStep <= 1);
    byId("wiz-next").classList.toggle("hidden", wizStep >= 4);
    byId("wiz-finish").classList.toggle("hidden", wizStep < 4);
    if (wizStep === 4) {
      const langLbl = (window.R28S_LANGS || []).find((l) => l.code === byId("wiz-lang").value)?.label || byId("wiz-lang").value;
      byId("wiz-summary").innerHTML = `
        <div class="kv-grid">
          <div><span class="muted">Язык:</span> <strong>${escHtml(langLbl)}</strong></div>
          <div><span class="muted">Оболочка:</span> <strong>${wizShell === "desktop" ? "Рабочий стол" : "Классическая панель"}</strong></div>
          <div><span class="muted">Имя хоста:</span> <strong>${escHtml(byId("wiz-hostname").value || "nanocore-router")}</strong></div>
          <div><span class="muted">Часовой пояс:</span> <strong>${escHtml(byId("wiz-tz").value)}</strong></div>
          <div><span class="muted">Wi-Fi:</span> <strong>${byId("wiz-wifi-en").checked ? escHtml(byId("wiz-wifi-ssid").value || "NanoCore-Router") : "выкл."}</strong></div>
          <div><span class="muted">Защита:</span> <strong>IPS: ${byId("wiz-ids").checked ? "вкл" : "выкл"}, AdBlock: ${byId("wiz-adblock").checked ? "вкл" : "выкл"}</strong></div>
        </div>
      `;
    }
  }

  function openSetupWizard() {
    const ov = byId("setup-wizard-modal");
    if (!ov) return;
    wizStep = 1;
    wizShell = prefs.ui_mode || "desktop";
    const langSel = byId("wiz-lang");
    if (langSel && window.R28S_LANGS) {
      langSel.innerHTML = window.R28S_LANGS.map((l) => `<option value="${l.code}">${escHtml(l.label)}</option>`).join("");
      langSel.value = prefs.language || window.getLang();
    }
    const tzSel = byId("wiz-tz");
    if (tzSel) {
      tzSel.innerHTML = TIMEZONES.map((tz) => `<option value="${tz}">${tz}</option>`).join("");
      tzSel.value = prefs.timezone || "Europe/Moscow";
    }
    byId("wiz-hostname").value = prefs.hostname || "nanocore-router";
    byId("wiz-wan-mode").value = prefs.wan_mode || "dhcp";
    const sw = byId("wiz-wan-static-wrap");
    const pw = byId("wiz-wan-pppoe-wrap");
    const syncWanExtra = () => {
      const m = byId("wiz-wan-mode").value;
      if (sw) sw.classList.toggle("hidden", m !== "static");
      if (pw) pw.classList.toggle("hidden", m !== "pppoe");
    };
    byId("wiz-wan-mode").onchange = syncWanExtra;
    syncWanExtra();
    byId("wiz-lan-ip").value = prefs.lan_ip || "192.168.10.1";
    const lanWarn = byId("wiz-lan-warn");
    const initLan = prefs.lan_ip || "192.168.10.1";
    byId("wiz-lan-ip").oninput = () => {
      if (lanWarn) lanWarn.classList.toggle("hidden", byId("wiz-lan-ip").value.trim() === initLan);
    };
    if (lanWarn) lanWarn.classList.add("hidden");
    byId("wiz-wifi-en").checked = prefs.wifi_enabled !== false;
    byId("wiz-wifi-ssid").value = prefs.wifi_ssid || "NanoCore-Router";
    byId("wiz-wifi-pass").value = "";
    byId("wiz-wifi-band").value = prefs.wifi_band || "2.4g";
    byId("wiz-ids").checked = prefs.ids_enabled !== false;
    byId("wiz-adblock").checked = !!prefs.adblock_enabled;
    byId("wiz-new-pass").value = "";
    ov.querySelectorAll(".shell-choice").forEach((c) => c.classList.toggle("selected", c.dataset.shell === wizShell));
    ov.classList.remove("hidden");
    setWizardError("");
    setWizardBusy(false, false);
    renderWizardStep();
  }

  function closeSetupWizard() {
    const ov = byId("setup-wizard-modal");
    if (ov) ov.classList.add("hidden");
    setWizardError("");
  }

  async function submitWizard(skip) {
    if (wizBusy) return;
    if (!skip) {
      if (!validateWizardStep(2)) {
        wizStep = 2;
        renderWizardStep();
        validateWizardStep(2);
        return;
      }
      if (!validateWizardStep(3)) {
        wizStep = 3;
        renderWizardStep();
        validateWizardStep(3);
        return;
      }
    }

    const langVal = (byId("wiz-lang") && byId("wiz-lang").value) || prefs.language || "ru";
    const modeVal = wizShell === "classic" ? "classic" : "desktop";
    const body = {
      skip: !!skip,
      language: langVal,
      ui_mode: modeVal,
    };
    if (!skip) {
      body.hostname = (byId("wiz-hostname").value || "").trim();
      body.timezone = (byId("wiz-tz").value || "Europe/Moscow");
      body.wan_mode = (byId("wiz-wan-mode").value || "dhcp");
      if (body.wan_mode === "static") {
        if (byId("wiz-wan-ip") && byId("wiz-wan-ip").value.trim()) body.wan_ip = byId("wiz-wan-ip").value.trim();
        if (byId("wiz-wan-gw") && byId("wiz-wan-gw").value.trim()) body.wan_gw = byId("wiz-wan-gw").value.trim();
      } else if (body.wan_mode === "pppoe") {
        if (byId("wiz-pppoe-user") && byId("wiz-pppoe-user").value.trim()) body.pppoe_user = byId("wiz-pppoe-user").value.trim();
        if (byId("wiz-pppoe-pass") && byId("wiz-pppoe-pass").value) body.pppoe_pass = byId("wiz-pppoe-pass").value;
      }
      body.lan_ip = (byId("wiz-lan-ip").value || "").trim();
      body.wifi_enabled = !!byId("wiz-wifi-en").checked;
      body.wifi_ssid = (byId("wiz-wifi-ssid").value || "").trim();
      if (byId("wiz-wifi-pass").value) body.wifi_pass = byId("wiz-wifi-pass").value;
      body.wifi_band = (byId("wiz-wifi-band").value || "2.4g");
      body.ids_enabled = !!byId("wiz-ids").checked;
      body.adblock_enabled = !!byId("wiz-adblock").checked;
      if (byId("wiz-new-pass").value) body.new_password = byId("wiz-new-pass").value;
    }

    setWizardError("");
    setWizardBusy(true, !!skip);
    if (window.R28SProgress) {
      window.R28SProgress.start("wiz-prog", skip ? "Сохранение настроек..." : "Сохранение и применение параметров роутера...");
    }
    try {
      const r = await req("/api/setup/complete", { method: "POST", body });
      if (window.R28SProgress) window.R28SProgress.done("wiz-prog", "Настройки сохранены", 2000);
      prefs.setup_completed = true;
      prefs.ui_mode = (r && r.ui_mode) || modeVal;
      prefs.language = (r && r.language) || langVal;
      if (!skip) {
        prefs.hostname = body.hostname;
        prefs.timezone = body.timezone;
        prefs.wan_mode = body.wan_mode;
        prefs.lan_ip = body.lan_ip;
        prefs.wifi_enabled = body.wifi_enabled;
        prefs.wifi_ssid = body.wifi_ssid;
        prefs.wifi_band = body.wifi_band;
        prefs.ids_enabled = body.ids_enabled;
        prefs.adblock_enabled = body.adblock_enabled;
      }
      if (window.setLang) window.setLang(prefs.language);
      closeSetupWizard();
      setUIMode(prefs.ui_mode, false);
      if (r && r.applying_net) {
        showToast("Настройки сохранены! Сетевые параметры применяются в фоне...");
      } else {
        showToast(r && r.warning ? "Готово (с предупреждением): " + r.warning : "Первоначальная настройка сохранена!");
      }
    } catch (e) {
      const msg = (e && e.message) || "Ошибка сохранения настроек";
      if (skip) {
        try {
          await req("/api/ui/prefs", { method: "POST", body: { setup_completed: true, ui_mode: modeVal } });
        } catch (_) {}
        if (window.R28SProgress) window.R28SProgress.hide("wiz-prog");
        prefs.setup_completed = true;
        prefs.ui_mode = modeVal;
        closeSetupWizard();
        setUIMode(prefs.ui_mode, false);
        showToast("Мастер пропущен (" + msg + ")", true);
      } else {
        if (window.R28SProgress) window.R28SProgress.error("wiz-prog", msg);
        setWizardError(msg);
        showToast(msg, true);
      }
    } finally {
      setWizardBusy(false, false);
    }
  }

  /* ==================== SHELL SWITCHER ==================== */
  async function setUIMode(mode, persist) {
    const next = mode === "classic" ? "classic" : "desktop";
    prefs.ui_mode = next;
    if (persist) {
      await saveDesktopPrefs({ ui_mode: next });
    }
    const dv = byId("desktop-view");
    const av = byId("app-view");
    if (next === "desktop") {
      desktopActive = true;
      document.body.classList.add("desktop-active");
      if (av) av.classList.add("hidden");
      if (dv) dv.classList.remove("hidden");
      applyDesktopTheme();
      updateClock();
      if (!clockTimer) clockTimer = setInterval(updateClock, 10000);
      if (!trayTimer) trayTimer = setInterval(updateTray, 5000);
      updateTray();
      loadDesktopIcons();
      if (windows.size === 0) openApp("dash");
    } else {
      desktopActive = false;
      closeStartMenu();
      closeContextMenu();
      Array.from(windows.keys()).forEach((id) => closeWindow(id));
      if (trayTimer) { clearInterval(trayTimer); trayTimer = null; }
      if (clockTimer) { clearInterval(clockTimer); clockTimer = null; }
      document.body.classList.remove("desktop-active");
      if (dv) dv.classList.add("hidden");
      if (av) av.classList.remove("hidden");
      if (typeof window.switchTab === "function") window.switchTab("dash");
      else if (typeof window.loadDash === "function") window.loadDash();
      if (typeof window.loadConfig === "function") window.loadConfig();
    }
  }

  async function initAfterLogin() {
    try {
      const p = await req("/api/ui/prefs");
      if (p) prefs = Object.assign(prefs, p);
      if (prefs.language && window.setLang) window.setLang(prefs.language);
    } catch (_) {}
    if (!prefs.setup_completed) {
      const dv = byId("desktop-view");
      const av = byId("app-view");
      if (av) av.classList.add("hidden");
      if (dv) dv.classList.remove("hidden");
      document.body.classList.add("desktop-active");
      applyDesktopTheme();
      openSetupWizard();
    } else {
      setUIMode(prefs.ui_mode || "desktop", false);
    }
  }

  function hideAll() {
    desktopActive = false;
    closeStartMenu();
    closeContextMenu();
    closeSetupWizard();
    Array.from(windows.keys()).forEach((id) => {
      const w = windows.get(id);
      if (w) { w.canClose = null; }
      closeWindow(id);
    });
    document.body.classList.remove("desktop-active");
    if (byId("desktop-view")) byId("desktop-view").classList.add("hidden");
    if (trayTimer) { clearInterval(trayTimer); trayTimer = null; }
    if (clockTimer) { clearInterval(clockTimer); clockTimer = null; }
  }

  /* ==================== WIRE STATIC EVENTS ==================== */
  document.addEventListener("DOMContentLoaded", () => {
    const startBtn = byId("desk-start-btn");
    if (startBtn) startBtn.onclick = (e) => { e.stopPropagation(); toggleStartMenu(); };
    const smSearch = byId("sm-search");
    if (smSearch) smSearch.oninput = () => renderStartMenu(smSearch.value);
    const smClassic = byId("sm-to-classic");
    if (smClassic) smClassic.onclick = () => { closeStartMenu(); setUIMode("classic", true); };
    const smReboot = byId("sm-reboot");
    if (smReboot) smReboot.onclick = () => { if (confirm("Перезагрузить роутер?")) req("/api/system/action", { method: "POST", body: { action: "reboot" } }).catch((e) => showToast(e.message, true)); };
    const smPower = byId("sm-poweroff");
    if (smPower) smPower.onclick = () => { if (confirm("Выключить питание роутера?")) req("/api/system/action", { method: "POST", body: { action: "poweroff" } }).catch((e) => showToast(e.message, true)); };
    const smLogout = byId("sm-logout");
    if (smLogout) smLogout.onclick = () => { const b = byId("btn-logout"); if (b) b.click(); };

    const tShell = byId("tray-shell");
    if (tShell) tShell.onclick = () => setUIMode("classic", true);
    const tVpn = byId("tray-vpn");
    if (tVpn) tVpn.onclick = () => openApp("vpn");
    const tCpu = byId("tray-cpu");
    if (tCpu) tCpu.onclick = () => openApp("tasks");
    const tRam = byId("tray-ram");
    if (tRam) tRam.onclick = () => openApp("tasks");

    const iconsBox = byId("desk-icons");
    if (iconsBox) {
      iconsBox.onclick = () => {
        selectedIconKey = null;
        closeContextMenu();
        closeStartMenu();
        iconsBox.querySelectorAll(".desk-icon").forEach((n) => n.classList.remove("selected"));
      };
      iconsBox.oncontextmenu = (ev) => {
        ev.preventDefault();
        openContextMenu(ev.clientX, ev.clientY, [
          { icon: "📁", label: "Создать папку", action: async () => {
            const name = prompt("Имя новой папки:");
            if (!name) return;
            try { await req("/api/fs/mkdir", { method: "POST", body: { path: "/root/Desktop/" + name.trim() } }); loadDesktopIcons(); }
            catch (e) { showToast(e.message, true); }
          } },
          { icon: "📝", label: "Создать файл", action: async () => {
            const name = prompt("Имя файла:");
            if (!name) return;
            const p = "/root/Desktop/" + name.trim();
            try { await req("/api/fs/write", { method: "POST", body: { path: p, content: "" } }); loadDesktopIcons(); openApp("editor", { path: p }); }
            catch (e) { showToast(e.message, true); }
          } },
          { icon: "🔗", label: "Создать ярлык", action: async () => {
            const name = prompt("Название ярлыка:");
            if (!name) return;
            const target = (prompt("Цель (URL, путь /... или id приложения):", "https://") || "").trim();
            if (!target) return;
            const tt = /^https?:\/\//.test(target) ? "url" : (target.startsWith("/") ? "path" : "app");
            try { await req("/api/fs/shortcut", { method: "POST", body: { dir: "/root/Desktop", name, icon: tt === "url" ? "🌐" : "⚡", target_type: tt, target } }); loadDesktopIcons(); }
            catch (e) { showToast(e.message, true); }
          } },
          { icon: "🔲", label: "Упорядочить значки", action: () => {
            if (!prefs.desktop) prefs.desktop = {};
            prefs.desktop.icons_pos = {};
            saveDesktopPrefs({ desktop: { icons_pos: {} } });
            renderDesktopIcons();
          } },
          { sep: true },
          { icon: "💻", label: "Открыть терминал", action: () => openApp("terminal") },
          { icon: "🎨", label: "Настройки рабочего стола", action: () => openApp("settings") },
          { icon: "📋", label: "Классическая панель", action: () => setUIMode("classic", true) },
        ]);
      };
    }

    document.addEventListener("click", (e) => {
      if (!e.target.closest(".desk-ctx")) closeContextMenu();
      if (!e.target.closest("#desk-start-menu") && !e.target.closest("#desk-start-btn")) closeStartMenu();
    });

    // Classic UI shell switch buttons
    const cBtn = byId("btn-to-desktop");
    if (cBtn) cBtn.onclick = () => setUIMode("desktop", true);
    const sDesk = byId("sys-mode-desktop");
    if (sDesk) sDesk.onclick = () => setUIMode("desktop", true);
    const sWiz = byId("sys-open-wizard");
    if (sWiz) sWiz.onclick = () => openSetupWizard();

    // Setup Wizard controls
    const ov = byId("setup-wizard-modal");
    if (ov) {
      ov.querySelectorAll(".shell-choice").forEach((c) => {
        c.onclick = () => {
          wizShell = c.dataset.shell;
          ov.querySelectorAll(".shell-choice").forEach((x) => x.classList.toggle("selected", x === c));
        };
      });
      ov.querySelectorAll(".wiz-step-dot").forEach((d) => {
        d.onclick = () => {
          setWizardError("");
          wizStep = Number(d.dataset.step) || 1;
          renderWizardStep();
        };
      });
      const wl = byId("wiz-lang");
      if (wl) wl.onchange = () => { if (window.setLang) window.setLang(wl.value); };
      byId("wiz-prev").onclick = () => { setWizardError(""); wizStep = Math.max(1, wizStep - 1); renderWizardStep(); };
      byId("wiz-next").onclick = () => {
        if (!validateWizardStep(wizStep)) return;
        wizStep = Math.min(4, wizStep + 1);
        renderWizardStep();
      };
      byId("wiz-skip").onclick = () => submitWizard(true);
      const wClose = byId("wiz-close");
      if (wClose) wClose.onclick = () => submitWizard(true);
      byId("wiz-finish").onclick = () => submitWizard(false);
    }
  });

  window.R28SDesktop = {
    initAfterLogin,
    hideAll,
    setUIMode,
    openSetupWizard,
    openApp,
    isDesktopMode: () => desktopActive,
  };
})();
