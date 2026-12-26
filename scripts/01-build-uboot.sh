#!/usr/bin/env bash
# Native x86_64 cross-compilation of U-Boot 2026.10 for FriendlyElec
# NanoPi R28S/Zero2 (Rockchip RK3528A) with runtime SARADC HW_ID selection.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

warn_if_mnt_workdir
ensure_work_dirs

START_TS="$(date +%s)"
log "=== Step 1: Building U-Boot ${UBOOT_VER} for NanoPi R28S (${CROSS_COMPILE}) ==="

UBOOT_TAR="$(find_or_fetch "${UBOOT_TARBALL}" "${UBOOT_SHA256}" "${UBOOT_URL}")"
verify_b2 "${UBOOT_TAR}" "${UBOOT_BLAKE2}" || die "U-Boot tarball BLAKE2b mismatch: ${UBOOT_TAR}"

BL31_PATH="$(find_or_fetch "${RK3528_BL31}" "${RK3528_BL31_SHA256}" "${RK3528_BL31_URL}")"
TPL_PATH="$(find_or_fetch "${RK3528_TPL}" "${RK3528_TPL_SHA256}" "${RK3528_TPL_URL}")"

UB_SRC="${SRC_DIR}/u-boot-${UBOOT_VER}"
log "Extracting ${UBOOT_TARBALL} into ${UB_SRC} ..."
rm -rf "${UB_SRC}"
mkdir -p "${UB_SRC}"
tar -xzf "${UBOOT_TAR}" -C "${UB_SRC}" --strip-components=1

cd "${UB_SRC}"

# Apply all 9 verified R28S/Zero2 patches in deterministic C order
shopt -s nullglob
PATCHES=( "${DELTA_DIR}"/patches/u-boot/*.patch )
shopt -u nullglob
[ "${#PATCHES[@]}" -eq 9 ] || die "Expected 9 U-Boot patches in ${DELTA_DIR}/patches/u-boot, found ${#PATCHES[@]}"

mapfile -t SORTED_PATCHES < <(printf '%s\n' "${PATCHES[@]}" | LC_ALL=C sort)
for p in "${SORTED_PATCHES[@]}"; do
    apply_patch_crlf_safe "${p}" 1
done

log "Configuring nanopi-zero2-rk3528_defconfig ..."
make nanopi-zero2-rk3528_defconfig

# Match IPFire ident string and ensure 1500000n8 serial console for bootflow
if grep -q '^CONFIG_IDENT_STRING=' .config; then
    sed -i -e 's!^CONFIG_IDENT_STRING=.*!CONFIG_IDENT_STRING=" NanoPi R28S - IPFire.org"!' .config
else
    printf 'CONFIG_IDENT_STRING=" NanoPi R28S - IPFire.org"\n' >> .config
fi

if grep -q '^CONFIG_BOOTCOMMAND=' .config; then
    sed -i -e 's!^CONFIG_BOOTCOMMAND=.*!CONFIG_BOOTCOMMAND="setenv console ttyS0,1500000n8; bootflow scan -lb"!' .config
else
    printf 'CONFIG_BOOTCOMMAND="setenv console ttyS0,1500000n8; bootflow scan -lb"\n' >> .config
fi

make olddefconfig

# Verify critical Kconfig symbols
grep -q '^CONFIG_TARGET_NANOPI_RK3528=y$' .config || die "Missing CONFIG_TARGET_NANOPI_RK3528=y"
grep -q '^CONFIG_OF_LIST=.*rk3528-nanopi-r28s' .config || die "CONFIG_OF_LIST missing rk3528-nanopi-r28s"
grep -q '^CONFIG_BAUDRATE=1500000$' .config || die "Missing CONFIG_BAUDRATE=1500000"
grep -q '^CONFIG_BOOTCOMMAND=.*1500000n8' .config || die "CONFIG_BOOTCOMMAND missing 1500000n8"

log "Building U-Boot with -j${JOBS} ..."
make \
    CROSS_COMPILE="${CROSS_COMPILE}" \
    BL31="${BL31_PATH}" \
    ROCKCHIP_TPL="${TPL_PATH}" \
    -j"${JOBS}"

# Validate outputs
[ -s u-boot-rockchip.bin ] || die "u-boot-rockchip.bin not produced"
[ -s u-boot.itb ] || die "u-boot.itb not produced"
[ -s idbloader.img ] || die "idbloader.img not produced"
[ -x tools/mkimage ] || die "tools/mkimage not built"
[ -x tools/dumpimage ] || die "tools/dumpimage not built"

UBOOT_SIZE="$(stat -c '%s' u-boot-rockchip.bin)"
log "u-boot-rockchip.bin size: ${UBOOT_SIZE} bytes (limit: ${UBOOT_MAX_BYTES})"
[ "${UBOOT_SIZE}" -le "${UBOOT_MAX_BYTES}" ] || \
    die "u-boot-rockchip.bin (${UBOOT_SIZE} B) exceeds 16 MiB gap (${UBOOT_MAX_BYTES} B)"

FIT_INFO="$(tools/dumpimage -l u-boot.itb)"
printf '%s\n' "${FIT_INFO}" | grep -q 'rk3528-nanopi-zero2' || \
    die "u-boot.itb missing rk3528-nanopi-zero2 FDT"
printf '%s\n' "${FIT_INFO}" | grep -q 'rk3528-nanopi-r28s' || \
    die "u-boot.itb missing rk3528-nanopi-r28s FDT"

# Stage artifacts
UB_ART="${ART_DIR}/uboot"
rm -rf "${UB_ART}"
mkdir -p "${UB_ART}"
cp -f u-boot-rockchip.bin u-boot.itb idbloader.img tools/mkimage tools/dumpimage "${UB_ART}/"
chmod 0644 "${UB_ART}/u-boot-rockchip.bin" "${UB_ART}/u-boot.itb" "${UB_ART}/idbloader.img"
chmod 0755 "${UB_ART}/mkimage" "${UB_ART}/dumpimage"
(cd "${UB_ART}" && sha256sum u-boot-rockchip.bin u-boot.itb idbloader.img > uboot.sha256)

if [ "${CLEAN_SRC:-0}" -eq 1 ]; then
    log "Cleaning U-Boot source tree ${UB_SRC} (--clean-src) ..."
    cd /
    rm -rf "${UB_SRC}"
fi

ELAPSED="$(( $(date +%s) - START_TS ))"
log "U-Boot ${UBOOT_VER} build COMPLETE in ${ELAPSED}s -> ${UB_ART}"
