#!/usr/bin/env bash
# Inject natively cross-compiled Linux 6.18.67-ipfire, modules, DTBs,
# regenerated dracut initramfs/uInit, boot.scr/uEnv.txt/grub.cfg, and
# U-Boot 2026.10 into a copy of an official IPFire 2.29 aarch64 image.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

BASE_IMAGE=""
BASE_URL=""
OUT_IMG="${OUT_DIR}/${DEFAULT_IMAGE_NAME}"
COMPRESS=0
XZ_LEVEL=3

usage() {
    cat <<EOF
Usage: sudo $0 (--base-image <path> | --base-url <url>) [options]

Options:
  --base-image <path>   Official IPFire aarch64 .img or .img.xz (never modified)
  --base-url <url>      Download base image (.img or .img.xz) into DL_DIR
  --out-img <path>      Output .img path (default: ${OUT_DIR}/${DEFAULT_IMAGE_NAME})
  --compress            Also produce .img.xz + .b2 + .sha256
  --xz-level <1..9>     xz compression level when --compress is used (default: 3)
  -h, --help            Show this help
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --base-image)
            [ $# -ge 2 ] || die "--base-image requires a path"
            BASE_IMAGE="$2"
            shift 2
            ;;
        --base-image=*)
            BASE_IMAGE="${1#*=}"
            shift
            ;;
        --base-url)
            [ $# -ge 2 ] || die "--base-url requires a URL"
            BASE_URL="$2"
            shift 2
            ;;
        --base-url=*)
            BASE_URL="${1#*=}"
            shift
            ;;
        --out-img)
            [ $# -ge 2 ] || die "--out-img requires a path"
            OUT_IMG="$2"
            shift 2
            ;;
        --out-img=*)
            OUT_IMG="${1#*=}"
            shift
            ;;
        --compress)
            COMPRESS=1
            shift
            ;;
        --xz-level)
            [ $# -ge 2 ] || die "--xz-level requires a number (1..9)"
            XZ_LEVEL="$2"
            shift 2
            ;;
        --xz-level=*)
            XZ_LEVEL="${1#*=}"
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            die "Unknown argument: $1"
            ;;
    esac
done

[ "$(id -u)" -eq 0 ] || die "This script requires root privileges (run with sudo)."
ensure_work_dirs

case "${XZ_LEVEL}" in
    [1-9]) ;;
    *) die "Invalid --xz-level '${XZ_LEVEL}' (expected 1..9)" ;;
esac

if [ -z "${BASE_IMAGE}" ] && [ -z "${BASE_URL}" ]; then
    usage >&2
    die "Specify either --base-image <path> or --base-url <url>."
fi

if [ -z "${BASE_IMAGE}" ] && [ -n "${BASE_URL}" ]; then
    base_name="$(basename "${BASE_URL%%\?*}")"
    BASE_IMAGE="${DL_DIR}/${base_name}"
    if [ ! -s "${BASE_IMAGE}" ]; then
        log "Downloading base image from ${BASE_URL} -> ${BASE_IMAGE} ..."
        rm -f "${BASE_IMAGE}.tmp"
        download_file "${BASE_IMAGE}.tmp" "${BASE_URL}"
        mv -f "${BASE_IMAGE}.tmp" "${BASE_IMAGE}"
    else
        log "Using already downloaded base image: ${BASE_IMAGE}"
    fi
fi

[ -s "${BASE_IMAGE}" ] || die "Base image not found or empty: ${BASE_IMAGE}"

UBOOT_BIN="${ART_DIR}/uboot/u-boot-rockchip.bin"
K_ART="${ART_DIR}/kernel"
[ -s "${UBOOT_BIN}" ] || die "Missing U-Boot artifact: ${UBOOT_BIN} (run 01-build-uboot.sh first)"
[ -s "${K_ART}/boot/vmlinuz-${KVER}" ] || die "Missing kernel artifact: ${K_ART}/boot/vmlinuz-${KVER} (run 02-build-kernel.sh first)"
[ -d "${K_ART}/modules/lib/modules/${KVER}" ] || die "Missing kernel modules: ${K_ART}/modules/lib/modules/${KVER}"

if [ -x "${ART_DIR}/uboot/mkimage" ]; then
    MKIMAGE="${ART_DIR}/uboot/mkimage"
elif command -v mkimage >/dev/null 2>&1; then
    MKIMAGE="$(command -v mkimage)"
else
    die "Neither ${ART_DIR}/uboot/mkimage nor host mkimage found"
fi
log "Using mkimage: ${MKIMAGE}"

# Cleanup handler: always unmount in strict reverse order
MNT=""
TMP_IMG=""
TMP_BOOT_CMD=""
CREATED_QEMU_PLACEHOLDER=0

