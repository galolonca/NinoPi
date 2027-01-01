# R28S-OS v2.1.6 — кастомная роутерная ОС для NanoPi R28S

Облегчённая автономная роутерная операционная система для **FriendlyElec NanoPi R28S (Rockchip RK3528A, 1 ГБ ОЗУ)** на базе **Alpine Linux v3.23 (`aarch64`)**, оптимизированного ядра **Linux `6.18.67-r28s`**, **U-Boot `2026.10`** и единой веб-панели на **Go 1.25** (`r28s-webui`).

> **Стек:** Alpine Linux `v3.23` (`aarch64`) • Linux `6.18.67-r28s` • U-Boot `2026.10` • Go `1.25` (`r28s-webui`) • `sing-box 1.12` • `nfqws v72.13` • Docker (`cgroups v2`) + Redroid (`microG`) • AIC8800D80 Wi-Fi 6.

---

## Основные возможности

### Оптимизация под 1 ГБ ОЗУ и железо NanoPi R28S
- **Низкое потребление памяти:** базовая система + веб-панель занимают ~40–60 МБ ОЗУ, включён сжатый своп `zram0` (640 МБ, `zstd`), `r28s-webui` защищён от OOM (`oom_score_adj=-900`).
- **Облегчённое ядро `6.18.67-r28s`:** вырезаны лишние ARM-платформы, GPU/DRM, звук, ТВ-тюнеры и неиспользуемые драйверы; включены `binderfs`, `zram`, `nftables`, `NFQUEUE`, `IPVS`, `PHYSDEV`, `REDIRECT`, `TCPMSS`, `NF_TABLES_BRIDGE`, `NFT_FIB_IPV6`, `BRIDGE_VLAN_FILTERING` и `CGROUP_BPF`.
- **Аппаратные фиксы R28S:**
  - патч `0011-r28s-gmac1-phy-reset.patch` (корректный `reset-gpio` для LAN PHY RTL8211F на `&gmac1`);
  - `CONFIG_FW_LOADER_COMPRESS` + `CONFIG_FW_LOADER_COMPRESS_ZSTD` (устранена ошибка загрузки прошивки WAN RTL8168H `rtl8168h-2.fw.zst`);
  - драйверы **AIC8800D80 SDIO Wi-Fi 6** (`aic8800_bsp`, `aic8800_fdrv`) и **`amneziawg.ko`**;
  - автоопределение интерфейсов по драйверу (`r28s-ifmap`: `r8169` → WAN, `rk_gmac-dwmac` → LAN);
  - неинтерактивное расширение раздела при первом запуске (`r28s-firstboot` через `sfdisk --no-reread --force -N 2` + `partx -u` + `resize2fs`).

### VPN Клиент (максимальная скорость и стабильность)
- **Поддерживаемые протоколы:** `sing-box 1.12` (`VLESS`, `VMess`, `Trojan`, `Shadowsocks`, `Hysteria2`, `TUIC`, `WireGuard`, `SOCKS5`, `HTTP`, пакетный импорт ссылок и подписок), **WireGuard**, **AmneziaWG** (`amneziawg.ko` + нативные musl `awg`/`awg-quick` + userspace fallback `amneziawg-go`) и **OpenVPN**.
- **Маршрутизация и отказ от зависаний:**
  - `rp_filter=2` и `src_valid_mark=1` в `sysctl` и `r28s-fwapply`;
  - современный конфиг `sing-box 1.12` (`type: https/udp`, `default_domain_resolver`, `route_exclude_address`, `action: sniff/hijack-dns/reject`);
  - предпроверка `sing-box check`, изолированный запуск через `start-stop-daemon` и автоматический откат при сбое;
  - валидация `Jmin <= Jmax` для AmneziaWG и отсутствие блокирующего `s.mu.Lock()` на сетевых/shell-операциях в WebUI.
- **Функционал:** автовыбор `urltest`, параллельный `ping-all`, **Kill Switch**, выборочный роутинг по устройствам LAN (*Per-Device Split Tunneling*), пресеты GeoSite/GeoIP, живой мониторинг RX/TX, проверка внешнего IP и автозапуск после перезагрузки (`r28s-vpn`).

