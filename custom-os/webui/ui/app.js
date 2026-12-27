"use strict";

const $ = (id) => document.getElementById(id);
let currentCfg = null;
let screenTimer = null;
let dragStart = null;

function toast(msg, isErr = false) {
  const el = $("toast");
  el.textContent = msg;
  el.classList.toggle("err", isErr);
  el.classList.remove("hidden");
  clearTimeout(el._t);
  el._t = setTimeout(() => el.classList.add("hidden"), 4000);
}

async function api(url, opts = {}) {
  const headers = opts.headers || {};
  if (opts.body && !(opts.body instanceof FormData)) {
    headers["Content-Type"] = "application/json";
    if (typeof opts.body !== "string") opts.body = JSON.stringify(opts.body);
  }
  const res = await fetch(url, { ...opts, headers });
  if (res.status === 401 && url !== "/api/login" && url !== "/api/me") {
    showLogin();
    throw new Error("Требуется авторизация");
  }
  const ct = res.headers.get("content-type") || "";
  const data = ct.includes("application/json") ? await res.json() : await res.text();
  if (!res.ok) {
    throw new Error((data && data.error) || String(data) || "Ошибка запроса");
  }
  return data;
}

function esc(v) {
  return String(v == null ? "" : v).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

function fmtBytes(b) {
  if (!b) return "0 Б";
  const u = ["Б", "КБ", "МБ", "ГБ", "ТБ"];
  let i = 0;
  let v = Number(b);
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return v.toFixed(i ? 1 : 0) + " " + u[i];
}

function fmtUptime(s) {
  s = Number(s || 0);
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  return `${d}д ${h}ч ${m}м`;
}

function showLogin() {
  $("login-view").classList.remove("hidden");
  $("app-view").classList.add("hidden");
  if (screenTimer) { clearInterval(screenTimer); screenTimer = null; }
}

function showApp() {
  $("login-view").classList.add("hidden");
  $("app-view").classList.remove("hidden");
  loadDash();
  loadConfig();
}

function switchTab(tab) {
  document.querySelectorAll(".nav-btn").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
  document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.id === "tab-" + tab));
  if (tab === "dash") loadDash();
  if (tab === "android") loadAndroid();
  if (tab === "vpn") loadVPN();
  if (tab === "net") { loadConfig(); loadAdblock(); }
  if (tab === "diag") { loadLogs(); loadConntrack(); }
}

async function loadDash() {
  try {
    const d = await api("/api/sysinfo");
    $("sb-host").textContent = d.hostname + " • " + d.kernel;
    $("st-cpu").textContent = d.cpu_pct + "%";
    $("bar-cpu").style.width = Math.min(100, d.cpu_pct) + "%";
    const ramPct = d.mem_total_mb ? Math.round((d.mem_used_mb / d.mem_total_mb) * 100) : 0;
    $("st-ram").textContent = `${d.mem_used_mb}/${d.mem_total_mb} МБ`;
    $("bar-ram").style.width = Math.min(100, ramPct) + "%";
    const zPct = d.zram_total_mb ? Math.round((d.zram_used_mb / d.zram_total_mb) * 100) : 0;
    $("st-zram").textContent = `${d.zram_used_mb}/${d.zram_total_mb} МБ`;
    $("bar-zram").style.width = Math.min(100, zPct) + "%";
    $("st-temp").textContent = d.temp_c ? d.temp_c.toFixed(1) + " °C" : "—";
    $("st-uptime").textContent = "Uptime: " + fmtUptime(d.uptime_sec);
    $("st-meta").textContent = `Load: ${d.load_avg} | Диск: ${d.disk_used_mb}/${d.disk_total_mb} МБ | Conntrack: ${d.conntrack_count}/${d.conntrack_max}`;

    $("tbl-ifaces").innerHTML = (d.interfaces || []).map((i) =>
      `<tr><td><strong>${esc(i.name)}</strong></td><td>${esc(i.state)}</td><td>${esc(i.ip || "—")}</td><td>${i.speed > 0 ? esc(i.speed) + " Мбит" : "—"}</td><td>${fmtBytes(i.rx_bytes)} / ${fmtBytes(i.tx_bytes)}</td></tr>`
    ).join("");

    $("tbl-leases").innerHTML = (d.leases || []).length
      ? d.leases.map((l) => `<tr><td>${esc(l.host || "—")}</td><td>${esc(l.ip)}</td><td>${esc(l.mac)}</td></tr>`).join("")
      : `<tr><td colspan="3" class="muted">Нет активных DHCP-аренд</td></tr>`;

    $("st-services").innerHTML = Object.entries(d.services || {}).map(([k, v]) =>
      `<span class="chip ${v === "running" ? "ok" : "off"}">${esc(k)}: ${esc(v)}</span>`
    ).join("");
  } catch (e) {
    toast(e.message, true);
  }
}

