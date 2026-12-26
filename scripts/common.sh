#!/usr/bin/env bash
# Common configuration and helper functions for NanoPi R28S (RK3528A)
# native x86_64 delta-build on top of an official IPFire 2.29 aarch64 image.

set -euo pipefail

# Guard against double-sourcing resetting caller overrides
if [ -n "${_R28S_COMMON_LOADED:-}" ]; then
    return 0
fi
readonly _R28S_COMMON_LOADED=1

# ---------------------------------------------------------------------------
# Path resolution
# ---------------------------------------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DELTA_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
NANOPI_ROOT="${NANOPI_ROOT:-$(cd "${DELTA_DIR}/.." && pwd)}"

if [ -z "${IPFIRE_REPO:-}" ]; then
    if [ -d "/root/ipfire-2.x/src/patches/linux" ]; then
        IPFIRE_REPO="/root/ipfire-2.x"
    elif [ -d "${NANOPI_ROOT}/work/ipfire-2.x/src/patches/linux" ]; then
        IPFIRE_REPO="${NANOPI_ROOT}/work/ipfire-2.x"
    elif [ -d "${DELTA_DIR}/ipfire-assets/src/patches/linux" ]; then
        IPFIRE_REPO="${DELTA_DIR}/ipfire-assets"
    else
        IPFIRE_REPO=""
    fi
fi

if [ -z "${WORK_DIR:-}" ]; then
    if [ "$(id -u)" -eq 0 ]; then
        WORK_DIR="/root/r28s-delta-work"
    else
        WORK_DIR="${HOME}/r28s-delta-work"
    fi
fi

DL_DIR="${WORK_DIR}/dl"
SRC_DIR="${WORK_DIR}/src"
ART_DIR="${WORK_DIR}/artifacts"
OUT_DIR="${OUT_DIR:-${WORK_DIR}/out}"

# ---------------------------------------------------------------------------
# Pinned versions, URLs, and verified checksums
# ---------------------------------------------------------------------------
readonly KVER_NUM="6.18.67"
readonly KVER_SUFFIX="-ipfire"
readonly KVER="${KVER_NUM}${KVER_SUFFIX}"

readonly LINUX_TARBALL="linux-${KVER_NUM}.tar.xz"
readonly LINUX_SHA256="5101aecb9198c8153f6915b5f5186333b8e5f01b7f19ae465f39c14dc3a0a54c"
readonly LINUX_URL="https://cdn.kernel.org/pub/linux/kernel/v6.x/${LINUX_TARBALL}"
readonly LINUX_URL_ALT="https://source.ipfire.org/source-2.x/${LINUX_TARBALL}"

readonly UBOOT_VER="2026.10"
readonly UBOOT_TARBALL="u-boot-${UBOOT_VER}.tar.gz"
readonly UBOOT_SHA256="f943a88389c8fd70a6b0d061a88267465e143c7ca6ea2b75837ab20f5b60c739"
readonly UBOOT_BLAKE2="7e07566b77b7a66f9fccc0f219294381ae2e1c04e94aa6c6e90f18d64c08d3955ee1553ae7f6b724315df1dc0187f2a9e075d083131e9e60a3a02dd810214ddb"
readonly UBOOT_URL="https://codeload.github.com/u-boot/u-boot/tar.gz/refs/tags/v${UBOOT_VER}"

readonly RKBIN_REV="74213af1e952c4683d2e35952507133b61394862"
readonly RK3528_BL31="rk3528_bl31_v1.20.elf"
readonly RK3528_BL31_SHA256="886496dfe584b7e85c4bb5a2e97854c604294314b955e15a36ca492e051a04fd"
readonly RK3528_BL31_URL="https://raw.githubusercontent.com/rockchip-linux/rkbin/${RKBIN_REV}/bin/rk35/${RK3528_BL31}"

readonly RK3528_TPL="rk3528_ddr_1056MHz_v1.11.bin"
readonly RK3528_TPL_SHA256="f033ad7a6a18dbfed138d334a5c9317e183c5f22128848f28a5a59291418af6e"
readonly RK3528_TPL_URL="https://raw.githubusercontent.com/rockchip-linux/rkbin/${RKBIN_REV}/bin/rk35/${RK3528_TPL}"