### Фильтры рекламы для VPN
- Отдельная вкладка в разделе VPN Клиента с готовыми `.srs`-наборами (`Ads`, `AdGuard`, `Telemetry`, `Windows Spy`, `Porn`, `Social`), резервными встроенными правилами и интеграцией с `dnsmasq` для WireGuard / AmneziaWG / OpenVPN.

### Нативный Zapret (`nfqws v72.13`)
- Собирается под musl прямо в образ вместе с набором fake-пакетов (`/usr/local/share/zapret/fake`).
- Управление запуском/остановкой/перезапуском и просмотром логов прямо из WebUI, сервис автозапуска `r28s-zapret` и отдельная таблица `nftables` (`queue num 200 bypass`).

### Android APK Песочница (`Redroid` + `microG` + авто-Docker) — офлайн из коробки (NEW v2.1.0)
- **Полностью офлайн:** образ **`redroid/redroid:11.0.0-latest`** (arm64, `.tar.zst`) и APK **`microG` (GmsCore + FakeStore Companion)** вшиваются прямо в прошивку (WAN и доступ к Docker Hub / GitHub не требуются — работает даже при белых списках).
- **Автоматический самовосстанавливающийся Docker:** чистый `cgroups v2` (`cgroup_no_v1=all`, единый `containerd`, `firewall-backend: iptables`), служба **`r28s-docker-auto`** и `r28s-dockerctl ensure` автоматически чинят `daemon.json`, stale PID/сокеты, модули ядра и `local-kv.db`, а после первой загрузки распаковывают встроенный образ Android в Docker.
- Запуск контейнера по требованию или автоматически при установке/запуске APK (0 МБ ОЗУ в простое; `androidboot.use_memfd=true`, ручные настройки образа/Docker спрятаны в блок «Расширенные настройки»).
- Установка **`microG`** в 1 клик (офлайн) с честной индикацией статуса `signature_spoofing`.
- Загрузка `.apk` через браузер, список приложений (Запуск / Удаление), лёгкий встроенный экран Android (клики, свайпы, ввод текста, системные кнопки).
- **Живой прогресс запуска и установки APK (v2.1.1):** анимированный прогресс-бар, спиннер, таймер, проценты и пошаговые индикаторы этапов (`Docker → Образ → Запуск Android → Готов` и `Передача APK → Запуск Android → Установка → Готово`) с реальным прогрессом загрузки файла через `XMLHttpRequest`.
- Автоперехват `tun0` и маршрутизация трафика домашней сети через Android VPN (вся сеть или выбранные IP).

### Интерактивная схема платы, Wi-Fi 6 и USB-хабы
- **Интерактивная SVG-схема NanoPi R28S** во вкладке «Сеть и Файрвол» — выбор портов WAN, LAN, Wi-Fi, USB-C и SD с мгновенным переходом к их настройкам.
- **Wi-Fi 6 включён из коробки:** точка доступа **`R28S-Router`** / пароль **`r28s123456`** (2.4 GHz, 802.11n, 20 MHz, канал 6, WPA2-PSK, `hostapd 2.11` без конфликтующих `wps_state=0` и обязательного PMF).
- Тонкие настройки радио (диапазон, стандарт, канал, ширина, страна, мощность, шифрование, PMF, скрытая сеть, изоляция клиентов, MAC-фильтр, сканер эфира).
- Поддержка **USB-хабов** и отображение подключённых устройств (`lsusb`, `usb-modeswitch`).

### Классический рабочий стол, закреплённая панель и мастер первого запуска (NEW v2.0–2.1)
- **Закреплённая боковая панель в классическом режиме (v2.1.0):** левое меню зафиксировано по высоте экрана (`100dvh`) с независимой прокруткой, скроллбар контента у правого края окна и автосброс скролла вверх при переключении вкладок.
- **Мастер первоначальной настройки:** при первом входе автоматически открывается 4-шаговое окно преднастроек (выбор языка из 10, **Рабочий стол** vs **Классическая панель**, имя хоста, часовой пояс, режим WAN/Wi-Fi, опциональный пароль и защита IPS/AdBlock); всегда можно пропустить или открыть повторно.
- **Переключение оболочек на лету:** кнопка **«Рабочий стол»** в боковой панели и кнопка **«Панель»** в меню «Пуск» / трее — без перезагрузки и потери настроек.
- **Оконный менеджер и значки `/root/Desktop`:** перетаскивание, изменение размера, свернуть/развернуть, панель задач, меню «Пуск» с поиском, системный трей (CPU/RAM/VPN/часы), контекстное меню, ярлыки (`.r28s.json`), 6 встроенных обоев + загрузка своих (PNG/JPG/WEBP).
- **Встроенные приложения рабочего стола:**
  - **Проводник** (полный CRUD по ФС, загрузка/скачивание, ярлыки, монтирование USB-накопителей в `/mnt/usb`);
  - **Блокнот** (текстовый редактор с `Ctrl+S`);
  - **Веб-терминал** (живой PTY `bash` поверх SSE с ANSI-цветами и быстрыми командами);
  - **Диспетчер задач** (процессы с завершением + управление сервисами OpenRC);
  - **Настройки рабочего стола** (обои, цвет акцента, размер значков, часовой пояс, переключение оболочки).

