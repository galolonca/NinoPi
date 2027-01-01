# R28S-OS v2.1.6 — кастомная роутерная ОС для NanoPi R28S (1 ГБ ОЗУ)

Лёгкая собственная Linux-система на базе **Alpine Linux v3.23 (`aarch64`)**, облегчённого ядра **Linux `6.18.67-r28s`**, **U-Boot `2026.10`**, единой веб-панели на **Go 1.25 (`r28s-webui`)**, нативного **Zapret (`nfqws v72.13`)** и песочницы **Android APK (`Redroid` + `microG`)**.

## Основные возможности
- **Минимальное потребление ОЗУ:** база системы + веб-панель занимает ~40–60 МБ ОЗУ, настроен сжатый своп `zram0` (640 МБ, `zstd`), `r28s-webui` защищён от OOM (`oom_score_adj=-900`).
- **Облегчённое ядро Linux `6.18.67-r28s`:** вырезаны лишние ARM-платформы, GPU/DRM, звук, ТВ-тюнеры и серверные сетевые карты; включены `binderfs`, `zram`, `nftables`, `NFQUEUE`, `IPVS`, `PHYSDEV`, `REDIRECT`, `TCPMSS`, `NF_TABLES_BRIDGE`, `NFT_FIB_IPV6`, `BRIDGE_VLAN_FILTERING`, `FW_LOADER_COMPRESS_ZSTD` (прошивка RTL8168H), патч `0011-r28s-gmac1-phy-reset.patch` (`&gmac1` / RTL8211F), `amneziawg.ko` и драйвер Wi-Fi 6 **`aic8800` (SDIO)**.
- **VPN Клиент и антизависание:**
  - `sing-box 1.12` (`VLESS`, `VMess`, `Trojan`, `Shadowsocks`, `Hysteria2`, `TUIC`, `WireGuard`, `SOCKS5`, `HTTP`, пакетный импорт ссылок и подписок);
  - **WireGuard**, **AmneziaWG** (`amneziawg.ko` + нативные musl `awg`/`awg-quick` + userspace fallback `amneziawg-go`), **OpenVPN**;
  - `rp_filter=2`, `src_valid_mark=1`, современный формат конфига `sing-box 1.12`, предпроверка `sing-box check`, изолированный запуск через `start-stop-daemon` и автооткат при сбое;
  - автовыбор `urltest`, параллельный `ping-all`, **Kill Switch**, выборочный роутинг по устройствам LAN (*Per-Device Split Tunneling*), GeoSite/GeoIP пресеты, живой мониторинг RX/TX, проверка внешнего IP и автозапуск (`r28s-vpn`).
- **Фильтры рекламы для VPN:** вкладка с `.srs`-наборами (`Ads`, `AdGuard`, `Telemetry`, `Windows Spy`, `Porn`, `Social`), резервными правилами и интеграцией с `dnsmasq` для WireGuard / AmneziaWG / OpenVPN.
- **Нативный Zapret (`nfqws v72.13`):** собирается под musl с fake-пакетами (`/usr/local/share/zapret/fake`), управляется из WebUI (запуск/остановка/перезапуск/логи), автозапуск `r28s-zapret` и таблица `nftables` (`queue num 200 bypass`).
- **APK / Android VPN Sandbox (`Redroid` + `microG` + авто-Docker) — офлайн из коробки (v2.1.0):**
  - встроенный офлайн-образ `redroid/redroid:11.0.0-latest` (`tar.zst`) и `microG` (`GmsCore` + `FakeStore`) прямо в прошивке — не требуют WAN, Docker Hub или GitHub (работает при белых списках; отключается флагом `bundle_android` в Actions);
  - автоматический самовосстанавливающийся Docker на чистом **`cgroups v2`** (`r28s-docker-auto` + `r28s-dockerctl ensure`: ремонт `daemon.json`, stale PID/сокетов, модулей ядра, `local-kv.db` и фоновый импорт встроенного образа после старта);
  - запуск контейнера по требованию или автоматически при установке/запуске APK (в выключенном состоянии ест 0 МБ ОЗУ; `androidboot.use_memfd=true`, ручные настройки образа и Docker убраны в «Расширенные настройки»);
  - установка **`microG`** в 1 клик (офлайн);
  - загрузка `.apk` перетаскиванием в браузер с живым прогресс-баром, процентами, таймером и пошаговыми индикаторами этапов (v2.1.1), список установленных приложений (Открыть / Удалить);
  - лёгкий встроенный экран Android в браузере (клики, свайпы, ввод текста, кнопки Назад/Домой/Окна);
  - автоперехват `tun0` и переключатель **«Пускать трафик домашней сети через Android VPN»** (вся сеть или выбранные IP).
