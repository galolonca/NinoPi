# NanoCore OS v3.0.0 — кастомная роутерная ОС для NanoPi R28S

Облегчённая автономная роутерная операционная система **NanoCore OS** для **FriendlyElec NanoPi R28S (Rockchip RK3528A, 1 ГБ ОЗУ)** на базе **Alpine Linux v3.23 (`aarch64`)**, оптимизированного ядра **Linux `6.18.67-r28s`**, **U-Boot `2026.10`** и единой веб-панели / рабочего стола на **Go 1.25** (`r28s-webui`).

> **Стек:** Alpine Linux `v3.23` (`aarch64`) • Linux `6.18.67-r28s` • U-Boot `2026.10` • Go `1.25` • `sing-box 1.12` • `nfqws v72.13` • Docker (`cgroups v2`) + Redroid 11 (`microG`, офлайн) • AIC8800D80 Wi-Fi 6.

---

## Что нового в NanoCore OS v3.0.0

- **Ребрендинг в NanoCore OS:** новое имя системы, hostname `nanocore-router`, Wi-Fi SSID `NanoCore-Router`, пароль по умолчанию `nanocore-admin`, `/etc/os-release`, `/etc/motd`, образы `nanocore-os-3.0.0-nanopi-r28s-aarch64.img.xz` и обновление версий в CI напрямую из `common.sh`. *(Внутренние пути `/etc/r28s`, `/var/lib/r28s`, `r28s-*` и метки разделов `R28SBOOT`/`R28SROOT` сохранены для совместимости со старыми бэкапами и кэшами сборки.)*
- **Исправление Docker forwarding (`ip-forward-no-drop`):** добавлен `"ip-forward-no-drop": true` в `daemon.json` и контроль `iptables -P FORWARD ACCEPT` в `r28s-dockerctl` и `r28s-fwapply`, чтобы Docker 28/29 не блокировал трафик `LAN → WAN/VPN`.
- **Исправление HTTP/HTTPS-подписок VPN:** `fetchSubscriptionNodes` теперь сначала скачивает `http://`/`https://` подписку (с защитой от SSRF), а не парсит её как HTTP-прокси; в UI отображаются ошибки `ok: false`. Поддерживается `final: "block"`, `DomainStrategy`, `CustomAllow`, атомарная запись `/etc/sing-box/config.json`, безопасная валидация кастомных стратегий Zapret и закрытие FD в `awg-up`.
- **Исправление `r28s-adblock`, `r28s-secfeeds`, `r28s-fwapply` и Zapret:**
  - убраны падения `SIGPIPE` (`sort -u | head -n`) под `set -euo pipefail`, добавлена атомарная запись `meta.json` и очистка временных файлов;
  - в `r28s-adblock` дедупликация и лимит перенесены в `awk` (не выкидывает домены `d–z`, включая `doubleclick.net`, `googlesyndication.com`, `yandex.ru`);
  - в `r28s-secfeeds` исправлены `grep -c`, парсинг `alert`-правил доменов, исключены RFC1918/CGNAT из `BOGON`, добавлена проверка tar-архивов и пропуск выключенных фидов в `update-all`;
  - в `r28s-fwapply` `ct state established,related accept` и ответы WAN DHCP вынесены **до** GeoIP/blocklist, исходящий `sec_drop_provider_out` больше не банит локальных клиентов, сохраняются динамические баны `autoban_v4`, исправлены `all.rp_filter=0`, VPN Kill Switch для Docker/Android и защита от чёрной дыры table 280 при выключенном Android;
  - в `r28s-zapretctl` `disable_ipv6` теперь реально делает `drop` по TCP/UDP, исключаются IP/домены серверов `sing-box`/WG/AWG/OpenVPN, исправлены `sanitize_ports` и сохранение пустого `hosts_user`.
