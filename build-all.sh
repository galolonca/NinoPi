#!/usr/bin/env bash
# Master orchestrator for Option 6: native x86_64 delta-build of
# IPFire 2.29 (Core 207) for FriendlyElec NanoPi R28S (Rockchip RK3528A).
#
# Runs:
#   00-check-deps.sh -> 01-build-uboot.sh -> 02-build-kernel.sh
#   -> 03-patch-image.sh -> 04-verify-image.sh

set -euo pipefail

DELTA_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPTS_DIR="${DELTA_DIR}/scripts"

BASE_IMAGE=""
BASE_URL=""
WORK_DIR_ARG=""
OUT_DIR_ARG=""
IPFIRE_REPO_ARG=""
INSTALL_DEPS=0
CLEAN_SRC=0
SKIP_UBOOT=0
SKIP_KERNEL=0
SKIP_PATCH=0
SKIP_VERIFY=0
COMPRESS=0
XZ_LEVEL=3

usage() {
    cat <<EOF
Usage: sudo $0 [options]

Required (unless --skip-patch is used):
  --base-image <path>     Official IPFire 2.29 aarch64 .img or .img.xz
  --base-url <url>        URL to download the official base .img/.img.xz

Options:
  --work-dir <dir>        Build working directory on Linux ext4 (default: /root/r28s-delta-work)
  --out-dir <dir>         Output directory for final image (default: <work-dir>/out)
  --ipfire-repo <dir>     Path to ipfire-2.x repo (for base patches, merge.pl, boot.cmd, logo)
  --install-deps          Auto-install missing apt packages (requires root on Debian/Ubuntu)
  --clean-src             Remove unpacked U-Boot/kernel source trees after staging artifacts
  --skip-uboot            Reuse existing staged U-Boot artifact
  --skip-kernel           Reuse existing staged kernel artifact
  --skip-patch            Skip image patching (only build U-Boot and/or kernel)
  --skip-verify           Skip final read-only image verification
  --compress              Also compress final image to .img.xz + .b2 + .sha256
  --xz-level <1..9>       xz compression level for --compress (default: 3)
  -h, --help              Show this help

Examples:
  # Full run (~20-40 min):
  sudo $0 --install-deps --base-image /root/ipfire-2.29-core207-aarch64.img.xz

  # Fast iterative kernel/DTS rebuild (~5 min):
  sudo $0 --skip-uboot --base-image /root/ipfire-2.29-core207-aarch64.img.xz
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --base-image)     [ $# -ge 2 ] || { echo "ERROR: --base-image needs a value" >&2; exit 1; }; BASE_IMAGE="$2"; shift 2 ;;
        --base-image=*)   BASE_IMAGE="${1#*=}"; shift ;;
        --base-url)       [ $# -ge 2 ] || { echo "ERROR: --base-url needs a value" >&2; exit 1; }; BASE_URL="$2"; shift 2 ;;
        --base-url=*)     BASE_URL="${1#*=}"; shift ;;
        --work-dir)       [ $# -ge 2 ] || { echo "ERROR: --work-dir needs a value" >&2; exit 1; }; WORK_DIR_ARG="$2"; shift 2 ;;
        --work-dir=*)     WORK_DIR_ARG="${1#*=}"; shift ;;
        --out-dir)        [ $# -ge 2 ] || { echo "ERROR: --out-dir needs a value" >&2; exit 1; }; OUT_DIR_ARG="$2"; shift 2 ;;
        --out-dir=*)      OUT_DIR_ARG="${1#*=}"; shift ;;
        --ipfire-repo)    [ $# -ge 2 ] || { echo "ERROR: --ipfire-repo needs a value" >&2; exit 1; }; IPFIRE_REPO_ARG="$2"; shift 2 ;;
        --ipfire-repo=*)  IPFIRE_REPO_ARG="${1#*=}"; shift ;;
        --install-deps)   INSTALL_DEPS=1; shift ;;
        --clean-src)      CLEAN_SRC=1; shift ;;
        --skip-uboot)     SKIP_UBOOT=1; shift ;;
        --skip-kernel)    SKIP_KERNEL=1; shift ;;
        --skip-patch)     SKIP_PATCH=1; shift ;;
        --skip-verify)    SKIP_VERIFY=1; shift ;;
        --compress)       COMPRESS=1; shift ;;
        --xz-level)       [ $# -ge 2 ] || { echo "ERROR: --xz-level needs a value" >&2; exit 1; }; XZ_LEVEL="$2"; shift 2 ;;
        --xz-level=*)     XZ_LEVEL="${1#*=}"; shift ;;
        -h|--help)        usage; exit 0 ;;
        *)                echo "ERROR: Unknown option: $1" >&2; usage >&2; exit 1 ;;
    esac
done

[ -n "${WORK_DIR_ARG}" ] && export WORK_DIR="${WORK_DIR_ARG}"
[ -n "${OUT_DIR_ARG}" ] && export OUT_DIR="${OUT_DIR_ARG}"
[ -n "${IPFIRE_REPO_ARG}" ] && export IPFIRE_REPO="${IPFIRE_REPO_ARG}"

