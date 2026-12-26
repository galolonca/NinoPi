#!/usr/bin/env bash
# Check (and optionally install with --install) host build dependencies
# for native x86_64 cross-compilation of U-Boot, Linux 6.18.67, and
# IPFire aarch64 image patching.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

INSTALL=0
for arg in "$@"; do
    case "${arg}" in
        --install) INSTALL=1 ;;
        -h|--help)
            echo "Usage: $0 [--install]"
            exit 0
            ;;
        *)
            die "Unknown argument: ${arg}"
            ;;
    esac
done

REQUIRED_CMDS=(
    "${CROSS_COMPILE}gcc"
    gcc
    make
    bison
    flex
    bc
    openssl
    perl
    python3
    patch
    tar
    xz
    zstd
    cpio
    dtc
    swig
    sfdisk
    depmod
    mount
    umount
    losetup
    qemu-aarch64-static
    rsync
    sha256sum
    b2sum
    cmp
    dd
)

REQUIRED_DEB_PKGS=(
    libssl-dev
    libgnutls28-dev
    libelf-dev
    zlib1g-dev
    python3-dev
    python3-setuptools
    python3-pyelftools
    python3-yaml
)

# Command -> Ubuntu/Debian package mapping
cmd_to_pkg() {
    case "$1" in
        "${CROSS_COMPILE}gcc") echo "gcc-aarch64-linux-gnu" ;;
        gcc|make) echo "build-essential" ;;
        dtc) echo "device-tree-compiler" ;;
        sfdisk) echo "fdisk" ;;
        depmod) echo "kmod" ;;
        mount|umount|losetup) echo "util-linux" ;;
        qemu-aarch64-static) echo "qemu-user-static" ;;
        sha256sum|b2sum|dd) echo "coreutils" ;;
        cmp) echo "diffutils" ;;
        xz) echo "xz-utils" ;;
        *) echo "$1" ;;
    esac
}

missing_cmds=()
missing_pkgs=()

add_unique_pkg() {
    local pkg="$1"
    local existing
    for existing in "${missing_pkgs[@]:-}"; do
        [ "${existing}" = "${pkg}" ] && return 0
    done
    missing_pkgs+=( "${pkg}" )
}

log "Checking required host commands..."
for cmd in "${REQUIRED_CMDS[@]}"; do
    if ! command -v "${cmd}" >/dev/null 2>&1; then
        missing_cmds+=( "${cmd}" )
        add_unique_pkg "$(cmd_to_pkg "${cmd}")"
    fi
done

# Require either curl or wget
if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
    missing_cmds+=( "curl|wget" )
    add_unique_pkg "curl"
fi

# Check headers/python packages on Debian/Ubuntu
if command -v dpkg >/dev/null 2>&1; then
    log "Checking required Debian/Ubuntu development packages..."
    for pkg in "${REQUIRED_DEB_PKGS[@]}"; do
        if ! dpkg -s "${pkg}" >/dev/null 2>&1; then
            add_unique_pkg "${pkg}"
        fi
    done
else
    warn "dpkg not found; skipping dev-header package checks (verify manually: ${REQUIRED_DEB_PKGS[*]})."
fi

# Ensure mkimage/dumpimage are available (note: step 01 also builds them from U-Boot 2026.10)
if ! command -v mkimage >/dev/null 2>&1; then
    log "Note: host mkimage not installed; will use mkimage built by 01-build-uboot.sh."
fi

if [ "${#missing_pkgs[@]}" -eq 0 ] && [ "${#missing_cmds[@]}" -eq 0 ]; then
    log "All required dependencies are present."
    log "  CROSS_COMPILE=${CROSS_COMPILE} ($(${CROSS_COMPILE}gcc --version | head -n 1))"
    log "  gcc=$(gcc --version | head -n 1)"
    log "  JOBS=${JOBS}"
    exit 0
fi

warn "Missing commands: ${missing_cmds[*]:-(none)}"
warn "Missing packages: ${missing_pkgs[*]:-(none)}"

if [ "${INSTALL}" -eq 1 ]; then
    if ! command -v apt-get >/dev/null 2>&1; then
        die "--install is only supported on Debian/Ubuntu (apt-get not found)."
    fi
    if [ "$(id -u)" -ne 0 ]; then
        die "--install requires root privileges (run with sudo)."
    fi
    log "Installing missing packages via apt-get..."
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-install-recommends "${missing_pkgs[@]}"
    log "Dependencies installed successfully."
    exit 0
fi

cat >&2 <<EOF

Install missing dependencies on Ubuntu/Debian with:
  sudo apt-get update && sudo apt-get install -y --no-install-recommends ${missing_pkgs[*]}

Or re-run with:
  sudo $0 --install
EOF
exit 1
