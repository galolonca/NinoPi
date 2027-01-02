# NanoCore OS v3.1.0 — кастомная роутерная ОС для NanoPi R28S

Облегчённая автономная роутерная операционная система **NanoCore OS** для **FriendlyElec NanoPi R28S** (Rockchip RK3528A, 1 ГБ ОЗУ, 2× GbE, SDIO Wi-Fi 6 AIC8800D80, USB 2.0, UART0).

> **Стек:** Alpine Linux `v3.23` (`aarch64`) • Linux `6.18.67-r28s` • U-Boot `2026.10` • Go `1.25` (`r28s-webui`) • `sing-box 1.12` • `nfqws v72.13` • Docker (`cgroups v2`, `ip-forward-no-drop`) + офлайн Redroid 11 (`microG`)

---

## Основные возможности

### Оптимизация под 1 ГБ ОЗУ
- Базовое потребление ОЗУ **~40–60 МБ**, сжатый своп `zram0` (640 МБ, `zstd`).
- Защита от OOM-killer: `r28s-webui` (`oom_score_adj=-900`) и ключевые сетевые демоны (`-500`).
- Облегчённое ядро `6.18.67-r28s` без лишних драйверов, но с `binderfs`, `zram`, `nftables`, `NFQUEUE`, `IPVS`, `PHYSDEV`, `REDIRECT`, `TCPMSS`, `NF_TABLES_BRIDGE`, `FW_LOADER_COMPRESS_ZSTD`, `amneziawg.ko` и `aic8800`.

### VPN Клиент
- **`sing-box 1.12`:** `VLESS`, `VMess`, `Trojan`, `Shadowsocks`, `Hysteria2`, `TUIC`, `WireGuard`, `SOCKS5`, `HTTP`.
- **Подписки и отказоустойчивость:** рабочие HTTP/HTTPS-подписки с SSRF-защитой хоста и редиректов (до 5 переходов), `urltest` failover, отображение ошибок `ok: false` в UI, атомарная запись `/etc/sing-box/config.json`.
- **Нативные протоколы:** **WireGuard**, **AmneziaWG** (`amneziawg.ko` + `awg-quick` + `amneziawg-go`), **OpenVPN**.
- **Маршрутизация:** Kill Switch (включая Docker и Android), split tunneling (`direct` / `proxy` / `block`), `DomainStrategy`, фильтры рекламы `.srs` и `CustomAllow`.

### Нативный Zapret (`nfqws v72.13`)
- POSTNAT-перехват через `nftables` (`queue num 200 bypass`), fake-пакеты и пресет `youtube-no-quic`.
- Реальный `drop` IPv6 (TCP/UDP) при включённом `disable_ipv6`.
- Автоматическое исключение IP/доменов активного VPN-сервера (`sing-box`, WireGuard, AmneziaWG, OpenVPN), список исключений `hosts_exclude` и валидация пользовательских стратегий.

### Офлайн Android APK Песочница (`Redroid 11` + `microG`)
- Образ `redroid/redroid:11.0.0-latest` (`arm64`, `tar.zst`) и APK `microG` вшиваются прямо в прошивку — работает без доступа к Docker Hub и в условиях «белых списков».
- Самовосстанавливающийся Docker (`cgroups v2`, `"ip-forward-no-drop": true`, контроль `iptables -P FORWARD ACCEPT`).
- Живой прогресс распаковки образа и установки APK, авто-пробуждение ADB (`keepalive`), защита от deadlock FIFO и удаления рабочего образа без источника восстановления.
- Опциональная маршрутизация трафика LAN через Android `tun0` (с защитой от чёрной дыры `table 280` при выключенном контейнере).

### Рабочий стол (Desktop OS) и веб-панель (10 языков)
- Мастер первого запуска (включая поля WAN Static и PPPoE) и мгновенное переключение **«Рабочий стол» ↔ «Классическая панель»**.
- Встроенные приложения: **Проводник** (защита системных путей, безопасный `download?inline=1` с `sandbox` CSP, авто-монтирование USB в `/mnt/usb`), **Блокнот**, **PTY Веб-терминал** (потоковый UTF-8 + `POST /api/term/resize`), **Диспетчер задач** (процессы + службы OpenRC).
- Интерактивная SVG-схема портов NanoPi R28S, тонкие настройки Wi-Fi 6 (2.4 / 5 ГГц, ширина канала, WPA2/WPA3, PMF, MAC-фильтр), диагностика и проверенные бэкапы с защитой от Tar-Slip.

### Безопасность (IPFire-стиль) и надёжность ОС
- Файрвол на `nftables` (`ct state established,related accept` и ответы WAN DHCP приоритетнее GeoIP/блоклистов, сохранение динамических банов `autoban_v4`, `all.rp_filter=0`).
- IPS/IDS с провайдерами, IP-блоклисты (включая кастомные, RFC1918/CGNAT исключены из `BOGON`), GeoIP, DNSBL, AdBlock.
- Защита WebUI: brute-force блокировка с ограниченной памятью `loginGuard`, CSRF-проверка `Origin`, заголовки безопасности + CSP, ротация секрета при смене пароля, cookie `MaxAge` (работает до синхронизации NTP на плате без RTC).
- Надёжная работа на SD-карте: OpenRC runlevel `shutdown`, загрузка `ro → fsck → root` в initramfs, `seedrng`, `syslog`, `crond`, почасовая ротация логов (`r28s-logrotate`), ежедневное обслуживание (`r28s-maintenance`), `kernel.panic = 10`, `kernel.panic_on_oops = 1`, `tcp_mtu_probing = 1` и утилита сброса к заводским настройкам **`nanocore-factory-reset`**.