- **Надёжность ОС и SD-карты:**
  - добавлен OpenRC runlevel `shutdown` (`killprocs`, `mount-ro`, `savecache`), чистая загрузка `ro → fsck → root` в initramfs, `seedrng`, `syslog` и `crond`;
  - почасовая ротация логов (`/etc/periodic/hourly/r28s-logrotate`), ежедневное обслуживание с автообновлением IPS/AdBlock и OOM-защитой ключевых демонов (`/etc/periodic/daily/r28s-maintenance`);
  - утилита сброса к заводским настройкам **`nanocore-factory-reset`**, `kernel.panic = 10`, `kernel.panic_on_oops = 1`, `net.ipv4.tcp_mtu_probing = 1` и увеличенные буферы UDP;
  - исправлены `r28s-firstboot` (`partprobe` fallback, применение `timezone`, маркер `.firstboot_done` только после успешного `resize2fs`), `r28s-docker-auto-loop` (точное совпадение `docker`, лимит повторов предзагрузки), `r28s-androidctl` (защита от deadlock FIFO и от удаления образа без архива/WAN, таймауты `adb`/`docker`, подсеть `172.16.0.0/12`), `r28s-udhcpc-script`, `r28s-ifmap`, `r28s-netapply` и `r28s-wifictl`.
- **Безопасность Go-бэкенда и исправления Desktop OS / WebUI:**
  - CSRF-проверка `Origin`, заголовки безопасности + CSP, ротация секрета при смене пароля, cookie `MaxAge` (корректно до NTP-синхронизации на плате без батарейки RTC), `flock` + атомарные записи конфигов, `RemoveAll()` на multipart-загрузках;
  - проверка tar-архивов бэкапа в Go и bash (защита от Tar-Slip) + перезагрузка `auth` после restore;
  - защита `/api/fs/*` (симлинки, системные файлы `/etc/shadow`/`/boot/*`, спецфайлы, копирование в себя, исключение диска rootfs из USB, безопасный `download?inline=1` с `sandbox` CSP);
  - исправлен `reAutobanSet` (не пересекает `}` в `syn_meter`), ограничена память `loginGuard`;
  - в Desktop OS исправлены TDZ-краши и утечки при повторном открытии окон, индикатор VPN в трее (`/api/vpnclient/state`), z-index меню «Пуск», перенос фокуса, мобильный таскбар, потоковый UTF-8 и `POST /api/term/resize` в веб-терминале, обработка touch-событий, поля Static/PPPoE в мастере настройки, merge-only сохранение сети (`POST /api/config`), `hosts_exclude` для Zapret, кнопка «Обновить все фиды» и редактирование ручных VPN-профилей.
- **Очистка репозитория и образа:** удалены 30 устаревших файлов legacy IPFire (оставлены только `scripts/common.sh` и 2 нужных патча ядра), убраны 29 неиспользуемых Alpine-пакетов, добавлено зануление свободного места перед `xz` и новый workflow **`.github/workflows/ci-checks.yml`** (`go vet`, `go test -race`, `bash -n`, `node --check`, LF/JSON/mktemp).

---

## Основные возможности

- **Оптимизация под 1 ГБ ОЗУ:** ~40–60 МБ ОЗУ в базе, сжатый своп `zram0` (640 МБ `zstd`), защита `r28s-webui` (`oom_score_adj=-900`) и ключевых демонов (`-500`).
- **VPN Клиент:** `sing-box 1.12` (`VLESS`, `VMess`, `Trojan`, `Shadowsocks`, `Hysteria2`, `TUIC`, `WireGuard`, `SOCKS5`, `HTTP`, подписки и `urltest` failover), **WireGuard**, **AmneziaWG** (`amneziawg.ko` + `awg-quick` + `amneziawg-go`), **OpenVPN**, Kill Switch, split tunneling, фильтры рекламы `.srs`.
- **Нативный Zapret (`nfqws v72.13`):** POSTNAT `nftables` (`queue num 200 bypass`), fake-пакеты, пресет `youtube-no-quic`, исключения `hosts_exclude` и VPN-серверов.
- **Android APK Песочница (`Redroid 11` + `microG`, офлайн):** образ и `microG` вшиваются в прошивку, самовосстанавливающийся Docker (`cgroups v2`), живой прогресс распаковки и установки APK, авто-пробуждение ADB и маршрутизация LAN через `tun0`.
- **Классический рабочий стол и веб-панель (10 языков):** мастер первого запуска, переключение «Рабочий стол» ↔ «Классическая панель», Проводник (USB → `/mnt/usb`), Блокнот, PTY Веб-терминал, Диспетчер задач (процессы + OpenRC), интерактивная SVG-схема NanoPi R28S, Wi-Fi 6 из коробки, IPFire-стиль IPS/IDS/IPBL/GeoIP/DNSBL, диагностика и бэкапы.

