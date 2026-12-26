#!/usr/bin/env bash
# Native ARM64 CI build stage runner for FULL IPFire 2.29 (Core 207)
# with the papasha1212 NanoPi R28S overlay (ZERO QEMU).
#
# Supports:
#   --mode core-only   (~555 core packages + kernel + U-Boot + flash images)
#   --mode full        (all 746 packages + 190 addons + ISO + flash images)
#   Automatic multi-stage checkpointing via exit code 75 when budget expires.

set -euo pipefail

STAGE="1"
MODE="core-only"
BUDGET_MINUTES="270"
OVERLAY_REPO="https://github.com/papasha1212/Adding-support-for-the-NanoPI-R28S-microcomputer-to-the-IPFire-system.git"
OVERLAY_BRANCH="nanopi-r28s"
BASE_COMMIT="01770bfe3172d5994b70881f5839a6f568fdb43c"
APPLY_BOOT_FIXES="false"
CHECKPOINT_IN=""
CHECKPOINT_OUT=""
OUT_DIR=""
STATUS_FILE=""

log() {
    printf '[%s] [STAGE %s] %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S')" "${STAGE}" "$*"
}

warn() {
    printf '[%s] [STAGE %s] [WARN] %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S')" "${STAGE}" "$*" >&2
}

die() {
    printf '[%s] [STAGE %s] [ERROR] %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S')" "${STAGE}" "$*" >&2
    if [ -n "${STATUS_FILE}" ]; then
        mkdir -p "$(dirname "${STATUS_FILE}")"
        printf 'done=error\nstamps=0\ncompleted_pkgs=0\n' > "${STATUS_FILE}"
    fi
    exit 1
}

usage() {
    cat <<EOF
Usage: sudo $0 --out-dir <path> [options]

Options:
  --stage <1|2|3>                   Stage number (default: 1)
  --mode <core-only|full>           Build mode (default: core-only)
  --budget-minutes <N>              Stop cleanly with checkpoint after N min (default: 270)
  --overlay-repo <url>              Overlay git repo URL
  --overlay-branch <branch>         Overlay git branch (default: nanopi-r28s)
  --base-commit <sha>               Upstream IPFire commit (default: ${BASE_COMMIT})
  --apply-r28s-boot-fixes <bool>    true|false (default: false)
  --checkpoint-in <path>            Input .tar.zst checkpoint from previous stage
  --checkpoint-out <path>           Output .tar.zst checkpoint if budget reached
  --out-dir <path>                  Output directory for logs/ and release/ (required)
  --status-file <path>              File receiving done=true|false|error summary
  -h, --help                        Show this help
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --stage)                  STAGE="$2"; shift 2 ;;
        --stage=*)                STAGE="${1#*=}"; shift ;;
        --mode)                   MODE="$2"; shift 2 ;;
        --mode=*)                 MODE="${1#*=}"; shift ;;
        --budget-minutes)         BUDGET_MINUTES="$2"; shift 2 ;;
        --budget-minutes=*)       BUDGET_MINUTES="${1#*=}"; shift ;;
        --overlay-repo)           OVERLAY_REPO="$2"; shift 2 ;;
        --overlay-repo=*)         OVERLAY_REPO="${1#*=}"; shift ;;
        --overlay-branch)         OVERLAY_BRANCH="$2"; shift 2 ;;
        --overlay-branch=*)       OVERLAY_BRANCH="${1#*=}"; shift ;;
        --base-commit)            BASE_COMMIT="$2"; shift 2 ;;
        --base-commit=*)          BASE_COMMIT="${1#*=}"; shift ;;
        --apply-r28s-boot-fixes)  APPLY_BOOT_FIXES="$2"; shift 2 ;;
        --apply-r28s-boot-fixes=*) APPLY_BOOT_FIXES="${1#*=}"; shift ;;
        --checkpoint-in)          CHECKPOINT_IN="$2"; shift 2 ;;
        --checkpoint-in=*)        CHECKPOINT_IN="${1#*=}"; shift ;;
        --checkpoint-out)         CHECKPOINT_OUT="$2"; shift 2 ;;
        --checkpoint-out=*)       CHECKPOINT_OUT="${1#*=}"; shift ;;
        --out-dir)                OUT_DIR="$2"; shift 2 ;;
        --out-dir=*)              OUT_DIR="${1#*=}"; shift ;;
        --status-file)            STATUS_FILE="$2"; shift 2 ;;
        --status-file=*)          STATUS_FILE="${1#*=}"; shift ;;
        -h|--help)                usage; exit 0 ;;
        *)                        die "Unknown argument: $1" ;;
    esac
done

