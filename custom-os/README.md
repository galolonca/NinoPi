# R28S-OS — кастомная роутерная ОС для NanoPi R28S (1 ГБ ОЗУ)

Лёгкая собственная Linux-система на базе **Alpine Linux v3.23 (aarch64)** + **облегчённое ядро Linux 6.18.67** (только драйверы RK3528A/NanoPi R28S + `binderfs` + `zram` + `nftables` + `WireGuard` + опционально `amneziawg.ko` и `aic8800` Wi-Fi 6) + **единая веб-панель на Go (~10–15 МБ ОЗУ)** + **песочница Android APK (`Redroid`) с установкой заглушки `microG` в 1 клик**.

## Основные возможности
- **Минимальное потребление ОЗУ:** база системы + веб-панель занимает ~40–60 МБ ОЗУ, настроен сжатый своп `zram0` (640 МБ, `zstd`), веб-панель защищена от OOM (`oom_score_adj=-900`).
- **Обрезанное ядро Linux 6.18.67-r28s:** вырезаны лишние ARM-платформы, GPU/DRM, звук, ТВ-тюнеры, RAID/SCSI/SATA и серверные сетевые карты.
- **APK / Android VPN Sandbox (вкладка в веб-панели):**
  - запуск контейнера `redroid/redroid:11.0.0-latest` по требованию (в выключенном состоянии ест 0 МБ ОЗУ);
  - установка **`microG` (GmsCore + FakeStore Companion)** в 1 клик (~30–50 МБ вместо 300–400 МБ настоящих Google-сервисов);
  - загрузка `.apk` перетаскиванием в браузер, список установленных приложений (Открыть / Удалить);
  - лёгкий встроенный экран Android в браузере (клики, свайпы, ввод текста, кнопки Назад/Домой/Окна);
  - авто-перехват `tun0` и переключатель **«Пускать трафик домашней сети через Android VPN»** (вся сеть или выбранные IP).
- **Нативные VPN (максимальная скорость):** WireGuard, AmneziaWG (если модуль собрался на ядре 6.18), `sing-box` (VLESS / Reality / Outline / Hysteria2), OpenVPN.
- **Сеть, безопасность и утилиты (в духе IPFire):** `nftables`, NAT, проброс портов, `dnsmasq` (DHCP + DNS + AdBlock), Wi-Fi AP (`hostapd`), PPPoE, QoS (`tc`/`CAKE`), бэкап/восстановление, диагностика (`ping`, `mtr`, `dig`, Wake-on-LAN), логи, `conntrack`, `htop`, `iftop`, `iptraf-ng`, `tcpdump`, `iperf3`, `nmap`, `tmux`, `mc`, `usb_modeswitch`.

> **Важно про `microG` и `signature spoofing`:** стоковый образ `redroid/redroid:11.0.0-latest` не всегда содержит патч `FAKE_PACKAGE_SIGNATURE`. Вкладка **APK / Android VPN** честно показывает статус `signature_spoofing` (`granted` / `supported_not_granted` / `missing_rom_patch`). Если какому-то APK нужен именно `signature spoofing`, в поле образа можно указать совместимый пользовательский образ Redroid с поддержкой Magisk/FakeGApps.

## Первый вход после прошивки
1. Запиши `r28s-os-1.0.0-nanopi-r28s-aarch64.img.xz` на microSD через **Rufus** / **BalenaEtcher** / **Raspberry Pi Imager**.
2. Вставь карту в NanoPi R28S (LAN-порт — `eth1`, WAN-порт — `eth0`).
3. Открой в браузере: `http://192.168.10.1`
   - Логин: `admin`
   - Пароль по умолчанию: `r28s-admin` *(сразу смени во вкладке «Система»!)*
4. SSH: `ssh root@192.168.10.1` (без пароля; можно задать командой `passwd`), UART0: `1500000 8N1` (авто-вход `root` без пароля).

## Сборка в GitHub Actions
В репозитории настроен workflow **Build R28S-OS Custom Router (Alpine + WebUI + APK Sandbox)** (`.github/workflows/build-r28s-custom-os.yml`) на нативных ARM64-раннерах `ubuntu-24.04-arm`:
- первая сборка с нуля: **~15–25 мин**;
- повторные сборки (с кэшем U-Boot и ядра): **~4–7 мин**.