### Безопасность (в стиле IPFire)
- Фаервол `nftables`, NAT, проброс портов, защита от SYN-flood / portscan / brute-force, GeoBlock, **редактируемые IP-блоклисты** (встроенные IPFire + пользовательские URL-списки + ручной CIDR-редактор), DNSBL/AdBlock.
- Выбор провайдеров **IDS/IPS** (Emerging Threats и др., удобное редактирование с подсветкой и отменой, понятные зоны `WAN`/`LAN`/`VPN`), безопасные лимиты для 1 ГБ ОЗУ и сохранение старых списков при сбое обновления.
- Кастомный `r28s-udhcpc-script` (не затирает `/etc/resolv.conf`) и проверка `dnsmasq --test` перед перезапуском с откатом.

### Диагностика, бэкапы и 10 языков
- Полная локализация WebUI на **10 языков**: `RU`, `EN`, `ZH`, `ES`, `DE`, `FR`, `PT`, `IT`, `TR`, `JA`.
- **Единые прогресс-бары во всей системе (v2.1.2):** тонкий глобальный индикатор сверху окна для всех запросов к роутеру, а также встроенные полосы прогресса с процентами, таймером и реальным `XMLHttpRequest`-прогрессом загрузки файлов (VPN-профили, подписки, Zapret, фильтры рекламы, GeoIP/IPS/DNSBL, сеть/Wi-Fi, AdBlock, диагностика, Docker, бэкап, мастер настройки, Проводник, обои и Диспетчер задач).
- **Исправления Android, VPN и Zapret (v2.1.3):**
  - устранена ошибка BusyBox `mktemp: : Invalid argument` в `r28s-androidctl` и `r28s-vpnctl` (плюс регресс-проверка в Check 10);
  - исправлена маршрутизация `sing-box 1.12` (стек `gvisor` по умолчанию, отказ от само-маскарадинга `tun0`, ранний forward-allow перед `INVALID`, исключение резолвленных IPv4 серверов VPN из TUN, WAN DHCP DNS через `/run/r28s-wan-dns`, `dns-remote` по TCP/53, `endpoints` для WireGuard, нормализация `xtls-rprx-vision-udp443`, `xudp`, `utls` для Reality по умолчанию, WS `?ed=`, сброс кэша `dnsmasq`);
  - исправлен **Zapret (`nfqws v72.13`)**: перенос `nftables` на POSTNAT (`srcnat + 1` / `dstnat - 1`) + `output_raw notrack`, инъекция `--hostlist` в каждый `--new`-профиль (кроме голоса Discord `50000-50100`), исключение IP VPN-серверов, расширенный список доменов видео YouTube (`yt3.ggpht.com`, `youtube-nocookie.com`, `jnn-pa.googleapis.com` и др.), `multisplit + seqovl` и пресет **`youtube-no-quic`**.
- **Устранение скрытых ошибок HTTP 500 в Android / WebUI (v2.1.4):**
  - явный `HOME=/root` для `adb` и запуск `adb start-server` с закрытием FD `3..9` (не удерживает пайпы Go под OpenRC);
  - быстрый `status` через `cgroup v2 memory.current` + таймауты для `docker`/`adb`, `df_free_mb` с fallback для BusyBox, UTF-8-безопасный хвост логов и увеличенные таймауты WebUI (`25с` на `status`, `6 мин` на HTTP-ответ);
  - реальный вывод ошибок и fallback-запуск в `launch-apk` (`monkey` → `resolve-activity` + `am start` → `monkey`), `install-microg` и `install-apk` (повтор без `-g`, BusyBox-безопасный diff пакетов без `comm`/`/dev/fd`), понятные сообщения при таймауте/пустом ответе вместо `[object Object]` и пустого `500`.