[ -n "${OUT_DIR}" ] || die "--out-dir is required"
[ "$(id -u)" -eq 0 ] || die "Must run as root (use sudo)"
case "${MODE}" in
    core-only|full) ;;
    *) die "Invalid --mode '${MODE}' (expected core-only or full)" ;;
esac
case "${APPLY_BOOT_FIXES}" in
    true|false) ;;
    *) die "Invalid --apply-r28s-boot-fixes '${APPLY_BOOT_FIXES}' (expected true or false)" ;;
esac

mkdir -p "${OUT_DIR}/logs" "${OUT_DIR}/release"

# ---------------------------------------------------------------------------
# Preflight checks
# ---------------------------------------------------------------------------
log "Preflight: uname -m=$(uname -m), nproc=$(nproc)"
free -h
df -h

if ! unshare --mount --pid --fork --uts --ipc --net --mount-proc true 2>/dev/null; then
    die "unshare namespaces are not permitted in this environment"
fi

TIME_NS_SUPPORTED="true"
if ! unshare --time true 2>/dev/null; then
    warn "unshare --time not supported on this kernel; will set HAS_TIME_NAMESPACE=\"false\""
    TIME_NS_SUPPORTED="false"
fi

# ---------------------------------------------------------------------------
# Disk-aware work directory selection (/ vs /mnt)
# ---------------------------------------------------------------------------
ROOT_FREE_KB="$(df -Pk / | awk 'NR==2 {print $4}')"
BEST_BASE="/"
BEST_FREE_KB="${ROOT_FREE_KB}"

if [ -d /mnt ] && mountpoint -q /mnt 2>/dev/null && [ -w /mnt ]; then
    MNT_FREE_KB="$(df -Pk /mnt | awk 'NR==2 {print $4}')"
    if [ "${MNT_FREE_KB}" -gt "${BEST_FREE_KB}" ]; then
        BEST_BASE="/mnt"
        BEST_FREE_KB="${MNT_FREE_KB}"
    fi
fi

WORK_ROOT="${BEST_BASE%/}/ipfire-full-work"
IPFIRE_DIR="${WORK_ROOT}/ipfire-2.x"
OVERLAY_DIR="${WORK_ROOT}/overlay"
rm -rf "${WORK_ROOT}"
mkdir -p "${IPFIRE_DIR}"
log "Selected WORK_ROOT=${WORK_ROOT} ($(( BEST_FREE_KB / 1024 / 1024 )) GiB free)"

# ---------------------------------------------------------------------------
# Clone upstream IPFire at exact base commit
# ---------------------------------------------------------------------------
log "Cloning upstream IPFire base commit ${BASE_COMMIT} ..."
git init "${IPFIRE_DIR}"
git -C "${IPFIRE_DIR}" remote add origin https://git.ipfire.org/pub/git/ipfire-2.x.git

if git -C "${IPFIRE_DIR}" fetch --depth 1 origin "${BASE_COMMIT}" 2>/dev/null; then
    log "Fetched exact commit with --depth 1"
else
    log "Direct shallow commit fetch unavailable; fetching master --depth 250 ..."
    git -C "${IPFIRE_DIR}" fetch --depth 250 origin master
    if ! git -C "${IPFIRE_DIR}" cat-file -e "${BASE_COMMIT}^{commit}" 2>/dev/null; then
        log "Commit ${BASE_COMMIT} older than 250 commits; unshallowing master ..."
        git -C "${IPFIRE_DIR}" fetch --unshallow origin master
    fi
fi

git -C "${IPFIRE_DIR}" checkout -B nanopi-r28s "${BASE_COMMIT}"
ACTUAL_HEAD="$(git -C "${IPFIRE_DIR}" rev-parse HEAD)"
log "IPFire HEAD: ${ACTUAL_HEAD}"
[ "${ACTUAL_HEAD}" = "${BASE_COMMIT}" ] || die "HEAD mismatch: got ${ACTUAL_HEAD}, expected ${BASE_COMMIT}"

# ---------------------------------------------------------------------------
# Clone & apply friend's NanoPi R28S overlay
# ---------------------------------------------------------------------------
log "Cloning overlay ${OVERLAY_REPO} (branch ${OVERLAY_BRANCH}) ..."
git clone --depth 1 --branch "${OVERLAY_BRANCH}" "${OVERLAY_REPO}" "${OVERLAY_DIR}"
OVERLAY_SHA="$(git -C "${OVERLAY_DIR}" rev-parse HEAD)"
log "Overlay HEAD: ${OVERLAY_SHA}"

python3 - "${OVERLAY_DIR}" "${IPFIRE_DIR}" <<'PYEOF'
import pathlib, shutil, sys

