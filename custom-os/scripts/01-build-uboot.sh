#!/usr/bin/env bash
# Build U-Boot 2026.10 for FriendlyElec NanoPi R28S (Rockchip RK3528A)
# Reuses the 9 verified R28S/Zero2 patches from ../../patches/u-boot/.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

cos_ensure_dirs
START_TS="$(date +%s)"
log "=== [1/5] Building U-Boot ${UBOOT_VER} for ${OS_NAME} (HOST_ARCH=${HOST_ARCH}, CROSS_COMPILE='${OS_CROSS_COMPILE}') ==="

UBOOT_TAR="$(find_or_fetch "${UBOOT_TARBALL}" "${UBOOT_SHA256}" "${UBOOT_URL}")"
verify_b2 "${UBOOT_TAR}" "${UBOOT_BLAKE2}" || die "U-Boot tarball BLAKE2b mismatch: ${UBOOT_TAR}"
BL31_PATH="$(find_or_fetch "${RK3528_BL31}" "${RK3528_BL31_SHA256}" "${RK3528_BL31_URL}")"
TPL_PATH="$(find_or_fetch "${RK3528_TPL}" "${RK3528_TPL_SHA256}" "${RK3528_TPL_URL}")"

UB_SRC="${COS_SRC_DIR}/u-boot-${UBOOT_VER}"
rm -rf "${UB_SRC}"
mkdir -p "${UB_SRC}"
tar -xzf "${UBOOT_TAR}" -C "${UB_SRC}" --strip-components=1
cd "${UB_SRC}"

shopt -s nullglob
PATCHES=( "${REPO_ROOT}"/patches/u-boot/*.patch )
shopt -u nullglob
[ "${#PATCHES[@]}" -eq 9 ] || die "Expected 9 U-Boot patches, found ${#PATCHES[@]}"

mapfile -t SORTED_PATCHES < <(printf '%s\n' "${PATCHES[@]}" | LC_ALL=C sort)
for p in "${SORTED_PATCHES[@]}"; do
    apply_patch_crlf_safe "${p}" 1
done

make nanopi-zero2-rk3528_defconfig

if grep -q '^CONFIG_IDENT_STRING=' .config; then
    sed -i -e 's!^CONFIG_IDENT_STRING=.*!CONFIG_IDENT_STRING=" NanoPi R28S - R28S-OS"!' .config
else
    printf 'CONFIG_IDENT_STRING=" NanoPi R28S - R28S-OS"\n' >> .config
fi

if grep -q '^CONFIG_BOOTCOMMAND=' .config; then
    sed -i -e 's!^CONFIG_BOOTCOMMAND=.*!CONFIG_BOOTCOMMAND="setenv console ttyS0,1500000n8; bootflow scan -lb"!' .config
else
    printf 'CONFIG_BOOTCOMMAND="setenv console ttyS0,1500000n8; bootflow scan -lb"\n' >> .config
fi

make olddefconfig

grep -q '^CONFIG_TARGET_NANOPI_RK3528=y$' .config || die "Missing CONFIG_TARGET_NANOPI_RK3528=y"
grep -q '^CONFIG_OF_LIST=.*rk3528-nanopi-r28s' .config || die "CONFIG_OF_LIST missing rk3528-nanopi-r28s"
grep -q '^CONFIG_BAUDRATE=1500000$' .config || die "Missing CONFIG_BAUDRATE=1500000"

make \
    CROSS_COMPILE="${OS_CROSS_COMPILE}" \
    BL31="${BL31_PATH}" \
    ROCKCHIP_TPL="${TPL_PATH}" \
    -j"${JOBS}"

[ -s u-boot-rockchip.bin ] || die "u-boot-rockchip.bin not produced"
UBOOT_SIZE="$(stat -c '%s' u-boot-rockchip.bin)"
log "u-boot-rockchip.bin size: ${UBOOT_SIZE} bytes (limit: ${UBOOT_MAX_BYTES})"
[ "${UBOOT_SIZE}" -le "${UBOOT_MAX_BYTES}" ] || die "u-boot-rockchip.bin exceeds 16 MiB gap"

FIT_INFO="$(tools/dumpimage -l u-boot.itb)"
printf '%s\n' "${FIT_INFO}" | grep -q 'rk3528-nanopi-zero2' || die "u-boot.itb missing zero2 FDT"
printf '%s\n' "${FIT_INFO}" | grep -q 'rk3528-nanopi-r28s' || die "u-boot.itb missing r28s FDT"

UB_ART="${COS_ART_DIR}/uboot"
rm -rf "${UB_ART}"
mkdir -p "${UB_ART}"
cp -f u-boot-rockchip.bin u-boot.itb idbloader.img tools/mkimage tools/dumpimage "${UB_ART}/"
chmod 0644 "${UB_ART}/u-boot-rockchip.bin" "${UB_ART}/u-boot.itb" "${UB_ART}/idbloader.img"
chmod 0755 "${UB_ART}/mkimage" "${UB_ART}/dumpimage"
(cd "${UB_ART}" && sha256sum u-boot-rockchip.bin u-boot.itb idbloader.img > uboot.sha256)

if [ "${CLEAN_SRC}" -eq 1 ]; then
    cd /
    rm -rf "${UB_SRC}"
fi

log "U-Boot ${UBOOT_VER} build COMPLETE in $(( $(date +%s) - START_TS ))s -> ${UB_ART}"