function renderAndroid(st) {
  $("and-docker").textContent = st.docker_running ? "запущен" : "остановлен";
  $("and-state").textContent = st.container_state;
  $("and-mem").textContent = st.mem_used_mb ? st.mem_used_mb + " МБ" : "0 МБ";
  $("and-adb").textContent = st.adb_state + (st.boot_completed ? " (готов)" : "");
  $("and-tun").textContent = st.tun_if || "нет (VPN не активен)";
  $("and-microg").textContent = (st.microg_installed ? "установлен" : "нет") + " / " + (st.signature_spoofing || "—");
  $("route-enabled").checked = !!st.route_enabled;
  $("route-mode").value = st.route_mode || "all";
  $("route-ips").value = (st.route_ips || []).join(", ");

  const list = $("apk-list");
  if (!st.apks || !st.apks.length) {
    list.innerHTML = `<div class="muted small">Сторонние APK не установлены</div>`;
  } else {
    list.innerHTML = "";
    st.apks.forEach((pkg) => {
      const row = document.createElement("div");
      row.className = "apk-item";
      const name = document.createElement("span");
      name.textContent = pkg;
      const btns = document.createElement("div");
      btns.className = "row gap";
      btns.style.marginTop = "0";
      const bRun = document.createElement("button");
      bRun.className = "btn primary";
      bRun.textContent = "Открыть";
      bRun.onclick = async () => {
        try { await api("/api/android/app", { method: "POST", body: { action: "launch", package: pkg } }); toast("Запущено: " + pkg); setTimeout(refreshScreen, 800); }
        catch (e) { toast(e.message, true); }
      };
      const bDel = document.createElement("button");
      bDel.className = "btn danger";
      bDel.textContent = "Удалить";
      bDel.onclick = async () => {
        if (!confirm("Удалить " + pkg + "?")) return;
        try { await api("/api/android/app", { method: "POST", body: { action: "uninstall", package: pkg } }); toast("Удалено"); loadAndroid(); }
        catch (e) { toast(e.message, true); }
      };
      btns.append(bRun, bDel);
      row.append(name, btns);
      list.append(row);
    });
  }
}

async function loadAndroid() {
  try {
    const st = await api("/api/android/status");
    renderAndroid(st);
    if (st.adb_state === "connected") refreshScreen();
  } catch (e) {
    toast(e.message, true);
  }
}

function refreshScreen() {
  const img = $("and-screen");
  const hint = $("and-screen-hint");
  img.src = "/api/android/screen?t=" + Date.now();
  img.onload = () => hint.classList.add("hidden");
  img.onerror = () => hint.classList.remove("hidden");
}

function screenCoords(ev) {
  const img = $("and-screen");
  const r = img.getBoundingClientRect();
  const nw = img.naturalWidth || 540;
  const nh = img.naturalHeight || 960;
  return {
    x: Math.max(0, Math.round(((ev.clientX - r.left) / r.width) * nw)),
    y: Math.max(0, Math.round(((ev.clientY - r.top) / r.height) * nh)),
  };
}

async function uploadAPK(file) {
  if (!file) { toast("Выбери .apk файл", true); return; }
  const fd = new FormData();
  fd.append("apk", file);
  toast("Установка " + file.name + "...");
  try {
    const res = await api("/api/android/apk", { method: "POST", body: fd });
    toast("Установлено: " + (res.output || "OK"));
    loadAndroid();
  } catch (e) {
    toast(e.message, true);
  }
}