overlay = pathlib.Path(sys.argv[1])
target = pathlib.Path(sys.argv[2])
include_dirs = ("config", "lfs", "src")

copied = 0
for top in include_dirs:
    src_top = overlay / top
    if not src_top.is_dir():
        continue
    for src in sorted(src_top.rglob("*")):
        if not src.is_file():
            continue
        rel = src.relative_to(overlay)
        dst = target / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        data = src.read_bytes()
        # Normalize CRLF -> LF on text overlay files (preserve binary files if any)
        if b"\x00" not in data:
            data = data.replace(b"\r\n", b"\n").replace(b"\r", b"\n")
        dst.write_bytes(data)
        shutil.copymode(src, dst)
        copied += 1

print(f"Applied {copied} overlay files into {target}")
PYEOF

log "Overlay git status in ${IPFIRE_DIR}:"
git -C "${IPFIRE_DIR}" status --short

# ---------------------------------------------------------------------------
# Apply minimal CI harness adjustments (lfs/Config, .config, make.sh)
# ---------------------------------------------------------------------------
RAM_MB="$(awk '/^MemTotal:/ {print int($2/1024)}' /proc/meminfo)"
log "Detected host RAM: ${RAM_MB} MiB"

python3 - "${IPFIRE_DIR}" "${TIME_NS_SUPPORTED}" "${RAM_MB}" "${APPLY_BOOT_FIXES}" <<'PYEOF'
import pathlib, sys

repo = pathlib.Path(sys.argv[1])
time_ns_ok = sys.argv[2] == "true"
ram_mb = int(sys.argv[3])
apply_boot_fixes = sys.argv[4] == "true"

def replace_once(path, old, new, label):
    raw = path.read_bytes()
    has_crlf = b"\r\n" in raw
    text = raw.replace(b"\r\n", b"\n").decode("utf-8")
    count = text.count(old)
    if count != 1:
        raise RuntimeError(f"{path}: [{label}] expected 1 match, found {count}")
    text = text.replace(old, new, 1)
    if has_crlf:
        text = text.replace("\n", "\r\n")
    path.write_bytes(text.encode("utf-8"))
    print(f"Patched {path.name}: {label}")

# 1. lfs/Config: stop recursive $(shell ...) re-evaluation per recipe line
cfg = repo / "lfs/Config"
replace_once(cfg, "PARALLELISM = $(shell", "PARALLELISM := $(shell", "PARALLELISM :=")
replace_once(
    cfg,
    "CCACHE_COMPILERCHECK += $(shell",
    "CCACHE_COMPILERCHECK := $(CCACHE_COMPILERCHECK) $(shell",
    "CCACHE_COMPILERCHECK :=",
)
replace_once(
    cfg,
    'wget -T 60 -t 1 -nv -U "IPFireSourceGrabber/2.x" $($(notdir $@)) -O $(DIR_TMP)/$(notdir $@)',
    'wget -T 60 -t 5 --waitretry=5 --retry-connrefused -nv -U "IPFireSourceGrabber/2.x" $($(notdir $@)) -O $(DIR_TMP)/$(notdir $@)',
    "LOAD wget retries",
)

# 2. .config: minimal ccache size + ramdisk when RAM allows
dotcfg = ['CCACHE_CACHE_SIZE="64M"']
if ram_mb >= 11000:
    dotcfg.append('ENABLE_RAMDISK="on"')
(repo / ".config").write_text("\n".join(dotcfg) + "\n", encoding="utf-8")
print(f"Wrote .config: {dotcfg}")

# 3. make.sh: disable ccache, disable --time if unsupported, add core-only skip,
#    checkpoint stop (exit 75), completion tracking, and cache pruning
makesh = repo / "make.sh"

if not time_ns_ok:
    replace_once(
        makesh,
        'HAS_TIME_NAMESPACE="true"\n',
        'HAS_TIME_NAMESPACE="false"\n',
        "disable time namespace",
    )

replace_once(
    makesh,
    '\t\t[CCACHE_COMPILERCHECK]="${CCACHE_COMPILERCHECK}"\n',
    '\t\t[CCACHE_COMPILERCHECK]="${CCACHE_COMPILERCHECK}"\n\t\t[CCACHE_DISABLE]="1"\n',
    "export CCACHE_DISABLE=1",
)

