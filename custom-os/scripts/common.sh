#!/usr/bin/env bash
# Shared configuration & helpers for NanoCore OS custom Alpine Linux (aarch64) build.
# Reuses pinned verified source URLs and SHA256 checksums from ../../scripts/common.sh.

set -euo pipefail

if [ -n "${_R28S_OS_COMMON_LOADED:-}" ]; then
    return 0
fi
readonly _R28S_OS_COMMON_LOADED=1

COS_SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COS_DIR="$(cd "${COS_SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${COS_DIR}/.." && pwd)"

# shellcheck source=../../scripts/common.sh
source "${REPO_ROOT}/scripts/common.sh"

readonly OS_NAME="nanocore-os"
readonly OS_VER="3.0.0"
readonly OS_KVER_SUFFIX="-r28s"
readonly OS_KVER="${KVER_NUM}${OS_KVER_SUFFIX}"
readonly ALPINE_BRANCH="v3.23"
readonly ALPINE_MIRROR="https://dl-cdn.alpinelinux.org/alpine/${ALPINE_BRANCH}"
readonly IMG_SIZE_MIB="${IMG_SIZE_MIB:-1600}"
readonly BOOT_PART_MIB=128
readonly ROOT_PARTUUID="28520000-02"
readonly DEFAULT_OS_IMG_NAME="${OS_NAME}-${OS_VER}-nanopi-r28s-aarch64.img"
readonly ANDROID_DEFAULT_IMAGE="redroid/redroid:11.0.0-latest"

# Auto-detect native ARM64 vs x86_64 cross-compile
HOST_ARCH="$(uname -m)"
if [ -z "${OS_CROSS_COMPILE+x}" ]; then
    if [ "${HOST_ARCH}" = "aarch64" ]; then
        OS_CROSS_COMPILE=""
    else
        OS_CROSS_COMPILE="aarch64-linux-gnu-"
    fi
fi

COS_WORK_DIR="${COS_WORK_DIR:-/tmp/r28s-os-work}"
COS_DL_DIR="${COS_WORK_DIR}/dl"
COS_SRC_DIR="${COS_WORK_DIR}/src"
COS_ART_DIR="${COS_WORK_DIR}/artifacts"
COS_OUT_DIR="${COS_OUT_DIR:-${COS_WORK_DIR}/out}"

# Point reused find_or_fetch() helpers at COS_WORK_DIR
DL_DIR="${COS_DL_DIR}"
SRC_DIR="${COS_SRC_DIR}"
ART_DIR="${COS_ART_DIR}"
OUT_DIR="${COS_OUT_DIR}"

BUILD_AMNEZIAWG="${BUILD_AMNEZIAWG:-1}"
BUILD_AIC8800="${BUILD_AIC8800:-1}"
BUNDLE_ANDROID="${BUNDLE_ANDROID:-1}"
CLEAN_SRC="${CLEAN_SRC:-0}"
JOBS="${JOBS:-$(nproc 2>/dev/null || echo 4)}"

cos_ensure_dirs() {
    mkdir -p "${COS_DL_DIR}" "${COS_SRC_DIR}" "${COS_ART_DIR}" "${COS_OUT_DIR}"
}
