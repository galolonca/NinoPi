#!/usr/bin/env bash
# Verify all 8 hardware-readiness assertions on a patched NanoPi R28S
# IPFire aarch64 image (read-only mounts).

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

UBOOT_BIN="${ART_DIR}/uboot/u-boot-rockchip.bin"
IMG=""

usage() {
    cat <<EOF
Usage: sudo $0 <image.img> [--uboot-bin <path>]
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --uboot-bin)
            [ $# -ge 2 ] || die "--uboot-bin requires a path"
            UBOOT_BIN="$2"
            shift 2
            ;;
        --uboot-bin=*)
            UBOOT_BIN="${1#*=}"
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        -*)
            die "Unknown option: $1"
            ;;
        *)
            if [ -z "${IMG}" ]; then
                IMG="$1"
                shift
            else
                die "Unexpected extra argument: $1"
            fi
            ;;
    esac
done

[ -n "${IMG}" ] || { usage >&2; die "Image path required."; }
[ -s "${IMG}" ] || die "Image not found or empty: ${IMG}"
[ "$(id -u)" -eq 0 ] || die "This script requires root privileges (run with sudo)."

MNT=""
cleanup() {
    local rc=$?
    set +e
    if [ -n "${MNT}" ]; then
        mountpoint -q "${MNT}/boot/efi" 2>/dev/null && umount "${MNT}/boot/efi"
        mountpoint -q "${MNT}/boot" 2>/dev/null && umount "${MNT}/boot"
        mountpoint -q "${MNT}" 2>/dev/null && umount "${MNT}"
        [ -d "${MNT}" ] && rmdir "${MNT}" 2>/dev/null || true
    fi
    exit "${rc}"
}
trap cleanup EXIT

PASSES=0
FAILS=0

pass() {
    PASSES="$(( PASSES + 1 ))"
    printf '[PASS] %s\n' "$*"
}

fail() {
    FAILS="$(( FAILS + 1 ))"
    printf '[FAIL] %s\n' "$*" >&2
}

log "=== Step 4: Verifying ${IMG} ==="

# 1. Partition table valid & p1 >= 32768 sectors (16 MiB)
PART_INFO="$(sfdisk -J "${IMG}" 2>/dev/null | python3 -c '
import json, sys
data = json.load(sys.stdin)
parts = data.get("partitiontable", {}).get("partitions", [])
if len(parts) < 3:
    sys.exit(1)
for i in range(3):
    print(parts[i]["start"], parts[i]["size"])
' || true)"

if [ -n "${PART_INFO}" ]; then
    read -r P1_START P1_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '1p')
    read -r P2_START P2_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '2p')
    read -r P3_START P3_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '3p')
    if [ "${P1_START}" -ge 32768 ]; then
        pass "1/8 Partition table valid (p1 start=${P1_START} >= 32768 sectors)"
    else
        fail "1/8 Partition 1 start=${P1_START} < 32768 sectors"
    fi
else
    fail "1/8 Partition table invalid or has fewer than 3 partitions"
    die "Cannot proceed without valid partition table."
fi

# 2. Bootloader bytes at 32 KiB match u-boot-rockchip.bin & Rockchip header magic
if [ -s "${UBOOT_BIN}" ]; then
    UBOOT_SIZE="$(stat -c '%s' "${UBOOT_BIN}")"
    MAGIC_HEX="$(dd if="${IMG}" bs=1 skip="$(( UBOOT_OFFSET_KB * 1024 ))" count=4 status=none | od -An -tx1 | tr -d ' \n')"
    if dd if="${IMG}" bs=1 skip="$(( UBOOT_OFFSET_KB * 1024 ))" count="${UBOOT_SIZE}" status=none | cmp -s - "${UBOOT_BIN}"; then
        # 'RKNS' = 524b4e53 (Rockchip v2 idbloader header used on RK3528)
        if [ "${MAGIC_HEX}" = "524b4e53" ]; then
            pass "2/8 Bootloader @32 KiB matches ${UBOOT_BIN} (${UBOOT_SIZE} B, magic=RKNS)"
        else
            fail "2/8 Bootloader matches file but unexpected magic=${MAGIC_HEX} (expected 524b4e53/RKNS)"
        fi
    else
        fail "2/8 Bootloader bytes @32 KiB do NOT match ${UBOOT_BIN}"
    fi