core_skip_re = (
    "qemu|qemu-ga|ffmpeg|samba|cifs-utils|netatalk|clamav|ovmf|libvirt|swtpm|"
    "spice|sdl2|tshark|frr|bird|dnsdist|haproxy|nginx|tor|vdr|vdr_streamdev|"
    "vdr_epgsearch|vdr_dvbapi|vdr_eepg|vdradmin|w_scan|mpd|mympd|mpc|"
    "shairport-sync|minidlna|gnump3d|transmission|bacula|borgbackup|postfix|"
    "fetchmail|freeradius|netsnmpd|nut|apcupsd|aws-cli|oci-python-sdk|oci-cli|"
    "amazon-ssm-agent|zabbix_agentd|nagios_nrpe|nagios-plugins|observium-agent|"
    "pmacct|nmap|sarg|stunnel|keepalived|fort-validator|wsdd|rsnapshot|cdrom|core-updates"
)

lfsmake2_old = """\t# Run the common check
\tlfsmakecommoncheck "${pkg}" "$@"
\t[ $? == 1 ] && return 0

\t# Download source outside of the toolchain
\tif ! make_pkg --network "${args[@]}" "${pkg}" download "$@"; then
\t\texiterror "Downloading ${pkg}"
\tfi

\t# Run install on the package
\tif ! make_pkg --chroot --timer "${args[@]}" "${pkg}" b2 install "$@"; then
\t\tprint_status FAIL

\t\texiterror "Building ${pkg}"
\tfi

\tprint_status DONE
}"""

lfsmake2_new = f"""\tlocal ci_key="${{pkg}}|$*"
\tif [ "${{CI_BUILD_MODE:-full}}" = "core-only" ]; then
\t\tcase "${{pkg}}" in
\t\t\t{core_skip_re})
\t\t\t\tprint_package "${{pkg}}" "$@"
\t\t\t\tprint_runtime 0
\t\t\t\tprint_status SKIP
\t\t\t\treturn 0
\t\t\t\t;;
\t\tesac
\tfi
\tif [ -f "${{LOG_DIR}}/.ci_completed_pkgs" ] && grep -Fxq -- "${{ci_key}}" "${{LOG_DIR}}/.ci_completed_pkgs"; then
\t\tprint_package "${{pkg}}" "$@"
\t\tprint_runtime 0
\t\tprint_status SKIP
\t\treturn 0
\tfi
\tif [ -n "${{CI_STOP_AT_EPOCH:-}}" ] && [ "$(date +%s)" -ge "${{CI_STOP_AT_EPOCH}}" ]; then
\t\techo "=== CI CHECKPOINT REACHED before ${{pkg}} ===" >&2
\t\tcleanrd
\t\texit 75
\tfi

\t# Run the common check
\tlfsmakecommoncheck "${{pkg}}" "$@"
\t[ $? == 1 ] && return 0

\t# Download source outside of the toolchain (with retries for transient SSL/network errors)
\tlocal dl_ok=0
\tlocal dl_try
\tfor dl_try in 1 2 3 4 5 6; do
\t\tif make_pkg --network "${{args[@]}}" "${{pkg}}" download "$@"; then
\t\t\tdl_ok=1
\t\t\tbreak
\t\tfi
\t\tif [ "${{dl_try}}" -lt 6 ]; then
\t\t\techo "=== WARN: Download attempt ${{dl_try}}/6 failed for ${{pkg}}, retrying in $((dl_try * 5))s ===" >&2
\t\t\tsleep "$((dl_try * 5))"
\t\tfi
\tdone
\tif [ "${{dl_ok}}" -ne 1 ]; then
\t\texiterror "Downloading ${{pkg}}"
\tfi

\t# Run install on the package
\tif ! make_pkg --chroot --timer "${{args[@]}}" "${{pkg}}" b2 install "$@"; then
\t\tprint_status FAIL

\t\texiterror "Building ${{pkg}}"
\tfi

\tprint_status DONE
\tprintf '%s\\n' "${{ci_key}}" >> "${{LOG_DIR}}/.ci_completed_pkgs"
\t# Keep runner disk free by removing large finished tarballs (except kernel/u-boot/atf/rkbin/qemu)
\tfind "${{CACHE_DIR}}" -maxdepth 1 -type f -size +5M \\
\t\t! -name 'linux-*' ! -name 'u-boot-*' ! -name 'arm-trusted-firmware-*' \\
\t\t! -name 'rk3528_*' ! -name 'qemu-*' -delete 2>/dev/null || true
}}"""

replace_once(makesh, lfsmake2_old, lfsmake2_new, "lfsmake2 CI hooks")

ipfiredist_old = """ipfiredist() {
\tlocal pkg="${1}"
\tshift

\t# Run the common check
\tlfsmakecommoncheck "${pkg}" "$@"
\t[ $? == 1 ] && return 0

\t# Run dist on the package
\tif ! make_pkg --chroot --timer "${pkg}" dist "$@"; then
\t\tprint_status FAIL

\t\texiterror "Packaging ${pkg}"
\tfi

\tprint_status DONE
}"""