# Source common.sh to get resolved defaults and helpers
# shellcheck source=scripts/common.sh
source "${SCRIPTS_DIR}/common.sh"

export WORK_DIR OUT_DIR IPFIRE_REPO NANOPI_ROOT CLEAN_SRC

if [ "${SKIP_PATCH}" -eq 0 ] && [ -z "${BASE_IMAGE}" ] && [ -z "${BASE_URL}" ]; then
    usage >&2
    die "Pass --base-image <path> or --base-url <url> (or use --skip-patch)."
fi

warn_if_mnt_workdir

TOTAL_START="$(date +%s)"
SUMMARY=()

run_step() {
    local label="$1"
    shift
    local t0 elapsed
    t0="$(date +%s)"
    log ">>> Running: ${label}"
    "$@"
    elapsed="$(( $(date +%s) - t0 ))"
    SUMMARY+=( "${label}: ${elapsed}s" )
}

log "NanoPi R28S delta-build starting"
log "  DELTA_DIR   = ${DELTA_DIR}"
log "  IPFIRE_REPO = ${IPFIRE_REPO:-(not found; using fallback config/patches)}"
log "  WORK_DIR    = ${WORK_DIR}"
log "  OUT_DIR     = ${OUT_DIR}"
log "  JOBS        = ${JOBS}"

# Step 0: Dependencies
DEPS_ARGS=()
[ "${INSTALL_DEPS}" -eq 1 ] && DEPS_ARGS+=( "--install" )
run_step "00-check-deps" bash "${SCRIPTS_DIR}/00-check-deps.sh" "${DEPS_ARGS[@]}"

# Step 1: U-Boot 2026.10
if [ "${SKIP_UBOOT}" -eq 0 ]; then
    run_step "01-build-uboot" bash "${SCRIPTS_DIR}/01-build-uboot.sh"
else
    log "Skipping 01-build-uboot (--skip-uboot)"
    SUMMARY+=( "01-build-uboot: skipped" )
fi

# Step 2: Linux 6.18.67-ipfire
if [ "${SKIP_KERNEL}" -eq 0 ]; then
    run_step "02-build-kernel" bash "${SCRIPTS_DIR}/02-build-kernel.sh"
else
    log "Skipping 02-build-kernel (--skip-kernel)"
    SUMMARY+=( "02-build-kernel: skipped" )
fi

FINAL_IMG="${OUT_DIR}/${DEFAULT_IMAGE_NAME}"

# Step 3: Patch image
if [ "${SKIP_PATCH}" -eq 0 ]; then
    PATCH_ARGS=()
    [ -n "${BASE_IMAGE}" ] && PATCH_ARGS+=( "--base-image" "${BASE_IMAGE}" )
    [ -n "${BASE_URL}" ] && PATCH_ARGS+=( "--base-url" "${BASE_URL}" )
    PATCH_ARGS+=( "--out-img" "${FINAL_IMG}" )
    [ "${COMPRESS}" -eq 1 ] && PATCH_ARGS+=( "--compress" "--xz-level" "${XZ_LEVEL}" )
    run_step "03-patch-image" bash "${SCRIPTS_DIR}/03-patch-image.sh" "${PATCH_ARGS[@]}"
else
    log "Skipping 03-patch-image (--skip-patch)"
    SUMMARY+=( "03-patch-image: skipped" )
fi

# Step 4: Verify image
if [ "${SKIP_PATCH}" -eq 0 ] && [ "${SKIP_VERIFY}" -eq 0 ]; then
    run_step "04-verify-image" bash "${SCRIPTS_DIR}/04-verify-image.sh" "${FINAL_IMG}"
else
    log "Skipping 04-verify-image"
    SUMMARY+=( "04-verify-image: skipped" )
fi

TOTAL_ELAPSED="$(( $(date +%s) - TOTAL_START ))"
echo ""
log "==================== BUILD SUMMARY ===================="
for line in "${SUMMARY[@]}"; do
    log "  ${line}"
done
log "  TOTAL: ${TOTAL_ELAPSED}s"

if [ "${SKIP_PATCH}" -eq 0 ]; then
    echo ""
    log "Output image: ${FINAL_IMG}"
    [ -f "${FINAL_IMG}.sha256" ] && log "SHA256 file : ${FINAL_IMG}.sha256"
    [ -f "${FINAL_IMG}.b2" ] && log "BLAKE2 file : ${FINAL_IMG}.b2"
    [ "${COMPRESS}" -eq 1 ] && [ -f "${FINAL_IMG}.xz" ] && log "Compressed  : ${FINAL_IMG}.xz"
    echo ""
    cat <<EOF
Next steps:
  1. Flash ${FINAL_IMG} to a microSD card (e.g. Raspberry Pi Imager, Rufus in DD mode, balenaEtcher, or dd on Linux).
  2. Connect USB-C debug UART: 1500000 8N1 (ttyS0, no flow control).
  3. Power on NanoPi R28S and watch U-Boot 2026.10 select rk3528-nanopi-r28s.dtb via SARADC HW_ID.
EOF
fi
