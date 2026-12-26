# Сборка образа IPFire 2.29 для NanoPi R28S (Вариант 6 — Delta Build)

Готовый автономный набор скриптов для быстрой **нативной x86_64 кросс-сборки** образа IPFire 2.29 (Core 207) под **FriendlyElec NanoPi R28S (Rockchip RK3528A)** поверх официального `aarch64`-образа IPFire.

## Почему это занимает ~20–40 минут вместо 2 недель

В проекте для NanoPi R28S изменены **только загрузчик (U-Boot 2026.10), ядро Linux 6.18.67 (DT/USB-PHY патч + `CONFIG_MMC_SDHCI_OF_DWCMSHC=m`) и скрипт сборки образа**. Все ~750 userspace-пакетов идентичны официальному образу IPFire 2.29 `aarch64`.

Этот набор:
1. Нативно на x86_64 кросс-компилирует **U-Boot 2026.10** (`nanopi-zero2-rk3528_defconfig` + 9 проверенных патчей + зафиксированные `rkbin` BL31/TPL).
2. Нативно на x86_64 кросс-компилирует **Linux 6.18.67-ipfire** (`Image` + подписанные и stripped-модули `INSTALL_MOD_STRIP=1` + все `.dtb`, включая `rockchip/rk3528-nanopi-r28s.dtb`).
3. Берёт **копию** официального `.img` / `.img.xz` (исходный файл не изменяется), подменяет ядро, модули, DTBs, пересобирает `initramfs` (`dracut` через `qemu-aarch64-static`) и `uInit` (нативный `mkimage`), обновляет `boot.scr`, `uEnv.txt`, `grub.cfg`, записывает `u-boot-rockchip.bin` по смещению **32 КиБ** и прогоняет **8 проверок готовности**.