ipfiredist_new = """ipfiredist() {
\tlocal pkg="${1}"
\tshift

\tlocal ci_key="${pkg}|$*"
\tif [ -f "${LOG_DIR}/.ci_completed_dists" ] && grep -Fxq -- "${ci_key}" "${LOG_DIR}/.ci_completed_dists"; then
\t\tprint_package "${pkg}" "$@"
\t\tprint_runtime 0
\t\tprint_status SKIP
\t\treturn 0
\tfi
\tif [ -n "${CI_STOP_AT_EPOCH:-}" ] && [ "$(date +%s)" -ge "${CI_STOP_AT_EPOCH}" ]; then
\t\techo "=== CI CHECKPOINT REACHED before dist:${pkg} ===" >&2
\t\tcleanrd
\t\texit 75
\tfi

\t# Run the common check
\tlfsmakecommoncheck "${pkg}" "$@"
\t[ $? == 1 ] && return 0

\t# Run dist on the package
\tif ! make_pkg --chroot --timer "${pkg}" dist "$@"; then
\t\tprint_status FAIL

\t\texiterror "Packaging ${pkg}"
\tfi

\tprint_status DONE
\tprintf '%s\\n' "${ci_key}" >> "${LOG_DIR}/.ci_completed_dists"
}"""

replace_once(makesh, ipfiredist_old, ipfiredist_new, "ipfiredist CI hooks")

replace_once(
    makesh,
    "\t# Build all packages\n\tbuild_packages\n",
    '\t# Build all packages (skipped in core-only mode)\n\tif [ "${CI_BUILD_MODE:-full}" != "core-only" ]; then\n\t\tbuild_packages\n\tfi\n',
    "skip build_packages in core-only mode",
)

# 4. Optional NanoPi R28S boot fixes (only when explicitly requested)
if apply_boot_fixes:
    ub = repo / "lfs/u-boot"
    replace_once(
        ub,
        'CONFIG_BOOTCOMMAND="console=ttyS0,1500000n8;bootflow scan -lb"',
        'CONFIG_BOOTCOMMAND="setenv console ttyS0,1500000n8; bootflow scan -lb"',
        "R28S BOOTCOMMAND setenv console",
    )
    replace_once(
        ub,
        'make CROSS_COMPILE="" BL31=$(DIR_DL)/$(RK3528_BL31) ROCKCHIP_TPL=$(DIR_DL)/$(RK3528_TPL) HOSTCC="gcc $(CFLAGS)"',
        'make $(MAKETUNING) CROSS_COMPILE="" BL31=$(DIR_DL)/$(RK3528_BL31) ROCKCHIP_TPL=$(DIR_DL)/$(RK3528_TPL) HOSTCC="gcc $(CFLAGS)"',
        "R28S U-Boot MAKETUNING",
    )

    fi = repo / "lfs/flash-images"
    fi_old = "\tcp -v $(IMG) $(IMG).nanopi_r28s\n"
    fi_new = (
        "\tcp -v $(IMG) $(IMG).nanopi_r28s\n"
        "\tmcopy -i $(IMG).nanopi_r28s@@$(call TO_BYTES,$(OFFSET_BOOT)) ::uEnv.txt $(DIR_TMP)/uEnv.r28s.txt && \\\n"
        "\ttr -d '\\r' < $(DIR_TMP)/uEnv.r28s.txt > $(DIR_TMP)/uEnv.r28s.clean && \\\n"
        "\t(grep -q '^console=' $(DIR_TMP)/uEnv.r28s.clean || echo 'console=ttyS0,1500000n8' >> $(DIR_TMP)/uEnv.r28s.clean) && \\\n"
        "\tmcopy -o -i $(IMG).nanopi_r28s@@$(call TO_BYTES,$(OFFSET_BOOT)) $(DIR_TMP)/uEnv.r28s.clean ::uEnv.txt && \\\n"
        "\trm -f $(DIR_TMP)/uEnv.r28s.txt $(DIR_TMP)/uEnv.r28s.clean\n"
    )
    replace_once(fi, fi_old, fi_new, "R28S uEnv.txt console=ttyS0,1500000n8")
else:
    print("Leaving friend's overlay boot config verbatim (apply_r28s_boot_fixes=false)")
PYEOF

# Sanity syntax check on patched make.sh
bash -n "${IPFIRE_DIR}/make.sh"

