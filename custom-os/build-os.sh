#!/usr/bin/env bash
# Top-level orchestrator for building NanoCore OS (Alpine Linux + Lean Kernel + WebUI + APK Sandbox)

set -euo pipefail

COS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPTS="${COS_DIR}/scripts"

SKIP_UBOOT=0
SKIP_KERNEL=0
SKIP_ANDROID=0
SKIP_WEBUI=0
SKIP_IMAGE=0
SKIP_VERIFY=0
COMPRESS=0
XZ_LEVEL=3

while [ $# -gt 0 ]; do
    case "$1" in
        --skip-uboot)   SKIP_UBOOT=1; shift ;;
        --skip-kernel)  SKIP_KERNEL=1; shift ;;
        --skip-android) SKIP_ANDROID=1; export BUNDLE_ANDROID=0; shift ;;
        --skip-webui)   SKIP_WEBUI=1; shift ;;
        --skip-image)   SKIP_IMAGE=1; shift ;;
        --skip-verify)  SKIP_VERIFY=1; shift ;;
        --compress)     COMPRESS=1; shift ;;
        --xz-level)     XZ_LEVEL="$2"; shift 2 ;;
        --xz-level=*)   XZ_LEVEL="${1#*=}"; shift ;;
        -h|--help)
            echo "Usage: $0 [--skip-uboot] [--skip-kernel] [--skip-android] [--skip-webui] [--skip-image] [--skip-verify] [--compress] [--xz-level 1..9]"
            exit 0
            ;;
        *) echo "Unknown arg: $1" >&2; exit 1 ;;
    esac
done

[ "${SKIP_UBOOT}" -eq 1 ]  || "${SCRIPTS}/01-build-uboot.sh"
[ "${SKIP_KERNEL}" -eq 1 ] || "${SCRIPTS}/02-build-kernel.sh"
if [ "${BUNDLE_ANDROID:-1}" = "1" ] && [ "${SKIP_ANDROID}" -eq 0 ]; then
    "${SCRIPTS}/02b-fetch-android-bundle.sh"
fi
[ "${SKIP_WEBUI}" -eq 1 ]  || "${SCRIPTS}/03-build-webui.sh"

if [ "${SKIP_IMAGE}" -eq 0 ]; then
    IMG_ARGS=( )
    [ "${COMPRESS}" -eq 1 ] && IMG_ARGS+=( --compress --xz-level "${XZ_LEVEL}" )
    "${SCRIPTS}/04-build-rootfs-image.sh" "${IMG_ARGS[@]}"
fi

if [ "${SKIP_VERIFY}" -eq 0 ] && [ "${SKIP_IMAGE}" -eq 0 ]; then
    "${SCRIPTS}/05-verify-image.sh"
fi