- **Ускорение и защита статусов `/api/sysinfo`, `/api/docker/status`, `/api/android/status` (v2.1.5):**
  - удалён блокирующий `docker system df` из `r28s-dockerctl status` (заменён мгновенным `df -m`), убраны медленные `rc-service`/`rc-update` форки;
  - в `r28s-sysinfo` заменён `df -Pk /` на BusyBox-безопасный `df -k /`, санитизация всех чисел и `basename`, безопасная сборка `leases` через `jq -cn`, мгновенные проверки `/run/openrc/started/*` + `pgrep`;
  - в `r28s-androidctl status` 5 отдельных `adb shell` заменены одним запросом (<8с в худшем случае), `docker info`+`inspect` объединены, предзагрузка образа отложена (`sleep 15`) и запускается с `ionice -c 3 nice -n 19`;
  - гарантирован `PATH` (`/usr/local/sbin:...`) и `HOME=/root` в `r28s-webui` и `childEnvWithHome()`, логирование `[500]` в `/var/log/r28s/webui.err` и постоянный баннер ошибки загрузки в UI.
- **Android: исправление `diffID`, `read-only` ФС, авто-пробуждение ADB и детальный прогресс (v2.1.6):**
  - `02b-fetch-android-bundle.sh`: сборка через `skopeo` (`docker-archive`), полная проверка `diffID` каждого слоя, реальный round-trip тест `docker load` и генерация `.sha256` (проверяется в Check 13 и на роутере);
  - защита от `read-only file system`: `commit=15` в `/etc/fstab`, `timeout 300 resize2fs` + `sync` в `r28s-firstboot`, авто-`remount,rw /` и fallback загрузки APK в `/tmp/r28s-apks` (`tmpfs`), индикатор `rootfs_ro` в панели;
  - детальный живой прогресс распаковки образа (`МБ / всего МБ`, скорость `МБ/с`, ETA, этапы `verify` / `import` / `commit`), авто-очистка кэша + повтор и WAN fallback при сбое `docker load`;
  - авто-пробуждение `ADB` (`adb_wake`: reconnect → рестарт `adbd` → рестарт `adb server`), отключение Doze/sleep и `oom_score_adj=-500`, периодический keepalive каждые 15 с в `r28s-vpn-watch-loop`;
  - UI: кнопка **«Установить/переустановить систему»** (образ + контейнер + `microG`), кнопки **«Разбудить ADB»** / **«Установить microG»** в расширенных настройках, карточка переименована в **«Установка APK»**, дублирующий прогресс-бар удалён.
- Бэкап и восстановление конфигов (`r28s-backup`, включая `/etc/amnezia`, правила и перезапуск сервисов).
- Инструменты диагностики в WebUI: `ping`, `mtr`, `dig`, Wake-on-LAN, `conntrack`, а также 7 read-only проверок (`hw`, `services`, `netinfo`, `nft`, `sbcheck`, `modules`, `mem`).
- Предустановленные консольные утилиты: `htop`, `iftop`, `iotop`, `iptraf-ng`, `tcpdump`, `iperf3`, `nmap`, `fping`, `whois`, `curl`, `wget`, `jq`, `tmux`, `mc`, `vim`, `nano`, `rsync`.

---

## Прошивка и первый вход

1. Скачайте **`r28s-os-2.1.6-nanopi-r28s-aarch64.img.xz`** из артефактов GitHub Actions или раздела **Releases**.
2. Запишите образ на microSD (Raspberry Pi Imager, balenaEtcher, Rufus в режиме DD или `dd if=... of=/dev/sdX bs=4M status=progress conv=fsync`).
3. Подключите кабели:
   - **LAN (`eth1`):** `192.168.10.1/24` (DHCP-сервер раздаёт `192.168.10.100–240`);
   - **WAN (`eth0`):** DHCP.