---

## Прошивка и первый вход

1. Скачайте **`nanocore-os-3.0.0-nanopi-r28s-aarch64.img.xz`** из артефактов GitHub Actions или раздела **Releases**.
2. Запишите образ на microSD (Raspberry Pi Imager, balenaEtcher, Rufus в режиме DD или `dd if=... of=/dev/sdX bs=4M status=progress conv=fsync`).
3. Подключите кабели: **LAN (`eth1`)** `192.168.10.1/24` (DHCP `192.168.10.100–240`), **WAN (`eth0`)** DHCP.
4. Вход:
   - **WebUI:** `http://192.168.10.1` — логин **`admin`**, пароль **`nanocore-admin`** *(рекомендуется сразу сменить)*;
   - **Wi-Fi (из коробки):** SSID **`NanoCore-Router`**, пароль **`nanocore123456`**;
   - **SSH (LAN):** `ssh root@192.168.10.1` (без пароля; можно задать командой `passwd`);
   - **UART0 (USB-C):** `1500000 8N1` (автологин `root`).
   - **Сброс к заводским:** `nanocore-factory-reset`.

---

## Сборка в GitHub Actions

- **`.github/workflows/ci-checks.yml`** — автоматические проверки на `push` и `pull_request` (`go vet`, `go test -race`, `bash -n`, `node --check`, LF/JSON/`mktemp`).
- **`.github/workflows/build-r28s-custom-os.yml`** (**Build NanoCore OS (Alpine + WebUI + APK Sandbox)**) — нативная ARM64-сборка на `ubuntu-24.04-arm`:
  - с нуля: **~15–20 мин**;
  - с кэшем U-Boot, ядра и офлайн-Android: **~2–4 мин**.
- Готовый образ проходит **13 read-only проверок** (`custom-os/scripts/05-verify-image.sh`).
- Артефакт `nanocore-os-nanopi-r28s-<N>` содержит `.img.xz`, `.sha256`, `verify-nanocore-os.log`, `r28s-webui`, `kernel.config` и `oot-modules.txt`.

---

## Структура репозитория

```text
.
├── .github/workflows/
│   ├── build-r28s-custom-os.yml     # Сборка NanoCore OS (ARM64 native)
│   └── ci-checks.yml                # Автотесты Go / Shell / JS / static
├── custom-os/
│   ├── build-os.sh                  # Локальный оркестратор сборки (включая офлайн Android)
│   ├── config/                      # boot.cmd и фрагмент/патчи ядра RK3528/R28S
│   ├── overlay/                     # Системный оверлей Alpine (init.d, sbin, periodic, sysctl, docker)
│   ├── scripts/                     # 01-uboot, 02-kernel, 02b-android, 03-webui, 04-image, 05-verify
│   └── webui/                       # Go-бэкенд и встроенный SPA + Desktop OS
├── ipfire-assets/src/patches/linux/ # 2 активных патча ядра (MMC, PCIe)
├── patches/                         # Базовые патчи U-Boot 2026.10 и Linux 6.18.67
├── scripts/common.sh                # Пиннированные URL и SHA256 исходников
└── README.md
```