else
    fail "2/8 Reference U-Boot binary missing: ${UBOOT_BIN}"
fi

# Mount partitions read-only for checks 3..8
MNT="$(mktemp -d "${WORK_DIR}/mnt-verify.XXXXXX")"
mount -o "ro,loop,offset=$(( P3_START * 512 )),sizelimit=$(( P3_SIZE * 512 ))" "${IMG}" "${MNT}"
mount -o "ro,loop,offset=$(( P1_START * 512 )),sizelimit=$(( P1_SIZE * 512 ))" "${IMG}" "${MNT}/boot"
mount -o "ro,loop,offset=$(( P2_START * 512 )),sizelimit=$(( P2_SIZE * 512 ))" "${IMG}" "${MNT}/boot/efi"

# 3. Kernel Image exists & ARM64 magic 'ARMd' (41524d64) at offset 0x38
KERNEL_IMG="${MNT}/boot/vmlinuz-${KVER}"
if [ -s "${KERNEL_IMG}" ]; then
    K_MAGIC="$(dd if="${KERNEL_IMG}" bs=1 skip=56 count=4 status=none | od -An -tx1 | tr -d ' \n')"
    if [ "${K_MAGIC}" = "41524d64" ]; then
        pass "3/8 Kernel ${KERNEL_IMG} present (ARM64 magic ARMd @0x38)"
    else
        fail "3/8 Kernel ${KERNEL_IMG} has bad magic ${K_MAGIC} (expected 41524d64/ARMd)"
    fi
else
    fail "3/8 Kernel missing: /boot/vmlinuz-${KVER}"
fi

# 4. R28S DTB exists & FDT magic d00dfeed
DTB_PATH="${MNT}/boot/dtb-${KVER}/rockchip/rk3528-nanopi-r28s.dtb"
if [ -s "${DTB_PATH}" ]; then
    DTB_MAGIC="$(dd if="${DTB_PATH}" bs=1 count=4 status=none | od -An -tx1 | tr -d ' \n')"
    if [ "${DTB_MAGIC}" = "d00dfeed" ]; then
        pass "4/8 DTB rockchip/rk3528-nanopi-r28s.dtb present (FDT magic d00dfeed)"
    else
        fail "4/8 DTB has bad magic ${DTB_MAGIC} (expected d00dfeed)"
    fi
else
    fail "4/8 DTB missing: /boot/dtb-${KVER}/rockchip/rk3528-nanopi-r28s.dtb"
fi

# 5. boot.scr and uInit-<KVER> exist & uImage magic 27051956
BOOT_SCR="${MNT}/boot/boot.scr"
UINIT="${MNT}/boot/uInit-${KVER}"
scr_ok=0
uinit_ok=0
if [ -s "${BOOT_SCR}" ]; then
    SCR_MAGIC="$(dd if="${BOOT_SCR}" bs=1 count=4 status=none | od -An -tx1 | tr -d ' \n')"
    [ "${SCR_MAGIC}" = "27051956" ] && scr_ok=1
fi
if [ -s "${UINIT}" ]; then
    UI_MAGIC="$(dd if="${UINIT}" bs=1 count=4 status=none | od -An -tx1 | tr -d ' \n')"
    [ "${UI_MAGIC}" = "27051956" ] && uinit_ok=1
fi
if [ "${scr_ok}" -eq 1 ] && [ "${uinit_ok}" -eq 1 ]; then
    pass "5/8 boot.scr and uInit-${KVER} present (uImage magic 27051956)"
else
    fail "5/8 Invalid/missing boot.scr (ok=${scr_ok}) or uInit-${KVER} (ok=${uinit_ok})"
fi