---

## Параметры по умолчанию

| Параметр | Значение |
| --- | --- |
| **WebUI** | `http://192.168.10.1` — логин `admin`, пароль `nanocore-admin` *(сразу смените)* |
| **Hostname** | `nanocore-router` |
| **LAN (`eth1`)** | `192.168.10.1/24` (DHCP `192.168.10.100–240`) |
| **WAN (`eth0`)** | DHCP (поддерживаются Static и PPPoE) |
| **Wi-Fi (из коробки)** | SSID `NanoCore-Router`, пароль `nanocore123456` (2.4 ГГц / 5 ГГц, WPA2/WPA3) |
| **SSH (LAN)** | `ssh root@192.168.10.1` (без пароля; можно задать командой `passwd`) |
| **UART0 (USB-C)** | `1500000 8N1` (автологин `root`) |
| **Сброс к заводским** | `nanocore-factory-reset` |

---

## Прошивка на microSD

1. Скачайте **`nanocore-os-3.1.0-nanopi-r28s-aarch64.img.xz`** и файл контрольных сумм `.sha256` из артефактов GitHub Actions или раздела **Releases**.
2. Запишите образ на microSD через **Raspberry Pi Imager**, **balenaEtcher**, **Rufus (режим DD)** или командой:
   ```bash
   xz -dc nanocore-os-3.1.0-nanopi-r28s-aarch64.img.xz | sudo dd of=/dev/sdX bs=4M status=progress conv=fsync
   ```
3. Подключите **LAN (`eth1`)** и **WAN (`eth0`)** и подайте питание. При первом запуске `r28s-firstboot` расширит корневой раздел и применит часовой пояс.

> **Важно про eMMC и microSD:** на NanoPi R28S загрузчик BootROM запускает **eMMC раньше SD-карты**. Если на встроенной eMMC остался заводской загрузчик FriendlyWrt, очистите eMMC (или используйте загрузку через MaskROM), чтобы плата запускала NanoCore OS с microSD.

---

## Сборка и CI

### GitHub Actions
- **`.github/workflows/ci-checks.yml`** — автоматические проверки на `push` и `pull_request` (`go vet`, `go test -race`, `bash -n`, `node --check`, LF/JSON/`mktemp` и регрессионные проверки).
- **`.github/workflows/build-r28s-custom-os.yml`** (*Build NanoCore OS (Alpine + WebUI + APK Sandbox)*) — нативная ARM64-сборка на `ubuntu-24.04-arm`:
  - с нуля: **~15–20 мин**;
  - с кэшем U-Boot, ядра и офлайн-Android: **~2–4 мин**.
  - Параметры запуска: `build_amneziawg`, `build_aic8800`, `bundle_android`, `skip_cache`, `xz_level`, `publish_release`.
  - Каждый образ проходит **13 read-only проверок** (`custom-os/scripts/05-verify-image.sh`).
  - Артефакт `nanocore-os-nanopi-r28s-<N>` содержит `.img.xz`, `.img.xz.sha256`, `verify-nanocore-os.log`, `r28s-webui`, `kernel.config` и `oot-modules.txt`.

### Локальная сборка
```bash
# Полная сборка (включая офлайн-бандл Android Redroid 11 + microG)
bash custom-os/build-os.sh

# Сборка без встроенного Android-образа
bash custom-os/build-os.sh --skip-android
```

---

## Структура репозитория

```text
.
├── .github/workflows/
│   ├── build-r28s-custom-os.yml     # Сборка NanoCore OS (ARM64 native)
│   └── ci-checks.yml                # Автопроверки Go / Shell / JS / static
├── custom-os/
│   ├── build-os.sh                  # Локальный оркестратор сборки (--skip-android)
│   ├── config/                      # boot.cmd и фрагмент/патчи ядра RK3528/R28S
│   ├── overlay/                     # Системный оверлей Alpine (init.d, sbin, periodic, sysctl, docker)
│   ├── scripts/                     # 01-uboot, 02-kernel, 02b-android, 03-webui, 04-image, 05-verify
│   ├── webui/                       # Go-бэкенд и встроенный SPA + Desktop OS
│   └── README.md                    # Краткая документация подпроекта
├── ipfire-assets/src/patches/linux/ # 2 активных патча ядра (MMC, PCIe)
├── patches/                         # Базовые патчи U-Boot 2026.10 и Linux 6.18.67
├── scripts/common.sh                # Пиннированные URL и SHA256 исходников
└── README.md
```

> **Примечание о совместимости:** внутренние пути `/etc/r28s`, `/var/lib/r28s`, префиксы сервисов/утилит `r28s-*` и метки разделов `R28SBOOT`/`R28SROOT` сохранены для обратной совместимости с резервными копиями и кэшами сборки CI.