unmount_if_mounted() {
    local target="$1"
    if [ -n "${target}" ] && mountpoint -q "${target}" 2>/dev/null; then
        umount "${target}" || warn "Failed to unmount ${target}"
    fi
}

cleanup_chroot_mounts() {
    if [ -n "${MNT}" ]; then
        unmount_if_mounted "${MNT}/dev/pts"
        unmount_if_mounted "${MNT}/dev"
        unmount_if_mounted "${MNT}/proc"
        unmount_if_mounted "${MNT}/sys"
        unmount_if_mounted "${MNT}/tmp"
        unmount_if_mounted "${MNT}/usr/bin/qemu-aarch64-static"
        if [ "${CREATED_QEMU_PLACEHOLDER}" -eq 1 ] && [ -f "${MNT}/usr/bin/qemu-aarch64-static" ]; then
            rm -f "${MNT}/usr/bin/qemu-aarch64-static"
            CREATED_QEMU_PLACEHOLDER=0
        fi
    fi
}

cleanup() {
    local rc=$?
    set +e
    cleanup_chroot_mounts
    if [ -n "${MNT}" ]; then
        unmount_if_mounted "${MNT}/boot/efi"
        unmount_if_mounted "${MNT}/boot"
        unmount_if_mounted "${MNT}"
        if [ -d "${MNT}" ] && ! mountpoint -q "${MNT}" 2>/dev/null; then
            rmdir "${MNT}" 2>/dev/null || true
        fi
    fi
    [ -n "${TMP_BOOT_CMD}" ] && rm -f "${TMP_BOOT_CMD}"
    [ -n "${TMP_IMG}" ] && rm -f "${TMP_IMG}"
    exit "${rc}"
}
trap cleanup EXIT

START_TS="$(date +%s)"
log "=== Step 3: Patching image copy for NanoPi R28S ==="
mkdir -p "$(dirname "${OUT_IMG}")"
TMP_IMG="${OUT_IMG}.tmp.$$"

case "${BASE_IMAGE}" in
    *.xz)
        log "Decompressing ${BASE_IMAGE} -> ${TMP_IMG} ..."
        xz -dc -T0 "${BASE_IMAGE}" > "${TMP_IMG}"
        ;;
    *.img|*)
        log "Copying ${BASE_IMAGE} -> ${TMP_IMG} ..."
        cp -f "${BASE_IMAGE}" "${TMP_IMG}"
        ;;
esac

mv -f "${TMP_IMG}" "${OUT_IMG}"
TMP_IMG=""

# Parse partition layout via sfdisk -J (never rely on losetup -P in WSL2)
log "Reading partition table with sfdisk -J ..."
PART_INFO="$(sfdisk -J "${OUT_IMG}" | python3 -c '
import json, sys
data = json.load(sys.stdin)
parts = data.get("partitiontable", {}).get("partitions", [])
if len(parts) < 3:
    sys.stderr.write(f"ERROR: expected >= 3 partitions, found {len(parts)}\n")
    sys.exit(1)
for i in range(3):
    print(parts[i]["start"], parts[i]["size"])
')"

read -r P1_START P1_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '1p')
read -r P2_START P2_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '2p')
read -r P3_START P3_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '3p')

log "Partitions (sectors @ 512 B): p1=${P1_START}+${P1_SIZE} (/boot), p2=${P2_START}+${P2_SIZE} (/boot/efi), p3=${P3_START}+${P3_SIZE} (/)"

[ "${P1_START}" -ge 32768 ] || \
    die "Partition 1 starts at sector ${P1_START} (< 32768 = 16 MiB); insufficient gap for Rockchip U-Boot!"

UBOOT_SIZE="$(stat -c '%s' "${UBOOT_BIN}")"
GAP_BYTES="$(( (P1_START - UBOOT_OFFSET_KB * 2) * 512 ))"
log "U-Boot size: ${UBOOT_SIZE} B; available gap from ${UBOOT_OFFSET_KB} KiB to p1: ${GAP_BYTES} B"
[ "${UBOOT_SIZE}" -le "${GAP_BYTES}" ] || \
    die "U-Boot (${UBOOT_SIZE} B) does not fit in gap (${GAP_BYTES} B)"

MNT="$(mktemp -d "${WORK_DIR}/mnt-r28s.XXXXXX")"