# ---------------------------------------------------------------------------
# Restore checkpoint if provided
# ---------------------------------------------------------------------------
if [ -n "${CHECKPOINT_IN}" ]; then
    [ -s "${CHECKPOINT_IN}" ] || die "Checkpoint file missing or empty: ${CHECKPOINT_IN}"
    log "Restoring checkpoint from ${CHECKPOINT_IN} ..."
    tar --numeric-owner --same-permissions -I 'zstd -dc' -xf "${CHECKPOINT_IN}" -C "${IPFIRE_DIR}"
    RESTORED_STAMPS="$(find "${IPFIRE_DIR}/log_aarch64" -maxdepth 1 -type f 2>/dev/null | wc -l || echo 0)"
    RESTORED_DONE="$(wc -l < "${IPFIRE_DIR}/log_aarch64/.ci_completed_pkgs" 2>/dev/null || echo 0)"
    log "Checkpoint restored: stamps=${RESTORED_STAMPS}, completed_pkgs=${RESTORED_DONE}"
fi

# ---------------------------------------------------------------------------
# Download official prebuilt toolchain if not already extracted
# ---------------------------------------------------------------------------
if [ ! -e "${IPFIRE_DIR}/build_aarch64/tools_aarch64/.toolchain-successful" ]; then
    log "Downloading official prebuilt aarch64 toolchain ..."
    tc_ok=0
    for tc_try in 1 2 3 4; do
        if (cd "${IPFIRE_DIR}" && ./make.sh gettoolchain); then
            tc_ok=1
            break
        fi
        if [ "${tc_try}" -lt 4 ]; then
            warn "gettoolchain attempt ${tc_try}/4 failed, retrying in $((tc_try * 5))s ..."
            sleep "$((tc_try * 5))"
        fi
    done
    [ "${tc_ok}" -eq 1 ] || die "Failed to download official prebuilt aarch64 toolchain after 4 attempts"
fi

# ---------------------------------------------------------------------------
# Run native ARM64 IPFire build with clean checkpoint budget
# ---------------------------------------------------------------------------
CI_STOP_AT_EPOCH="$(( $(date +%s) + BUDGET_MINUTES * 60 ))"
log "Starting ./make.sh build (mode=${MODE}, budget=${BUDGET_MINUTES}m, stop_at=$(date -u -d "@${CI_STOP_AT_EPOCH}" '+%Y-%m-%d %H:%M:%S UTC')) ..."

set +e
(
    cd "${IPFIRE_DIR}"
    CI_STOP_AT_EPOCH="${CI_STOP_AT_EPOCH}" \
    CI_BUILD_MODE="${MODE}" \
    ./make.sh build
)
BUILD_RC=$?
set -e

log "./make.sh build exited with RC=${BUILD_RC}"

# Unmount any leftover mounts under build_aarch64 cleanly
if [ -d "${IPFIRE_DIR}/build_aarch64" ]; then
    findmnt -R -n -o TARGET "${IPFIRE_DIR}/build_aarch64" 2>/dev/null \
        | sort -r \
        | xargs -r umount -l || true
fi

# Always collect logs
LOG_DST="${OUT_DIR}/logs"
mkdir -p "${LOG_DST}"
for lf in _build.ipfire.log _build.preparation.log _build.packages.log .ci_completed_pkgs .ci_completed_dists; do
    if [ -f "${IPFIRE_DIR}/log_aarch64/${lf}" ]; then
        cp -f "${IPFIRE_DIR}/log_aarch64/${lf}" "${LOG_DST}/"
    fi
done
ls -la "${IPFIRE_DIR}/log_aarch64" > "${LOG_DST}/log_aarch64_listing.txt" 2>&1 || true

STAMPS_COUNT="$(find "${IPFIRE_DIR}/log_aarch64" -maxdepth 1 -type f 2>/dev/null | wc -l || echo 0)"
COMPLETED_COUNT="$(wc -l < "${IPFIRE_DIR}/log_aarch64/.ci_completed_pkgs" 2>/dev/null || echo 0)"

write_status() {
    local val="$1"
    if [ -n "${STATUS_FILE}" ]; then
        mkdir -p "$(dirname "${STATUS_FILE}")"
        printf 'done=%s\nstamps=%s\ncompleted_pkgs=%s\n' "${val}" "${STAMPS_COUNT}" "${COMPLETED_COUNT}" > "${STATUS_FILE}"
    fi
}