> **Текущая сборка на 400 пакетов в `/root/ipfire-2.x` НЕ затрагивается.** Папка `D:\NanoPi\work\` тоже остаётся полностью нетронутой. Все временные файлы сборки создаются отдельно в `/root/r28s-delta-work` (на Linux ext4, а не на `/mnt/*`).

## Запуск в облаке через GitHub Actions (без Linux/WSL на своём ПК)

Репозиторий полностью автономен (~0,5 МБ): внутри уже лежат все базовые патчи IPFire (`ipfire-assets/`), патч R28S, 9 патчей U-Boot 2026.10, логотип и `boot.cmd`. Исходники Linux, U-Boot, `rkbin` и официальный `.img.xz` раннер GitHub скачает сам и проверит SHA-256/BLAKE2b.

1. Создайте пустой репозиторий на GitHub (публичный или приватный; **без** README / `.gitignore` / лицензии).
2. Отправьте эту папку в ветку `main`:
   ```bash
   git remote add origin https://github.com/<USER>/<REPO>.git
   git push -u origin main
   ```
3. Откройте вкладку **Actions** → **Build NanoPi R28S IPFire Image** → **Run workflow**:
   * `base_url` — ссылка на официальный `aarch64` flash-образ (по умолчанию Core 207).
   * `xz_level` — степень сжатия итогового `.img.xz` (`3` — быстро, `6`/`8` — меньше размер).
   * `publish_release` — включите, если хотите получить прямую ссылку на скачивание в разделе **Releases**.
4. Через ~15–30 минут скачайте артефакт `ipfire-2.29-core207-nanopi-r28s-<N>` (внутри: `.img.xz`, `.sha256`, `.b2`, `u-boot-rockchip.bin`, `rk3528-nanopi-r28s.dtb` и полный лог `r28s-build.log`). При любой ошибке отдельный артефакт `r28s-build-log-<N>` всё равно загрузится.

## Полная сборка IPFire 2.29 с нуля (нативный ARM64, без QEMU)

Второй workflow **`.github/workflows/build-full-ipfire-arm64.yml`** (`Build FULL IPFire 2.29 aarch64 (Native ARM64)`) запускается на бесплатном нативном ARM64-раннере **`ubuntu-24.04-arm`** (4 vCPU, 16 ГБ RAM, без эмуляции QEMU):
* клонирует официальный `git.ipfire.org/pub/git/ipfire-2.x.git` точно на коммите `01770bfe3172`;
* накладывает свежий overlay из репозитория друга (`papasha1212/Adding-support-for-the-NanoPI-R28S-microcomputer-to-the-IPFire-system`, ветка `nanopi-r28s`);
* скачивает официальный предсобранный `aarch64`-тулчейн и запускает штатный `./make.sh build`;
* поддерживает автоматические **чекпоинты до 3 этапов подряд** (`stage-1` → `stage-2` → `stage-3`, по умолчанию `stage_budget_minutes=270`), чтобы обходить 6-часовой лимит одного job.

Параметры при запуске (**Actions → Build FULL IPFire 2.29 aarch64 (Native ARM64) → Run workflow**):
* `mode`: **`core-only`** (~555 системных пакетов + ядро + U-Boot + flash-образы R2S/R28S без 58 тяжёлых опциональных аддонов, `cdrom` и `core-updates`) или **`full`** (все 746 пакетов + все 190 аддонов + ISO + образы);
* `apply_r28s_boot_fixes`: `false` оставляет overlay друга 100% «как есть»; `true` добавляет `setenv console ttyS0,1500000n8`, `console=ttyS0,1500000n8` в `uEnv.txt` образа R28S и `$(MAKETUNING)` для R28S U-Boot;
* `stage_budget_minutes`: лимит минут на один этап до сохранения чекпоинта (по умолчанию `270`);
* `publish_release`: выложить готовые образы (`R2S` + `R28S`, `.b2`, `.sha256`, `u-boot-rockchip.bin`, `verify-r28s.log`) сразу в **Releases**.

## Что уже включено в папку

- `.github/workflows/build-r28s.yml` — быстрая облачная delta-сборка (`ubuntu-24.04`).
- `.github/workflows/build-full-ipfire-arm64.yml` — полная нативная ARM64-сборка IPFire с чекпоинтами (`ubuntu-24.04-arm`).
- `scripts/ci-full-ipfire-stage.sh` — раннер этапа полной сборки с чекпоинтами и проверкой образа.
- `ipfire-assets/` — базовые патчи ядра IPFire (`v4l-dvb`, `layer7`, `0001..0008`), `x509.genkey`, `ipfire_logo.ppm`, `boot.cmd`.
- `build-all.sh` — главный скрипт запуска всего пайплайна (включая `--clean-src` для экономии места на CI-раннерах).
- `scripts/common.sh` — версии, URL, проверенные SHA-256/BLAKE2b и общие функции (автопоиск уже скачанных архивов, безопасная обработка CRLF, восстановление `binfmt_misc`).
- `scripts/00-check-deps.sh` — проверка (и установка с `--install`) зависимостей хоста.
- `scripts/01-build-uboot.sh` — сборка U-Boot 2026.10 и проверка FIT (`zero2` + `r28s`).
- `scripts/02-build-kernel.sh` — сборка Linux 6.18.67-ipfire (все патчи IPFire в порядке `lfs/linux`, без дублирования `0009-*.patch`, с `INSTALL_MOD_STRIP=1` для сохранения подписей `CONFIG_MODULE_SIG_FORCE=y`).
- `scripts/03-patch-image.sh` — безопасная модификация копии образа (явные `offset`/`sizelimit` loop-mount'ы без `losetup -P`, `trap cleanup EXIT`).
- `scripts/04-verify-image.sh` — 8 read-only проверок готового образа.
- `patches/linux/0009-rockchip-rk3528-nanopi-r28s.patch` — LF-нормализованный патч ядра.
- `patches/u-boot/*.patch` — все 9 LF-нормализованных патчей U-Boot 2026.10.
- `configs/kernel-aarch64-r28s.config` — LF-нормализованный резервный `.config` ядра (если `--ipfire-repo` недоступен).

## Запуск в WSL2 (одной командой)

1. Скачайте официальный flash-образ IPFire 2.29 `aarch64` (Core 207) с `https://downloads.ipfire.org/` (или актуальный nightly с `https://nightly.ipfire.org/`), либо передайте ссылку через `--base-url`.
2. В WSL2 (Ubuntu 24.04) выполните от `root` / через `sudo` (путь `/mnt/d/NanoPi` подставьте под свой диск):

```bash
sudo bash /mnt/d/NanoPi/r28s-delta-build/build-all.sh \
  --install-deps \
  --base-image /root/ipfire-2.29-core207-aarch64.img.xz
```

Или сразу с загрузкой по URL и сжатием итогового образа:

```bash
sudo bash /mnt/d/NanoPi/r28s-delta-build/build-all.sh \
  --install-deps \
  --compress \
  --base-url "https://downloads.ipfire.org/releases/ipfire-2.x/2.29-core207/ipfire-2.29-core207-aarch64.img.xz"
```

*(Убедитесь, что `build-all.sh` и `scripts/*.sh` запускаются через `bash`, если на NTFS нет execute-битов. Скрипт сам найдёт уже скачанные `linux-6.18.67.tar.xz`, `u-boot-2026.10.tar.gz`, `rk3528_bl31_v1.20.elf` и `rk3528_ddr_1056MHz_v1.11.bin` в `work/tools/` и проверит их SHA-256.)*

## Быстрая пересборка при отладке ядра / DTS (~5 минут)

После первого успешного прогона U-Boot уже лежит в `/root/r28s-delta-work/artifacts/uboot/`:

```bash
sudo bash /mnt/d/NanoPi/r28s-delta-build/build-all.sh \
  --skip-uboot \
  --base-image /root/ipfire-2.29-core207-aarch64.img.xz
```

## Полезные флаги `build-all.sh`

- `--work-dir /root/r28s-delta-work` — рабочая папка сборки (держите на ext4, не в `/mnt/*`).
- `--out-dir <dir>` — куда положить итоговый `.img` (и `.sha256` / `.b2`).
- `--ipfire-repo /root/ipfire-2.x` — путь к репозиторию IPFire (автоопределяется: `/root/ipfire-2.x`, затем `../work/ipfire-2.x`).
- `--skip-uboot` / `--skip-kernel` / `--skip-patch` / `--skip-verify` — пропуск отдельных этапов.
- `--compress` и `--xz-level 3` — дополнительно создать `.img.xz` + `.b2` + `.sha256`.

## Два исправленных нюанса загрузки

1. **Консоль U-Boot 2026.10 + `uEnv.txt` (`1500000 8N1`, `ttyS0`):** в `CONFIG_BOOTCOMMAND` добавлен `setenv console ttyS0,1500000n8; bootflow scan -lb`, а в `/boot/uEnv.txt` явно записывается `console=ttyS0,1500000n8` (в чистом `boot.cmd` IPFire по умолчанию было `115200n8`, из-за чего в UART шли бы кракозябры или тишина).
2. **Резервный EFI-путь (`grub.cfg`):** при обновлении `/boot/grub/grub.cfg` старая версия ядра заменяется на `6.18.67-ipfire`, а скорость serial-консоли меняется с `115200` на `1500000`.

## Запись на microSD и первый запуск

1. Готовый образ будет лежать по пути `/root/r28s-delta-work/out/ipfire-2.29-core207-aarch64-nanopi_r28s.img` (рядом будут `.sha256` и `.b2`).
2. Запишите `.img` на microSD-карту (Raspberry Pi Imager, balenaEtcher, Rufus в режиме DD или `dd if=... of=/dev/sdX bs=4M status=progress conv=fsync`).
3. Подключите встроенный отладочный USB-C UART (CH340E) на скорости **`1500000 8N1`**, без flow control (`ttyS0`).
4. Вставьте microSD в NanoPi R28S и подайте питание. U-Boot 2026.10 считает HW_ID с SARADC ch2, выберет `rk3528-nanopi-r28s.dtb` и загрузит `6.18.67-ipfire`.

## Проверка целостности (что проверяет `04-verify-image.sh`)

1. Валидность таблицы разделов (`sfdisk -J`) и зазор перед разделом 1 (`>= 32768` секторов = 16 МиБ).
2. Побайтовое совпадение загрузчика по смещению 32 КиБ с `u-boot-rockchip.bin` и сигнатура `RKNS`.
3. Наличие `/boot/vmlinuz-6.18.67-ipfire` с ARM64-магией `ARMd` по смещению `0x38`.
4. Наличие `/boot/dtb-6.18.67-ipfire/rockchip/rk3528-nanopi-r28s.dtb` с магией `d00dfeed`.
5. Наличие `/boot/boot.scr` и `/boot/uInit-6.18.67-ipfire` с магией uImage `27051956`.
6. `/boot/uEnv.txt` строго в LF (без `\r`), содержит `KVER=6.18.67-ipfire`, `console=ttyS0,1500000n8`, `SERIAL-CONSOLE=ON` и сохранённый `root_dev=UUID=...`.
7. Наличие `modules.dep`, `sdhci-of-dwcmshc.ko*`, `r8169.ko*`, `dwmac-rk.ko*` и `/usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin`.
8. Наличие драйвера `sdhci-of-dwcmshc` внутри `initramfs-6.18.67-ipfire.img`.