- **Wi-Fi 6 из коробки, интерактивная схема и USB-хабы:**
  - точка доступа **`R28S-Router`** / **`r28s123456`** (2.4 GHz, 802.11n, 20 MHz, канал 6, WPA2-PSK, `hostapd 2.11`);
  - интерактивная SVG-схема NanoPi R28S, автоопределение портов по драйверу (`r28s-ifmap`), тонкие настройки радио и сканер эфира, поддержка USB-хабов (`lsusb`, `usb-modeswitch`).
- **Классический рабочий стол, закреплённая панель и мастер первого запуска:**
  - в классическом режиме левое меню закреплено по высоте окна (`100dvh`) и не прокручивается вместе с правой панелью контента;
  - 4-шаговое окно преднастроек при первом входе (язык, выбор оболочки **Рабочий стол** / **Классическая панель**, имя хоста, часовой пояс, WAN/Wi-Fi, пароль, IPS/AdBlock);
  - переключение между оболочками в 1 клик в любой момент;
  - оконный менеджер, меню «Пуск», панель задач, трей, ярлыки и файлы `/root/Desktop`, 6 обоев + загрузка своих;
  - встроенные **Проводник** (с монтированием USB в `/mnt/usb`), **Блокнот**, живой PTY **Веб-терминал**, **Диспетчер задач** (процессы + OpenRC-сервисы) и **Настройки**.
- **Безопасность, диагностика и 10 языков:**
  - `nftables`, NAT, проброс портов, `dnsmasq` (DHCP + DNS + AdBlock + `dnsmasq --test` с откатом), кастомный `r28s-udhcpc-script`, PPPoE, QoS (`tc`/`CAKE`), провайдеры IDS/IPS (с явным режимом редактирования и зонами `WAN`/`LAN`/`VPN`), редактируемые **пользовательские IP-блоклисты (URL)** и ручной CIDR-список;
  - 10 языков интерфейса (`RU`, `EN`, `ZH`, `ES`, `DE`, `FR`, `PT`, `IT`, `TR`, `JA`);
  - единые анимированные прогресс-бары (v2.1.2) — верхний глобальный индикатор и встроенные панели прогресса/таймера/XHR-загрузки во всех разделах (VPN, Zapret, Wi-Fi, AdBlock, IPS/IP-блоклисты, диагностика, Docker, бэкапы, мастер настройки, Проводник, обои, Диспетчер задач);
  - исправления v2.1.3: BusyBox `mktemp`, маршрутизация/DNS/протоколы `sing-box 1.12` (`gvisor`, без само-маскарадинга `tun0`, WireGuard `endpoints`, Reality `utls` + `xudp`, WS `?ed=`), POSTNAT Zapret (`srcnat + 1` / `dstnat - 1`, `notrack`, `--hostlist` на каждый `--new`-профиль, пресет `youtube-no-quic`);
  - исправления v2.1.4: устранение скрытых ошибок HTTP 500 в Android/WebUI (`HOME=/root` для `adb`, FD-безопасный `adb start-server`, быстрый `status` через `cgroup v2`, BusyBox `df_free_mb`, fallback-запуск приложений `monkey` → `am start`, повтор `adb install` без `-g`, диагностика ошибок `microG`/таймаутов);
  - исправления v2.1.5: удалён блокирующий `docker system df` из статуса Docker, hardened `r28s-sysinfo` (BusyBox `df -k`, `jq`-leases, без `rc-service` форков), один объединённый `adb shell` в `r28s-androidctl status`, `nice`/`ionice` + `sleep 15` для офлайн-предзагрузки, гарантированный `PATH` и логирование `[500]` в `webui.err`;
  - исправления v2.1.6: исправление `invalid diffID` (`skopeo` + проверка слоёв + round-trip `docker load` + `.sha256`), защита от `read-only` ФС (`timeout 300 resize2fs`, `commit=15`, fallback APK в `/tmp`), детальный прогресс распаковки (МБ, скорость, ETA), авто-пробуждение ADB (`adb_wake` + keepalive 15 с), кнопка «Установить/переустановить систему», убран дублирующий прогресс-бар и переименовано в «Установка APK»;
  - бэкап/восстановление (`r28s-backup`, включая `/etc/amnezia` и перезапуск сервисов), диагностика в WebUI (`ping`, `mtr`, `dig`, Wake-on-LAN, `conntrack`, `hw`, `services`, `netinfo`, `nft`, `sbcheck`, `modules`, `mem`) и консольные утилиты (`htop`, `iftop`, `iptraf-ng`, `tcpdump`, `iperf3`, `nmap`, `tmux`, `mc`).