# ---------------------------------------------------------------------------
# Handle build outcome
# ---------------------------------------------------------------------------
if [ "${BUILD_RC}" -eq 0 ]; then
    log "=== BUILD COMPLETE! Staging release artifacts ==="
    REL_DIR="${OUT_DIR}/release"
    mkdir -p "${REL_DIR}"

    if [ -d "${IPFIRE_DIR}/images_aarch64" ]; then
        find "${IPFIRE_DIR}/images_aarch64" -maxdepth 1 -type f \
            \( -name '*.img.xz' -o -name '*.b2' -o -name '*.iso' \) \
            -exec cp -f {} "${REL_DIR}/" \;
    fi

    UBOOT_ROOTFS_BIN="${IPFIRE_DIR}/build_aarch64/usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin"
    if [ -s "${UBOOT_ROOTFS_BIN}" ]; then
        cp -f "${UBOOT_ROOTFS_BIN}" "${REL_DIR}/u-boot-rockchip.bin"
    fi

    (
        cd "${REL_DIR}"
        for f in *; do
            [ -f "${f}" ] || continue
            sha256sum "${f}" > "${f}.sha256"
        done
    )

    # Inline read-only verification of the produced NanoPi R28S image
    R28S_XZ="${REL_DIR}/ipfire-2.29-core207-aarch64-nanopi_r28s.img.xz"
    VERIFY_LOG="${REL_DIR}/verify-r28s.log"
    if [ -s "${R28S_XZ}" ]; then
        log "Running inline read-only verification on ${R28S_XZ} ..."
        TMP_VIMG="$(mktemp "${WORK_ROOT}/verify-r28s.XXXXXX.img")"
        VMNT="$(mktemp -d "${WORK_ROOT}/mnt-verify.XXXXXX")"
        verify_cleanup() {
            set +e
            mountpoint -q "${VMNT}/boot/efi" 2>/dev/null && umount "${VMNT}/boot/efi"
            mountpoint -q "${VMNT}/boot" 2>/dev/null && umount "${VMNT}/boot"
            mountpoint -q "${VMNT}" 2>/dev/null && umount "${VMNT}"
            rmdir "${VMNT}" 2>/dev/null || true
            rm -f "${TMP_VIMG}"
        }
        trap verify_cleanup EXIT

        xz -dc -T0 "${R28S_XZ}" > "${TMP_VIMG}"
        {
            echo "=== IPFire Full ARM64 NanoPi R28S Verification ==="
            echo "image: $(basename "${R28S_XZ}")"
            echo "apply_r28s_boot_fixes: ${APPLY_BOOT_FIXES}"

            PART_INFO="$(sfdisk -J "${TMP_VIMG}" | python3 -c '
import json, sys
p = json.load(sys.stdin)["partitiontable"]["partitions"]
for i in range(3):
    print(p[i]["start"], p[i]["size"])
')"
            read -r P1_START P1_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '1p')
            read -r P2_START P2_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '2p')
            read -r P3_START P3_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '3p')
            [ "${P1_START}" -ge 32768 ] && echo "[PASS] p1 start=${P1_START} >= 32768" || echo "[FAIL] p1 start=${P1_START} < 32768"

            MAGIC_HEX="$(dd if="${TMP_VIMG}" bs=1 skip=32768 count=4 status=none | od -An -tx1 | tr -d ' \n')"
            if [ -s "${REL_DIR}/u-boot-rockchip.bin" ]; then
                USIZE="$(stat -c '%s' "${REL_DIR}/u-boot-rockchip.bin")"
                if dd if="${TMP_VIMG}" bs=1 skip=32768 count="${USIZE}" status=none | cmp -s - "${REL_DIR}/u-boot-rockchip.bin"; then
                    echo "[PASS] Bootloader @32 KiB matches u-boot-rockchip.bin (${USIZE} B, magic=${MAGIC_HEX})"
                else
                    echo "[FAIL] Bootloader @32 KiB mismatch (magic=${MAGIC_HEX})"
                fi
            fi

            mount -o "ro,loop,offset=$(( P3_START * 512 )),sizelimit=$(( P3_SIZE * 512 ))" "${TMP_VIMG}" "${VMNT}"
            mount -o "ro,loop,offset=$(( P1_START * 512 )),sizelimit=$(( P1_SIZE * 512 ))" "${TMP_VIMG}" "${VMNT}/boot"
            mount -o "ro,loop,offset=$(( P2_START * 512 )),sizelimit=$(( P2_SIZE * 512 ))" "${TMP_VIMG}" "${VMNT}/boot/efi"

            KVER="6.18.67-ipfire"
            KM="$(dd if="${VMNT}/boot/vmlinuz-${KVER}" bs=1 skip=56 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
            [ "${KM}" = "41524d64" ] && echo "[PASS] Kernel ARMd magic OK" || echo "[FAIL] Kernel magic=${KM}"

            DM="$(dd if="${VMNT}/boot/dtb-${KVER}/rockchip/rk3528-nanopi-r28s.dtb" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
            [ "${DM}" = "d00dfeed" ] && echo "[PASS] DTB rk3528-nanopi-r28s.dtb magic OK" || echo "[FAIL] DTB magic=${DM}"

            SM="$(dd if="${VMNT}/boot/boot.scr" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
            UM="$(dd if="${VMNT}/boot/uInit-${KVER}" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
            [ "${SM}" = "27051956" ] && [ "${UM}" = "27051956" ] && echo "[PASS] boot.scr & uInit uImage magic OK" || echo "[FAIL] boot.scr=${SM} uInit=${UM}"

            if [ -f "${VMNT}/boot/uEnv.txt" ]; then
                echo "--- uEnv.txt ---"
                cat "${VMNT}/boot/uEnv.txt"
                if python3 -c 'import sys; sys.exit(1 if b"\r" in open(sys.argv[1],"rb").read() else 0)' "${VMNT}/boot/uEnv.txt"; then
                    echo "[PASS] uEnv.txt LF-only"
                else
                    echo "[FAIL] uEnv.txt contains CR"
                fi
                if grep -q '^console=ttyS0,1500000n8$' "${VMNT}/boot/uEnv.txt"; then
                    echo "[PASS] uEnv.txt has console=ttyS0,1500000n8"
                elif [ "${APPLY_BOOT_FIXES}" = "true" ]; then
                    echo "[FAIL] uEnv.txt missing console=ttyS0,1500000n8"
                else
                    echo "[INFO] uEnv.txt has no console=ttyS0,1500000n8 (expected with apply_r28s_boot_fixes=false)"
                fi
            else
                echo "[FAIL] uEnv.txt missing"
            fi

            for mod in sdhci-of-dwcmshc dwmac-rk r8169; do
                if find "${VMNT}/lib/modules/${KVER}" -name "${mod}.ko*" 2>/dev/null | grep -q .; then
                    echo "[PASS] module ${mod}.ko* present"
                else
                    echo "[FAIL] module ${mod}.ko* missing"
                fi
            done

            if python3 - "${VMNT}/boot/initramfs-${KVER}.img" <<'PYIN'