log "Mounting partitions via explicit offset loop mounts ..."
mount -o "loop,offset=$(( P3_START * 512 )),sizelimit=$(( P3_SIZE * 512 ))" "${OUT_IMG}" "${MNT}"
mkdir -p "${MNT}/boot"
mount -o "loop,offset=$(( P1_START * 512 )),sizelimit=$(( P1_SIZE * 512 ))" "${OUT_IMG}" "${MNT}/boot"
mkdir -p "${MNT}/boot/efi"
mount -o "loop,offset=$(( P2_START * 512 )),sizelimit=$(( P2_SIZE * 512 ))" "${OUT_IMG}" "${MNT}/boot/efi"

# Preserve root_dev=UUID=... before updating /boot
ROOT_DEV_LINE=""
if [ -f "${MNT}/boot/uEnv.txt" ]; then
    ROOT_DEV_LINE="$(tr -d '\r' < "${MNT}/boot/uEnv.txt" | grep '^root_dev=' | head -n 1 || true)"
fi
if [ -z "${ROOT_DEV_LINE}" ] && [ -f "${MNT}/etc/fstab" ]; then
    ROOT_UUID_VAL="$(awk '$2 == "/" && $1 ~ /^UUID=/ {print $1; exit}' "${MNT}/etc/fstab" | tr -d '\r' || true)"
    [ -n "${ROOT_UUID_VAL}" ] && ROOT_DEV_LINE="root_dev=${ROOT_UUID_VAL}"
fi
[ -n "${ROOT_DEV_LINE}" ] || die "Could not determine root_dev=UUID=... from /boot/uEnv.txt or /etc/fstab"
log "Preserved root device entry: ${ROOT_DEV_LINE}"