# 6. uEnv.txt has no CR bytes and all required keys
UENV="${MNT}/boot/uEnv.txt"
if [ -s "${UENV}" ]; then
    uenv_err=""
    if python3 -c 'import sys; sys.exit(1 if b"\r" in open(sys.argv[1], "rb").read() else 0)' "${UENV}"; then
        :
    else
        uenv_err="${uenv_err} contains-CR"
    fi
    grep -q "^KVER=${KVER}$" "${UENV}" || uenv_err="${uenv_err} missing-KVER"
    grep -q "^console=ttyS0,1500000n8$" "${UENV}" || uenv_err="${uenv_err} missing-console"
    grep -q "^SERIAL-CONSOLE=ON$" "${UENV}" || uenv_err="${uenv_err} missing-SERIAL-CONSOLE"
    grep -q "^root_dev=UUID=" "${UENV}" || uenv_err="${uenv_err} missing-root_dev-UUID"
    if [ -z "${uenv_err}" ]; then
        pass "6/8 /boot/uEnv.txt valid (LF-only, KVER, console=ttyS0,1500000n8, SERIAL-CONSOLE, UUID)"
    else
        fail "6/8 /boot/uEnv.txt issues:${uenv_err}"
    fi
else
    fail "6/8 /boot/uEnv.txt missing"
fi

# 7. modules.dep, key drivers, and /usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin
MOD_DIR="${MNT}/lib/modules/${KVER}"
m7_err=""
[ -s "${MOD_DIR}/modules.dep" ] || m7_err="${m7_err} missing-modules.dep"
find "${MOD_DIR}" -name 'sdhci-of-dwcmshc.ko*' 2>/dev/null | grep -q . || m7_err="${m7_err} missing-sdhci-of-dwcmshc"
find "${MOD_DIR}" -name 'r8169.ko*' 2>/dev/null | grep -q . || m7_err="${m7_err} missing-r8169"
find "${MOD_DIR}" -name 'dwmac-rockchip.ko*' 2>/dev/null | grep -q . || m7_err="${m7_err} missing-dwmac-rockchip"
[ -s "${MNT}/usr/share/u-boot/nanopi_r28s/u-boot-rockchip.bin" ] || m7_err="${m7_err} missing-rootfs-uboot"
if [ -z "${m7_err}" ]; then
    pass "7/8 modules.dep, sdhci-of-dwcmshc, r8169, dwmac-rockchip, and rootfs U-Boot binary present"
else
    fail "7/8 Rootfs module/bootloader issues:${m7_err}"
fi

# 8. Confirm sdhci-of-dwcmshc is packed inside initramfs-<KVER>.img
INITRD="${MNT}/boot/initramfs-${KVER}.img"
if [ -s "${INITRD}" ]; then
    if python3 - "${INITRD}" <<'PYEOF'
import subprocess, sys

path = sys.argv[1]
data = open(path, "rb").read()
needle = b"sdhci-of-dwcmshc"

# Direct match (uncompressed cpio)
if needle in data:
    sys.exit(0)

# Scan for concatenated compressed streams (dracut prepends uncompressed early microcode)
signatures = [
    (b"\x28\xb5\x2f\xfd", ["zstd", "-dc"]),
    (b"\xfd\x37\x7a\x58\x5a\x00", ["xz", "-dc"]),
    (b"\x1f\x8b\x08", ["gzip", "-dc"]),
]

for magic, cmd in signatures:
    start = 0
    while True:
        idx = data.find(magic, start)
        if idx == -1:
            break
        proc = subprocess.Popen(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
        )
        out, _ = proc.communicate(data[idx:])
        if proc.returncode == 0 and needle in out:
            sys.exit(0)
        start = idx + 1

sys.exit(1)
PYEOF
    then
        pass "8/8 initramfs-${KVER}.img contains sdhci-of-dwcmshc"
    else
        fail "8/8 initramfs-${KVER}.img does NOT contain sdhci-of-dwcmshc"
    fi
else
    fail "8/8 initramfs missing: /boot/initramfs-${KVER}.img"
fi

log "Verification summary: ${PASSES} PASS, ${FAILS} FAIL"
[ "${FAILS}" -eq 0 ] || exit 1
exit 0