async function loadVPN() {
  try {
    const v = await api("/api/vpn");
    $("cfg-wg").value = v.wg_conf || "";
    $("cfg-awg").value = v.awg_conf || "";
    $("cfg-sb").value = v.singbox_conf || "";
    $("cfg-ovpn").value = v.ovpn_conf || "";
    const setBadge = (id, on, extra = "") => {
      const el = $(id);
      el.textContent = (on ? "активен" : "выключен") + extra;
      el.classList.toggle("ok", !!on);
    };
    setBadge("badge-wg", v.wg_up);
    setBadge("badge-awg", v.awg_up, v.awg_available ? "" : " (модуль не собран)");
    setBadge("badge-sb", v.singbox_up);
    setBadge("badge-ovpn", v.ovpn_up);
  } catch (e) {
    toast(e.message, true);
  }
}

function renderPortForwards() {
  const pf = (currentCfg && currentCfg.port_forwards) || [];
  $("tbl-pf").innerHTML = pf.length
    ? pf.map((p, idx) => `<tr><td>${p.proto}</td><td>${p.ext_port}</td><td>${p.dest_ip}</td><td>${p.dest_port}</td><td><button class="btn danger" data-del-pf="${idx}">×</button></td></tr>`).join("")
    : `<tr><td colspan="5" class="muted">Нет правил</td></tr>`;
  document.querySelectorAll("[data-del-pf]").forEach((b) => {
    b.onclick = () => {
      currentCfg.port_forwards.splice(Number(b.dataset.delPf), 1);
      renderPortForwards();
    };
  });
}

async function loadConfig() {
  try {
    currentCfg = await api("/api/config");
    $("cfg-hostname").value = currentCfg.hostname || "r28s-router";
    $("cfg-wan-if").value = currentCfg.wan_if || "eth0";
    $("cfg-wan-mode").value = currentCfg.wan_mode || "dhcp";
    $("cfg-wan-ip").value = currentCfg.wan_ip || "";
    $("cfg-wan-gw").value = currentCfg.wan_gw || "";
    $("cfg-wan-dns").value = currentCfg.wan_dns || "1.1.1.1,8.8.8.8";
    $("cfg-pppoe-user").value = currentCfg.pppoe_user || "";
    $("cfg-pppoe-pass").value = currentCfg.pppoe_pass || "";
    $("cfg-lan-if").value = currentCfg.lan_if || "eth1";
    $("cfg-lan-ip").value = currentCfg.lan_ip || "192.168.10.1";
    $("cfg-dhcp-start").value = currentCfg.dhcp_start || "192.168.10.100";
    $("cfg-dhcp-end").value = currentCfg.dhcp_end || "192.168.10.240";
    $("cfg-wifi-en").checked = !!currentCfg.wifi_enabled;
    $("cfg-wifi-ssid").value = currentCfg.wifi_ssid || "R28S-Router";
    $("cfg-wifi-ch").value = currentCfg.wifi_channel || 6;
    $("cfg-wifi-pass").value = currentCfg.wifi_pass || "";
    renderPortForwards();
  } catch (e) {
    toast(e.message, true);
  }
}

async function loadAdblock() {
  try {
    const a = await api("/api/adblock");
    $("adblock-info").textContent = `Статус: ${a.enabled ? "включён" : "выключен"} • Доменов: ${a.domains} • Обновлён: ${a.updated || "никогда"}`;
  } catch (e) {
    $("adblock-info").textContent = e.message;
  }
}

async function loadLogs() {
  try {
    const r = await api("/api/logs?source=" + encodeURIComponent($("log-src").value));
    $("log-out").textContent = r.text || "";
  } catch (e) {
    $("log-out").textContent = e.message;
  }
}

async function loadConntrack() {
  try {
    const r = await api("/api/conntrack");
    $("ct-out").textContent = r.text || "";
  } catch (e) {
    $("ct-out").textContent = e.message;
  }
}

