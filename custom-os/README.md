# NanoCore OS v3.1.0 — кастомная роутерная ОС для NanoPi R28S (1 ГБ ОЗУ)

Лёгкая собственная Linux-система **NanoCore OS** на базе **Alpine Linux v3.23 (`aarch64`)**, оптимизированного ядра **Linux `6.18.67-r28s`**, **U-Boot `2026.10`**, единой веб-панели / рабочего стола на **Go 1.25 (`r28s-webui`)**, нативного **Zapret (`nfqws v72.13`)** и офлайн-песочницы **Android APK (`Redroid 11` + `microG`)**.

## Основные возможности
- **Минимальное потребление ОЗУ:** ~40–60 МБ в базе, `zram0` (640 МБ `zstd`), защита `r28s-webui` (`oom_score_adj=-900`) и ключевых демонов (`-500`).
- **Облегчённое ядро Linux `6.18.67-r28s`:** `binderfs`, `zram`, `nftables`, `NFQUEUE`, `IPVS`, `PHYSDEV`, `REDIRECT`, `TCPMSS`, `NF_TABLES_BRIDGE`, `FW_LOADER_COMPRESS_ZSTD`, `amneziawg.ko`, `aic8800` (SDIO Wi-Fi 6).
- **VPN Клиент:** `sing-box 1.12` (`VLESS`, `VMess`, `Trojan`, `Shadowsocks`, `Hysteria2`, `TUIC`, `WireGuard`, `SOCKS5`, `HTTP`), HTTP/HTTPS-подписки с SSRF-защитой хоста и редиректов (до 5 переходов) и `urltest` failover, **WireGuard**, **AmneziaWG** (`amneziawg.ko` + `awg`/`awg-quick` + `amneziawg-go`), **OpenVPN**, Kill Switch, split tunneling, `DomainStrategy`, фильтры рекламы `.srs`.
- **Нативный Zapret (`nfqws v72.13`):** POSTNAT `nftables` (`queue num 200 bypass`), реальный `drop` IPv6 при `disable_ipv6=true`, автоисключение VPN-серверов, `hosts_exclude`, пресет `youtube-no-quic`, валидация пользовательских стратегий.
- **APK / Android VPN Sandbox (`Redroid 11` + `microG` + авто-Docker):** офлайн-бандл прямо в образе, самовосстанавливающийся Docker (`"ip-forward-no-drop": true`, `cgroups v2`), живой прогресс распаковки/установки, авто-пробуждение ADB (`keepalive`), защита от deadlock FIFO и удаления рабочего образа без источника восстановления.
- **Рабочий стол (Desktop OS) и веб-панель (10 языков):** мастер первого запуска (включая Static/PPPoE), переключение «Рабочий стол» ↔ «Классическая панель», Проводник (защита системных файлов, USB в `/mnt/usb`), Блокнот, PTY Веб-терминал (потоковый UTF-8 + авто-resize), Диспетчер задач (`SIGTERM`/`SIGKILL` + OpenRC), SVG-схема платы, Wi-Fi 6 из коробки, IPFire-стиль IPS/IDS/IPBL/GeoIP/DNSBL, диагностика и безопасные бэкапы (защита от Tar-Slip).
- **Надёжность и сброс:** runlevel `shutdown`, загрузка `ro → fsck → root`, `crond`, почасовая ротация логов (`r28s-logrotate`), ежедневное обслуживание (`r28s-maintenance`), `seedrng`, `kernel.panic=10`, `nanocore-factory-reset`, `/etc/os-release`, `/etc/motd`.

## Скрипты сборки (`custom-os/scripts/`)
1. `01-build-uboot.sh` — сборка U-Boot `2026.10` с патчами RK3528/R28S.
2. `02-build-kernel.sh` — сборка Linux `6.18.67-r28s` + `amneziawg.ko` + `aic8800`.
3. `02b-fetch-android-bundle.sh` — офлайн-бандл `redroid/redroid:11.0.0-latest` (`arm64`, `tar.zst`) и APK `microG` (вызывается из `custom-os/build-os.sh`; отключается флагом `--skip-android`).
4. `03-build-webui.sh` — `go vet`, `go test -race` и статическая сборка ARM64 `r28s-webui` (с `-X main.appVersion=${OS_VER}`) и `amneziawg-go`.
5. `04-build-rootfs-image.sh` — Alpine `v3.23` rootfs, `nfqws v72.13`, musl `awg`/`awg-quick`, офлайн Android/`microG`, initramfs (`ro → fsck → root`), runlevels (`sysinit`/`boot`/`default`/`shutdown`), U-Boot @32 KiB, zero-fill и сжатие `.img.xz`.
6. `05-verify-image.sh` — 13 read-only проверок готового образа.

## Локальный запуск
```bash
bash custom-os/build-os.sh                # полная сборка с офлайн Android
bash custom-os/build-os.sh --skip-android # без встроенного Android-образа
```

## Первый вход после прошивки
1. Запишите `nanocore-os-3.1.0-nanopi-r28s-aarch64.img.xz` на microSD через **Raspberry Pi Imager** / **balenaEtcher** / **Rufus (DD)**.
2. Подключите LAN (`eth1`) и WAN (`eth0`). При первом запуске `r28s-firstboot` расширит раздел rootfs и применит часовой пояс. *(Если на eMMC остался заводской загрузчик FriendlyWrt, BootROM запустит его раньше SD — очистите eMMC или грузитесь через MaskROM.)*
3. Откройте в браузере: `http://192.168.10.1` — логин **`admin`**, пароль **`nanocore-admin`** *(сразу смените!)*.
4. Wi-Fi из коробки: SSID **`NanoCore-Router`**, пароль **`nanocore123456`**.
5. SSH (LAN): `ssh root@192.168.10.1` (без пароля; можно задать `passwd`), UART0: `1500000 8N1` (автологин `root`). Сброс: `nanocore-factory-reset`.

## Сборка и CI в GitHub Actions
- `.github/workflows/ci-checks.yml` — автопроверки на `push`/`pull_request` (`go vet`, `go test -race`, `bash -n`, `node --check`, LF/JSON/`mktemp`).
- `.github/workflows/build-r28s-custom-os.yml` (**Build NanoCore OS (Alpine + WebUI + APK Sandbox)**) — нативная ARM64-сборка на `ubuntu-24.04-arm`: **~15–20 мин** с нуля, **~2–4 мин** с кэшем U-Boot, ядра и Android.

> Внутренние пути `/etc/r28s`, `/var/lib/r28s`, префиксы `r28s-*` и метки разделов `R28SBOOT`/`R28SROOT` сохранены для совместимости со старыми бэкапами и кэшами сборки.