# Detect old kernel version(s)
mapfile -t OLD_KVERS < <(
    {
        for d in "${MNT}"/lib/modules/*; do
            [ -d "${d}" ] && basename "${d}"
        done
        for f in "${MNT}"/boot/vmlinuz-*; do
            [ -f "${f}" ] && basename "${f}" | sed 's/^vmlinuz-//'
        done
    } | sort -u
)
log "Detected existing kernel version(s): ${OLD_KVERS[*]:-(none)}"

# Replace kernel modules on ext4 rootfs
log "Installing kernel modules for ${KVER} ..."
mkdir -p "${MNT}/lib/modules"
rm -rf "${MNT}"/lib/modules/*
cp -a "${K_ART}/modules/lib/modules/${KVER}" "${MNT}/lib/modules/${KVER}"
chown -R 0:0 "${MNT}/lib/modules/${KVER}"

# Replace /boot kernel, System.map, config, initramfs, uInit, dtb (FAT32-safe copy)
log "Installing kernel image, System.map, config, and DTBs into /boot ..."
rm -rf \
    "${MNT}"/boot/vmlinuz-* \
    "${MNT}"/boot/System.map-* \
    "${MNT}"/boot/config-* \
    "${MNT}"/boot/initramfs-* \
    "${MNT}"/boot/uInit-* \
    "${MNT}"/boot/dtb-*
cp -r --no-preserve=ownership,mode "${K_ART}/boot/." "${MNT}/boot/"

# Compile fresh boot.scr if boot.cmd is available in IPFIRE_REPO
if [ -n "${IPFIRE_REPO}" ] && [ -f "${IPFIRE_REPO}/config/u-boot/boot.cmd" ]; then
    log "Compiling fresh /boot/boot.scr from ${IPFIRE_REPO}/config/u-boot/boot.cmd ..."
    TMP_BOOT_CMD="$(mktemp)"
    strip_cr_copy "${IPFIRE_REPO}/config/u-boot/boot.cmd" "${TMP_BOOT_CMD}"
    "${MKIMAGE}" -C none -A arm -T script -d "${TMP_BOOT_CMD}" "${MNT}/boot/boot.scr"
    rm -f "${TMP_BOOT_CMD}"
    TMP_BOOT_CMD=""
elif [ -s "${MNT}/boot/boot.scr" ]; then
    warn "IPFIRE_REPO boot.cmd not found; keeping existing /boot/boot.scr"
else
    die "Neither IPFIRE_REPO/config/u-boot/boot.cmd nor existing /boot/boot.scr available"
fi

# Write LF-only uEnv.txt with NanoPi R28S 1500000n8 serial console
log "Writing LF-normalized /boot/uEnv.txt ..."
cat > "${MNT}/boot/uEnv.txt" <<EOF
KVER=${KVER}
${ROOT_DEV_LINE}
SERIAL-CONSOLE=ON
console=ttyS0,1500000n8
EOF

# Update GRUB config for EFI fallback (KVER + 1500000 serial baudrate)
if [ -f "${MNT}/boot/grub/grub.cfg" ]; then
    log "Updating /boot/grub/grub.cfg (KVER=${KVER}, serial 1500000) ..."
    for oldk in "${OLD_KVERS[@]:-}"; do
        if [ -n "${oldk}" ] && [ "${oldk}" != "${KVER}" ]; then
            sed -i -e "s|${oldk}|${KVER}|g" "${MNT}/boot/grub/grub.cfg"
        fi
    done
    sed -i -e 's/115200/1500000/g' "${MNT}/boot/grub/grub.cfg"
fi

# Copy U-Boot binary into rootfs for reference/future upgrades
mkdir -p "${MNT}/usr/share/u-boot/nanopi_r28s"
cp -f "${UBOOT_BIN}" "${MNT}/usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin"
chmod 0644 "${MNT}/usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin"
chown 0:0 "${MNT}/usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin"

# Rebuild module dependencies using native host depmod
log "Running native depmod -a -b ${MNT} ${KVER} ..."
depmod -a -b "${MNT}" "${KVER}"

# Regenerate initramfs inside target rootfs via qemu-aarch64-static + binfmt_misc
ensure_binfmt_aarch64

log "Bind-mounting virtual filesystems + qemu-aarch64-static for dracut ..."
mkdir -p "${MNT}/dev" "${MNT}/dev/pts" "${MNT}/proc" "${MNT}/sys" "${MNT}/tmp" "${MNT}/usr/bin"
mount --bind /dev "${MNT}/dev"
mount --bind /dev/pts "${MNT}/dev/pts"
mount --bind /proc "${MNT}/proc"
mount --bind /sys "${MNT}/sys"
mount -t tmpfs -o mode=1777,size=2G tmpfs "${MNT}/tmp"

if [ ! -e "${MNT}/usr/bin/qemu-aarch64-static" ]; then
    touch "${MNT}/usr/bin/qemu-aarch64-static"
    CREATED_QEMU_PLACEHOLDER=1
fi
mount --bind -o ro /usr/bin/qemu-aarch64-static "${MNT}/usr/bin/qemu-aarch64-static"

log "Running dracut inside aarch64 rootfs (this takes ~1-3 minutes) ..."
chroot "${MNT}" /usr/bin/env -i \
    PATH=/sbin:/usr/sbin:/bin:/usr/bin \
    TERM=vt100 \
    dracut --force --verbose --strip "/boot/initramfs-${KVER}.img" "${KVER}"

cleanup_chroot_mounts

[ -s "${MNT}/boot/initramfs-${KVER}.img" ] || die "dracut did not produce /boot/initramfs-${KVER}.img"

log "Creating /boot/uInit-${KVER} with native host mkimage ..."
"${MKIMAGE}" -A arm64 -T ramdisk -C lzma \
    -d "${MNT}/boot/initramfs-${KVER}.img" \
    "${MNT}/boot/uInit-${KVER}"
[ -s "${MNT}/boot/uInit-${KVER}" ] || die "mkimage did not produce /boot/uInit-${KVER}"

log "/boot disk usage:"
df -h "${MNT}/boot" || true

# Unmount all 3 partitions cleanly before flashing U-Boot at sector 64
log "Syncing and unmounting partitions ..."
sync
umount "${MNT}/boot/efi"
umount "${MNT}/boot"
umount "${MNT}"
rmdir "${MNT}"
MNT=""
sync

# Write U-Boot 2026.10 at exact 32 KiB offset
log "Writing u-boot-rockchip.bin to ${OUT_IMG} at offset ${UBOOT_OFFSET_KB} KiB ..."
dd if="${UBOOT_BIN}" of="${OUT_IMG}" bs=1K seek="${UBOOT_OFFSET_KB}" conv=notrunc status=none
sync

# Checksums for raw image
OUT_DIR_REAL="$(dirname "${OUT_IMG}")"
OUT_BASE="$(basename "${OUT_IMG}")"
(
    cd "${OUT_DIR_REAL}"
    sha256sum "${OUT_BASE}" > "${OUT_BASE}.sha256"
    b2sum "${OUT_BASE}" > "${OUT_BASE}.b2"
)

if [ "${COMPRESS}" -eq 1 ]; then
    log "Compressing ${OUT_IMG} with xz -T0 -${XZ_LEVEL} ..."
    xz -T0 -"${XZ_LEVEL}" -k -f "${OUT_IMG}"
    (
        cd "${OUT_DIR_REAL}"
        sha256sum "${OUT_BASE}.xz" > "${OUT_BASE}.xz.sha256"
        b2sum "${OUT_BASE}.xz" > "${OUT_BASE}.xz.b2"
    )
    log "Compressed image: ${OUT_IMG}.xz"
fi

ELAPSED="$(( $(date +%s) - START_TS ))"
log "Image patching COMPLETE in ${ELAPSED}s -> ${OUT_IMG}"