import subprocess, sys
data = open(sys.argv[1], "rb").read()
needle = b"sdhci-of-dwcmshc"
if needle in data:
    sys.exit(0)
for magic, cmd in ((b"\x28\xb5\x2f\xfd", ["zstd", "-dc"]), (b"\xfd\x37\x7a\x58\x5a\x00", ["xz", "-dc"]), (b"\x1f\x8b\x08", ["gzip", "-dc"])):
    pos = 0
    while True:
        idx = data.find(magic, pos)
        if idx == -1:
            break
        p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        out, _ = p.communicate(data[idx:])
        if p.returncode == 0 and needle in out:
            sys.exit(0)
        pos = idx + 1
sys.exit(1)
PYIN
            then
                echo "[PASS] initramfs contains sdhci-of-dwcmshc"
            else
                echo "[FAIL] initramfs missing sdhci-of-dwcmshc"
            fi
        } | tee "${VERIFY_LOG}"

        verify_cleanup
        trap - EXIT
    else
        warn "Expected image not found for verification: ${R28S_XZ}"
    fi

    ls -lh "${REL_DIR}"
    write_status "true"
    exit 0
fi

if [ "${BUILD_RC}" -eq 75 ]; then
    [ -n "${CHECKPOINT_OUT}" ] || die "Reached checkpoint budget (RC=75) but --checkpoint-out was not set"
    mkdir -p "$(dirname "${CHECKPOINT_OUT}")"
    log "=== CHECKPOINT (RC=75): archiving build state (stamps=${STAMPS_COUNT}, completed_pkgs=${COMPLETED_COUNT}) ==="
    TAR_ITEMS=( "build_aarch64" "log_aarch64" )
    [ -d "${IPFIRE_DIR}/images_aarch64" ] && TAR_ITEMS+=( "images_aarch64" )
    tar --numeric-owner \
        --exclude='build_aarch64/tmp/*' \
        --exclude='build_aarch64/proc/*' \
        --exclude='build_aarch64/sys/*' \
        --exclude='build_aarch64/dev/*' \
        --exclude='build_aarch64/usr/src/*' \
        -I 'zstd -T0 -3' \
        -cf "${CHECKPOINT_OUT}" \
        -C "${IPFIRE_DIR}" \
        "${TAR_ITEMS[@]}"
    ls -lh "${CHECKPOINT_OUT}"
    write_status "false"
    exit 0
fi

warn "Build failed with RC=${BUILD_RC} (stamps=${STAMPS_COUNT}, completed_pkgs=${COMPLETED_COUNT})"
if [ -f "${IPFIRE_DIR}/log_aarch64/_build.ipfire.log" ]; then
    echo "=== Last 100 lines of _build.ipfire.log ===" >&2
    tail -n 100 "${IPFIRE_DIR}/log_aarch64/_build.ipfire.log" >&2 || true
fi
write_status "error"
exit "${BUILD_RC}"