> **Важно про `microG` и `signature spoofing`:** стоковый образ `redroid/redroid:11.0.0-latest` не всегда содержит патч `FAKE_PACKAGE_SIGNATURE`. Вкладка **APK / Android VPN** честно показывает статус `signature_spoofing` (`granted` / `supported_not_granted` / `missing_rom_patch`). Если какому-то APK нужен именно `signature spoofing`, в поле образа можно указать совместимый пользовательский образ Redroid с поддержкой Magisk/FakeGApps.

## Скрипты сборки (`custom-os/scripts/`)
1. `01-build-uboot.sh` — сборка U-Boot `2026.10` с патчами RK3528/R28S.
2. `02-build-kernel.sh` — сборка облегчённого Linux `6.18.67-r28s` + `amneziawg.ko` + `aic8800` (SDIO).
3. `02b-fetch-android-bundle.sh` — загрузка и проверка офлайн-бандла `redroid/redroid:11.0.0-latest` (`arm64`, `tar.zst`) и APK `microG` для вшивания в образ.
4. `03-build-webui.sh` — тесты (`go vet` + `go test`) и статическая сборка ARM64 `r28s-webui` и `amneziawg-go`.
5. `04-build-rootfs-image.sh` — сборка Alpine `v3.23` rootfs, компиляция `nfqws v72.13` и musl `awg`/`awg-quick` в chroot, встраивание офлайн-бандла Android/`microG`, сборка BusyBox `initrd.img`/`uInit`, запись U-Boot @32 KiB и сжатие `.img.xz`.
6. `05-verify-image.sh` — 13 автоматических read-only проверок готового образа (включая целостность встроенного Redroid + `microG`).

## Первый вход после прошивки
1. Запишите `r28s-os-2.1.6-nanopi-r28s-aarch64.img.xz` на microSD через **Rufus** / **balenaEtcher** / **Raspberry Pi Imager**.
2. Вставьте карту в NanoPi R28S (LAN-порт — `eth1`, WAN-порт — `eth0`). При первом запуске `r28s-firstboot` автоматически расширит раздел rootfs на всю карту.
3. Откройте в браузере: `http://192.168.10.1`
   - Логин: `admin`
   - Пароль по умолчанию: `r28s-admin` *(сразу смени во вкладке «Система»!)*
4. Wi-Fi из коробки: SSID **`R28S-Router`**, пароль **`r28s123456`**.
5. SSH: `ssh root@192.168.10.1` (без пароля; можно задать командой `passwd`), UART0: `1500000 8N1` (авто-вход `root` без пароля).

## Сборка в GitHub Actions
В репозитории настроен workflow **Build R28S-OS Custom Router (Alpine + WebUI + APK Sandbox)** (`.github/workflows/build-r28s-custom-os.yml`) на нативных ARM64-раннерах `ubuntu-24.04-arm`:
- первая сборка с нуля: **~15–20 мин**;
- повторные сборки (с кэшем U-Boot и ядра): **~2–4 мин**.