# Gap between 32 KiB bootloader offset and 16 MiB first partition start:
# (32768 * 512) - 32768 = 16744448 bytes
readonly UBOOT_OFFSET_KB=32
readonly UBOOT_MAX_BYTES=16744448
readonly DEFAULT_IMAGE_NAME="ipfire-2.29-core207-aarch64-nanopi_r28s.img"

CROSS_COMPILE="${CROSS_COMPILE:-aarch64-linux-gnu-}"
JOBS="${JOBS:-$(nproc 2>/dev/null || echo 4)}"
CLEAN_SRC="${CLEAN_SRC:-0}"

# ---------------------------------------------------------------------------
# Logging helpers
# ---------------------------------------------------------------------------
log() {
    printf '[%s] [INFO] %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S')" "$*"
}

warn() {
    printf '[%s] [WARN] %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S')" "$*" >&2
}

die() {
    printf '[%s] [ERROR] %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S')" "$*" >&2
    exit 1
}

warn_if_mnt_workdir() {
    case "${WORK_DIR}" in
        /mnt/*)
            warn "WORK_DIR='${WORK_DIR}' is on a /mnt/* mount (NTFS in WSL2 is ~10x slower)."
            warn "Strongly recommend using a native Linux path, e.g. --work-dir /root/r28s-delta-work."
            ;;
    esac
}

ensure_work_dirs() {
    mkdir -p "${DL_DIR}" "${SRC_DIR}" "${ART_DIR}" "${OUT_DIR}"
}

# ---------------------------------------------------------------------------
# Checksum & download helpers
# ---------------------------------------------------------------------------
verify_sha256() {
    local file="$1"
    local expected="$2"
    local got
    [ -f "${file}" ] || return 1
    got="$(sha256sum "${file}" | awk '{print tolower($1)}')"
    expected="$(printf '%s' "${expected}" | tr 'A-F' 'a-f')"
    [ "${got}" = "${expected}" ]
}

verify_b2() {
    local file="$1"
    local expected="$2"
    local got
    [ -f "${file}" ] || return 1
    got="$(b2sum "${file}" | awk '{print tolower($1)}')"
    expected="$(printf '%s' "${expected}" | tr 'A-F' 'a-f')"
    [ "${got}" = "${expected}" ]
}

download_file() {
    local dst="$1"
    local url="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fSL --retry 3 --connect-timeout 30 -o "${dst}" "${url}"
    elif command -v wget >/dev/null 2>&1; then
        wget -T 60 -t 3 -O "${dst}" "${url}"
    else
        die "Neither curl nor wget is available to download ${url}"
    fi
}

# find_or_fetch <filename> <expected_sha256> <url1> [url2 ...]
# Prints resolved absolute path inside DL_DIR on stdout (logs go to stderr).
find_or_fetch() {
    local filename="$1"
    local expected_sha256="$2"
    shift 2
    local dst="${DL_DIR}/${filename}"
    local cand

    mkdir -p "${DL_DIR}"

    if [ -f "${dst}" ]; then
        if verify_sha256 "${dst}" "${expected_sha256}"; then
            log "Using cached ${filename} (${dst})" >&2
            printf '%s\n' "${dst}"
            return 0
        else
            warn "Cached ${dst} failed SHA256 verification; removing."
            rm -f "${dst}"
        fi
    fi

    local search_dirs=(
        "${NANOPI_ROOT}/work/tools"
        "${NANOPI_ROOT}/work/tools/uboot-audit/dl"
        "/root/ipfire-2.x/cache"
        "/root/rkbin"
    )
    if [ -n "${IPFIRE_REPO}" ]; then
        search_dirs+=( "${IPFIRE_REPO}/cache" )
    fi

    for d in "${search_dirs[@]}"; do
        cand="${d}/${filename}"
        if [ -f "${cand}" ]; then
            if verify_sha256 "${cand}" "${expected_sha256}"; then
                log "Found verified local ${filename} at ${cand}; copying to ${dst}" >&2
                cp -f "${cand}" "${dst}.tmp"
                mv -f "${dst}.tmp" "${dst}"
                printf '%s\n' "${dst}"
                return 0
            else
                warn "Local candidate ${cand} failed SHA256 check; skipping."
            fi
        fi
    done

    local url
    for url in "$@"; do
        log "Downloading ${filename} from ${url} ..." >&2
        rm -f "${dst}.tmp"
        if download_file "${dst}.tmp" "${url}" >&2; then
            if verify_sha256 "${dst}.tmp" "${expected_sha256}"; then
                mv -f "${dst}.tmp" "${dst}"
                log "Verified ${filename} (SHA256 OK)" >&2
                printf '%s\n' "${dst}"
                return 0
            else
                warn "Downloaded ${filename} from ${url} failed SHA256 check."
                rm -f "${dst}.tmp"
            fi
        else
            warn "Download failed from ${url}"
            rm -f "${dst}.tmp"
        fi
    done

    die "Could not find or download verified ${filename} (expected SHA256: ${expected_sha256})"
}

# ---------------------------------------------------------------------------
# Line-ending & patch helpers
# ---------------------------------------------------------------------------
strip_cr_copy() {
    local src="$1"
    local dst="$2"
    [ -f "${src}" ] || die "strip_cr_copy: source file not found: ${src}"
    sed 's/\r$//' "${src}" > "${dst}"
}

apply_patch_crlf_safe() {
    local patchfile="$1"
    local strip_level="$2"
    [ -f "${patchfile}" ] || die "Patch file not found: ${patchfile}"
    log "Applying patch (-p${strip_level}): $(basename "${patchfile}")"
    sed 's/\r$//' "${patchfile}" | patch -N -p"${strip_level}" --batch -f
}

# ---------------------------------------------------------------------------
# QEMU binfmt_misc helper (for running aarch64 dracut inside target rootfs)
# ---------------------------------------------------------------------------
ensure_binfmt_aarch64() {
    local magic='7f454c460201010000000000000000000200b700'
    local entry='/proc/sys/fs/binfmt_misc/qemu-aarch64'
    local reg='/proc/sys/fs/binfmt_misc/register'
    local regline=':qemu-aarch64:M::\x7f\x45\x4c\x46\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\xb7\x00:\xff\xff\xff\xff\xff\xff\xff\x00\xff\xff\xff\xff\xff\xff\xff\xff\xfe\xff\xff\xff:/usr/bin/qemu-aarch64-static:FP'

    [ -x /usr/bin/qemu-aarch64-static ] || die "/usr/bin/qemu-aarch64-static not found or not executable"

    if [ ! -e /proc/sys/fs/binfmt_misc/status ]; then
        mount -t binfmt_misc binfmt_misc /proc/sys/fs/binfmt_misc 2>/dev/null || \
            die "binfmt_misc is not mounted and could not be mounted"
    fi

    if [ -e "${entry}" ] \
        && grep -q '^enabled$' "${entry}" \
        && grep -q "^magic ${magic}$" "${entry}" \
        && grep -q '^interpreter /usr/bin/qemu-aarch64-static$' "${entry}" \
        && grep -qE '^flags: .*F' "${entry}"; then
        log "binfmt_misc qemu-aarch64 registration OK"
        return 0
    fi

    log "Restoring binfmt_misc registration for qemu-aarch64..."
    # Disable any pre-existing conflicting entry with the same aarch64 ELF magic
    # (e.g. Ubuntu 24.04's /usr/libexec/qemu-binfmt/aarch64-binfmt-P)
    local f base
    for f in /proc/sys/fs/binfmt_misc/*; do
        [ -e "${f}" ] || continue
        base="$(basename "${f}")"
        case "${base}" in
            register|status) continue ;;
        esac
        if grep -q "^magic ${magic}$" "${f}" 2>/dev/null; then
            log "Disabling conflicting binfmt_misc entry: ${base}"
            printf '%s\n' -1 > "${f}" 2>/dev/null || true
        fi
    done
    [ -e "${entry}" ] && printf '%s\n' -1 > "${entry}" 2>/dev/null || true
    printf '%s\n' "${regline}" > "${reg}" || die "Failed to register qemu-aarch64 in ${reg}"

    if [ -e "${entry}" ] \
        && grep -q '^enabled$' "${entry}" \
        && grep -q "^magic ${magic}$" "${entry}" \
        && grep -q '^interpreter /usr/bin/qemu-aarch64-static$' "${entry}" \
        && grep -qE '^flags: .*F' "${entry}"; then
        log "binfmt_misc qemu-aarch64 restored successfully"
        return 0
    fi

    die "binfmt_misc qemu-aarch64 registration is still invalid after restore"
}