document.addEventListener("DOMContentLoaded", async () => {
  document.querySelectorAll(".nav-btn").forEach((b) => {
    b.onclick = () => switchTab(b.dataset.tab);
  });

  $("login-form").onsubmit = async (ev) => {
    ev.preventDefault();
    $("login-err").classList.add("hidden");
    try {
      await api("/api/login", { method: "POST", body: { username: $("login-user").value, password: $("login-pass").value } });
      showApp();
    } catch (e) {
      $("login-err").textContent = e.message;
      $("login-err").classList.remove("hidden");
    }
  };

  $("btn-logout").onclick = async () => {
    await api("/api/logout", { method: "POST" }).catch(() => {});
    showLogin();
  };

  $("btn-refresh-dash").onclick = loadDash;
  $("btn-refresh-android").onclick = loadAndroid;
  $("btn-refresh-vpn").onclick = loadVPN;

  const andAct = (action, confirmMsg) => async () => {
    if (confirmMsg && !confirm(confirmMsg)) return;
    toast("Выполняется: " + action + "...");
    try {
      const st = await api("/api/android/action", { method: "POST", body: { action } });
      renderAndroid(st);
      toast("Готово: " + action);
    } catch (e) { toast(e.message, true); }
  };
  $("btn-and-start").onclick = andAct("start");
  $("btn-and-stop").onclick = andAct("stop");
  $("btn-and-restart").onclick = andAct("restart");
  $("btn-and-microg").onclick = andAct("install-microg");
  $("btn-and-reset").onclick = andAct("reset", "Удалить все данные Android (/data) и установленные APK?");

  $("btn-route-apply").onclick = async () => {
    const ips = $("route-ips").value.split(",").map((s) => s.trim()).filter(Boolean);
    try {
      const st = await api("/api/android/route", { method: "POST", body: { enabled: $("route-enabled").checked, mode: $("route-mode").value, ips } });
      renderAndroid(st);
      toast("Маршрутизация обновлена");
    } catch (e) { toast(e.message, true); }
  };

  $("btn-apk-upload").onclick = () => uploadAPK($("apk-file").files[0]);
  const dz = $("apk-drop");
  dz.ondragover = (e) => { e.preventDefault(); dz.classList.add("drag"); };
  dz.ondragleave = () => dz.classList.remove("drag");
  dz.ondrop = (e) => { e.preventDefault(); dz.classList.remove("drag"); uploadAPK(e.dataTransfer.files[0]); };

  $("btn-screen-once").onclick = refreshScreen;
  $("screen-auto").onchange = (e) => {
    if (screenTimer) { clearInterval(screenTimer); screenTimer = null; }
    if (e.target.checked) { refreshScreen(); screenTimer = setInterval(refreshScreen, 1500); }
  };

  const img = $("and-screen");
  img.onmousedown = (e) => { dragStart = screenCoords(e); };
  img.onmouseup = async (e) => {
    if (!dragStart) return;
    const end = screenCoords(e);
    const dist = Math.hypot(end.x - dragStart.x, end.y - dragStart.y);
    try {
      if (dist < 12) {
        await api("/api/android/input", { method: "POST", body: { action: "tap", x: end.x, y: end.y } });
      } else {
        await api("/api/android/input", { method: "POST", body: { action: "swipe", x: dragStart.x, y: dragStart.y, x2: end.x, y2: end.y, dur: 250 } });
      }
      setTimeout(refreshScreen, 450);
    } catch (err) { toast(err.message, true); }
    dragStart = null;
  };

  document.querySelectorAll("[data-key]").forEach((b) => {
    b.onclick = async () => {
      try { await api("/api/android/input", { method: "POST", body: { action: "key", key: b.dataset.key } }); setTimeout(refreshScreen, 400); }
      catch (e) { toast(e.message, true); }
    };
  });

  $("btn-and-text").onclick = async () => {
    const txt = $("and-text").value;
    if (!txt) return;
    try {
      await api("/api/android/input", { method: "POST", body: { action: "text", text: txt } });
      $("and-text").value = "";
      setTimeout(refreshScreen, 400);
    } catch (e) { toast(e.message, true); }
  };

  document.querySelectorAll("[data-vpn]").forEach((b) => {
    b.onclick = async () => {
      const action = b.dataset.vpn;
      const body = { action };
      if (action === "wg-save") body.content = $("cfg-wg").value;
      if (action === "awg-save") body.content = $("cfg-awg").value;
      if (action === "singbox-save") body.content = $("cfg-sb").value;
      if (action === "ovpn-save") body.content = $("cfg-ovpn").value;
      try {
        await api("/api/vpn", { method: "POST", body });
        toast("Выполнено: " + action);
        loadVPN();
      } catch (e) { toast(e.message, true); }
    };
  });

  $("btn-pf-add").onclick = () => {
    if (!currentCfg) currentCfg = {};
    if (!Array.isArray(currentCfg.port_forwards)) currentCfg.port_forwards = [];
    currentCfg.port_forwards.push({
      proto: $("pf-proto").value,
      ext_port: Number($("pf-ext").value),
      dest_ip: $("pf-ip").value.trim(),
      dest_port: Number($("pf-int").value),
    });
    renderPortForwards();
  };

  $("btn-save-cfg").onclick = async () => {
    if (!currentCfg) return;
    Object.assign(currentCfg, {
      hostname: $("cfg-hostname").value.trim(),
      wan_if: $("cfg-wan-if").value.trim(),
      wan_mode: $("cfg-wan-mode").value,
      wan_ip: $("cfg-wan-ip").value.trim(),
      wan_gw: $("cfg-wan-gw").value.trim(),
      wan_dns: $("cfg-wan-dns").value.trim(),
      pppoe_user: $("cfg-pppoe-user").value.trim(),
      pppoe_pass: $("cfg-pppoe-pass").value,
      lan_if: $("cfg-lan-if").value.trim(),
      lan_ip: $("cfg-lan-ip").value.trim(),
      dhcp_start: $("cfg-dhcp-start").value.trim(),
      dhcp_end: $("cfg-dhcp-end").value.trim(),
      wifi_enabled: $("cfg-wifi-en").checked,
      wifi_ssid: $("cfg-wifi-ssid").value,
      wifi_channel: Number($("cfg-wifi-ch").value) || 6,
      wifi_pass: $("cfg-wifi-pass").value,
    });
    try {
      const r = await api("/api/config", { method: "POST", body: currentCfg });
      toast(r.warning ? "Сохранено с предупреждением: " + r.warning : "Настройки применены");
    } catch (e) { toast(e.message, true); }
  };

  const abAct = (action) => async () => {
    toast("AdBlock: " + action + "...");
    try {
      const a = await api("/api/adblock", { method: "POST", body: { action } });
      $("adblock-info").textContent = `Статус: ${a.enabled ? "включён" : "выключен"} • Доменов: ${a.domains} • Обновлён: ${a.updated || "никогда"}`;
      toast("AdBlock обновлён");
    } catch (e) { toast(e.message, true); }
  };
  $("btn-ab-en").onclick = abAct("enable");
  $("btn-ab-upd").onclick = abAct("update");
  $("btn-ab-dis").onclick = abAct("disable");

  $("btn-diag-run").onclick = async () => {
    $("diag-out").textContent = "Выполнение...";
    try {
      const r = await api("/api/diag", { method: "POST", body: { tool: $("diag-tool").value, target: $("diag-target").value.trim() } });
      $("diag-out").textContent = r.output || "(пусто)";
    } catch (e) { $("diag-out").textContent = e.message; }
  };
  $("btn-log-load").onclick = loadLogs;
  $("btn-ct-load").onclick = loadConntrack;

  $("btn-pw-save").onclick = async () => {
    try {
      await api("/api/password", { method: "POST", body: { current: $("pw-cur").value, next: $("pw-new").value } });
      $("pw-cur").value = "";
      $("pw-new").value = "";
      toast("Пароль обновлён");
    } catch (e) { toast(e.message, true); }
  };

  $("btn-restore").onclick = async () => {
    const f = $("restore-file").files[0];
    if (!f) { toast("Выбери архив бэкапа", true); return; }
    const fd = new FormData();
    fd.append("backup", f);
    try { await api("/api/backup", { method: "POST", body: fd }); toast("Бэкап восстановлен"); loadConfig(); }
    catch (e) { toast(e.message, true); }
  };

  $("btn-reboot").onclick = async () => {
    if (!confirm("Перезагрузить роутер?")) return;
    await api("/api/system/action", { method: "POST", body: { action: "reboot" } }).catch(() => {});
    toast("Роутер перезагружается...");
  };
  $("btn-poweroff").onclick = async () => {
    if (!confirm("Выключить роутер?")) return;
    await api("/api/system/action", { method: "POST", body: { action: "poweroff" } }).catch(() => {});
    toast("Питание отключается...");
  };

  try {
    await api("/api/me");
    showApp();
  } catch {
    showLogin();
  }
});