4. Подключение к системе:
   - **WebUI:** `http://192.168.10.1` — логин **`admin`**, пароль **`r28s-admin`** *(рекомендуется сразу сменить во вкладке «Система»)*;
   - **Wi-Fi (из коробки):** SSID **`R28S-Router`**, пароль **`r28s123456`**;
   - **SSH:** `ssh root@192.168.10.1` (без пароля; можно задать командой `passwd`);
   - **UART0 (отладочный USB-C):** `1500000 8N1` (автологин `root`).

---

## Сборка в GitHub Actions

Основной workflow: **`.github/workflows/build-r28s-custom-os.yml`** (**Build R28S-OS Custom Router (Alpine + WebUI + APK Sandbox)**) на нативном ARM64-раннере **`ubuntu-24.04-arm`** (без эмуляции QEMU).

1. Откройте **Actions** → **Build R28S-OS Custom Router (Alpine + WebUI + APK Sandbox)** → **Run workflow** на ветке **`main`**.
2. Параметры запуска:
   - `build_amneziawg` (`true`) — сборка ядерного модуля `amneziawg.ko`;
   - `build_aic8800` (`true`) — сборка SDIO Wi-Fi 6 драйвера AIC8800D80;
   - `skip_cache` (`false`) — принудительная пересборка кэшированных U-Boot и ядра;
   - `xz_level` (`3`) — уровень сжатия `.img.xz` (`1–9`);
   - `publish_release` (`false`) — публикация результата в GitHub Releases.
3. Время сборки:
   - с нуля (без кэша): **~15–20 минут**;
   - повторные сборки (с кэшем U-Boot и ядра): **~2–4 минуты**.
4. Готовый образ проходит **12 автоматических read-only проверок** (`custom-os/scripts/05-verify-image.sh`): разметка диска, U-Boot @32 KiB, магии `Image`/`DTB`/`boot.scr`/`uInit`/`initrd`, конфигурация ядра, бинарник `r28s-webui`, системные утилиты, OpenRC runlevels, LF и права скриптов (без регрессий), модули/прошивка `aic8800`, нативные musl-бинарники `nfqws` и `awg`.
5. Артефакт `r28s-os-nanopi-r28s-<N>` содержит `.img.xz`, `.sha256`, `verify-r28s-os.log`, `r28s-webui`, `kernel.config` и `oot-modules.txt`.

---

## Структура репозитория

```text
.
├── .github/workflows/
│   ├── build-r28s-custom-os.yml     # Основная сборка R28S-OS (ARM64 native)
│   ├── build-r28s.yml               # Legacy: delta-сборка IPFire 2.29
│   └── build-full-ipfire-arm64.yml  # Legacy: полная сборка IPFire 2.29
├── custom-os/
│   ├── config/                      # Конфиги загрузки (boot.cmd) и фрагмент/патчи ядра
│   ├── overlay/                     # Системный оверлей Alpine (init.d, sbin, sysctl, docker, default config)
│   ├── scripts/
│   │   ├── 01-build-uboot.sh        # Сборка U-Boot 2026.10 для RK3528/R28S
│   │   ├── 02-build-kernel.sh       # Сборка Linux 6.18.67-r28s + amneziawg.ko + aic8800
│   │   ├── 03-build-webui.sh        # Тесты и статическая сборка Go r28s-webui + amneziawg-go
│   │   ├── 04-build-rootfs-image.sh # Сборка Alpine v3.23 rootfs, zapret nfqws, musl awg, initrd и .img.xz
│   │   └── 05-verify-image.sh       # 12 read-only проверок готового образа
│   └── webui/                       # Исходники Go-бэкенда и встроенного SPA (10 языков)
├── patches/                         # Базовые патчи U-Boot 2026.10 и Linux 6.18.67
├── configs/, ipfire-assets/, scripts/, build-all.sh  # Legacy-инструменты IPFire 2.29
└── README.md
```

---

## Дополнительные (Legacy) сборки IPFire 2.29

В репозитории сохранены прежние скрипты и workflow'ы для сборки классического **IPFire 2.29 (Core 207)** под NanoPi R28S:
- `.github/workflows/build-r28s.yml` — delta-сборка поверх официального `aarch64`-образа IPFire (`build-all.sh`, `scripts/`, `ipfire-assets/`, `configs/`).
- `.github/workflows/build-full-ipfire-arm64.yml` — полная нативная ARM64-сборка IPFire 2.29 с чекпоинтами.
