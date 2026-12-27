#!/usr/bin/env bash
# Build bootable Alpine Linux v3.23 (aarch64) R28S-OS raw disk image for NanoPi R28S.
# Uses explicit sfdisk MBR (p1 FAT32 @ 16 MiB, p2 ext4 with deterministic PARTUUID)
# and writes verified U-Boot 2026.10 at offset 32 KiB.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

COMPRESS=0
XZ_LEVEL=3
OUT_IMG="${COS_OUT_DIR}/${DEFAULT_OS_IMG_NAME}"

while [ $# -gt 0 ]; do
    case "$1" in
        --out-img)    OUT_IMG="$2"; shift 2 ;;
        --out-img=*)  OUT_IMG="${1#*=}"; shift ;;
        --compress)   COMPRESS=1; shift ;;
        --xz-level)   XZ_LEVEL="$2"; shift 2 ;;
        --xz-level=*) XZ_LEVEL="${1#*=}"; shift ;;
        -h|--help)
            echo "Usage: sudo $0 [--out-img <path>] [--compress] [--xz-level 1..9]"
            exit 0
            ;;
        *) die "Unknown argument: $1" ;;
    esac
done

[ "$(id -u)" -eq 0 ] || die "Must run as root (use sudo)"
cos_ensure_dirs
START_TS="$(date +%s)"
log "=== [4/5] Building ${OS_NAME} ${OS_VER} Alpine ${ALPINE_BRANCH} aarch64 rootfs image ==="

UB_ART="${COS_ART_DIR}/uboot"
K_ART="${COS_ART_DIR}/kernel"
W_ART="${COS_ART_DIR}/webui"

[ -s "${UB_ART}/u-boot-rockchip.bin" ] || die "Missing ${UB_ART}/u-boot-rockchip.bin (run 01-build-uboot.sh)"
[ -s "${K_ART}/boot/Image" ] || die "Missing ${K_ART}/boot/Image (run 02-build-kernel.sh)"
[ -s "${K_ART}/boot/dtbs/rockchip/rk3528-nanopi-r28s.dtb" ] || die "Missing R28S DTB"
[ -s "${W_ART}/r28s-webui" ] || die "Missing ${W_ART}/r28s-webui (run 03-build-webui.sh)"

ACTUAL_KREL="$(cat "${K_ART}/kernelrelease.txt")"
[ -d "${K_ART}/modules/lib/modules/${ACTUAL_KREL}" ] || die "Missing kernel modules dir for ${ACTUAL_KREL}"

if [ -x "${UB_ART}/mkimage" ]; then
    MKIMAGE="${UB_ART}/mkimage"
elif command -v mkimage >/dev/null 2>&1; then
    MKIMAGE="$(command -v mkimage)"
else
    die "mkimage not found"
fi

# Fetch & verify latest Alpine minirootfs for ALPINE_BRANCH
LATEST_YAML="${COS_DL_DIR}/alpine-latest-releases.yaml"
download_file "${LATEST_YAML}" "${ALPINE_MIRROR}/releases/aarch64/latest-releases.yaml"

read -r ALPINE_FILE ALPINE_SHA256 < <(python3 - "${LATEST_YAML}" <<'PYEOF'
import re, sys
txt = open(sys.argv[1], "r", encoding="utf-8").read()
for block in re.split(r"(?m)^-(?:\s+|$)", txt):
    if re.search(r"(?m)^\s*flavor:\s*alpine-minirootfs\s*$", block):
        mf = re.search(r"(?m)^\s*file:\s*(alpine-minirootfs-[^\s]+\.tar\.gz)\s*$", block)
        ms = re.search(r"(?m)^\s*sha256:\s*([0-9a-fA-F]{64})\s*$", block)
        if mf and ms:
            print(mf.group(1), ms.group(1).lower())
            sys.exit(0)
raise SystemExit("alpine-minirootfs entry not found in latest-releases.yaml")
PYEOF
)

log "Resolved Alpine minirootfs: ${ALPINE_FILE} (SHA256 ${ALPINE_SHA256})"
ALPINE_TAR="$(find_or_fetch "${ALPINE_FILE}" "${ALPINE_SHA256}" "${ALPINE_MIRROR}/releases/aarch64/${ALPINE_FILE}")"

# Prepare loop devices & cleanup trap
mkdir -p "$(dirname "${OUT_IMG}")"
TMP_IMG="${OUT_IMG}.building"
rm -f "${TMP_IMG}"
truncate -s "${IMG_SIZE_MIB}M" "${TMP_IMG}"

# Partition MBR: leave 16 MiB gap at start (sector 32768) for U-Boot @ 32 KiB
P1_START=32768
P1_SECTORS="$(( BOOT_PART_MIB * 2048 ))"
P2_START="$(( P1_START + P1_SECTORS ))"

sfdisk --quiet "${TMP_IMG}" <<EOF
label: dos
label-id: 0x28520000
unit: sectors

1 : start=${P1_START}, size=${P1_SECTORS}, type=c, bootable
2 : start=${P2_START}, type=83
EOF

LOOP_DEV=""
MNT="$(mktemp -d "${COS_WORK_DIR}/mnt-os.XXXXXX")"

unmount_safe() {
    local p="$1"
    if [ -n "${p}" ] && mountpoint -q "${p}" 2>/dev/null; then
        umount "${p}" || umount -l "${p}" || true
    fi
}

cleanup() {
    local rc=$?
    set +e
    if [ -n "${MNT}" ]; then
        unmount_safe "${MNT}/usr/bin/qemu-aarch64-static"
        unmount_safe "${MNT}/dev/pts"
        unmount_safe "${MNT}/dev"
        unmount_safe "${MNT}/proc"
        unmount_safe "${MNT}/sys"
        unmount_safe "${MNT}/tmp"
        unmount_safe "${MNT}/boot"
        unmount_safe "${MNT}"
        rmdir "${MNT}" 2>/dev/null || true
    fi
    if [ -n "${LOOP_DEV}" ]; then
        losetup -d "${LOOP_DEV}" 2>/dev/null || true
    fi
    if [ "${rc}" -ne 0 ] && [ -f "${TMP_IMG}" ]; then
        rm -f "${TMP_IMG}"
    fi
    exit "${rc}"
}
trap cleanup EXIT

LOOP_DEV="$(losetup --find --show --partscan "${TMP_IMG}")"
partprobe "${LOOP_DEV}" 2>/dev/null || true
udevadm settle 2>/dev/null || sleep 1

P1_DEV="${LOOP_DEV}p1"
P2_DEV="${LOOP_DEV}p2"
[ -b "${P1_DEV}" ] && [ -b "${P2_DEV}" ] || die "Partition devices missing on ${LOOP_DEV}"

mkfs.vfat -F 32 -n R28SBOOT "${P1_DEV}" >/dev/null
mkfs.ext4 -F -L R28SROOT -O metadata_csum,^orphan_file "${P2_DEV}" >/dev/null

ACTUAL_PARTUUID="$(blkid -s PARTUUID -o value "${P2_DEV}")"
log "Root partition PARTUUID: ${ACTUAL_PARTUUID}"
[ -n "${ACTUAL_PARTUUID}" ] || ACTUAL_PARTUUID="${ROOT_PARTUUID}"

mount "${P2_DEV}" "${MNT}"
mkdir -p "${MNT}/boot"
mount "${P1_DEV}" "${MNT}/boot"

log "Extracting Alpine minirootfs ..."
tar -xpf "${ALPINE_TAR}" -C "${MNT}" --numeric-owner

# Configure APK repos & DNS for chroot
cat > "${MNT}/etc/apk/repositories" <<EOF
${ALPINE_MIRROR}/main
${ALPINE_MIRROR}/community
EOF
cp -f /etc/resolv.conf "${MNT}/etc/resolv.conf"

# Mount pseudo-filesystems for chroot
mount -t proc proc "${MNT}/proc"
mount -t sysfs sysfs "${MNT}/sys"
mount --bind /dev "${MNT}/dev"
mount --bind /dev/pts "${MNT}/dev/pts"
mount -t tmpfs tmpfs "${MNT}/tmp"

if [ "${HOST_ARCH}" != "aarch64" ]; then
    ensure_binfmt_aarch64
    touch "${MNT}/usr/bin/qemu-aarch64-static"
    mount --bind /usr/bin/qemu-aarch64-static "${MNT}/usr/bin/qemu-aarch64-static"
fi

# Install IPFire-class router/VPN/container/diagnostic Alpine packages (verified present in v3.23)
log "Installing Alpine ${ALPINE_BRANCH} router & Android sandbox packages ..."
chroot "${MNT}" /sbin/apk update
chroot "${MNT}" /sbin/apk add --no-cache \
    alpine-base openrc eudev eudev-openrc kmod \
    ca-certificates tzdata bash shadow sudo openssh chrony \
    iproute2 iproute2-tc nftables iptables iptables-legacy ipset conntrack-tools \
    ethtool bridge-utils ppp ppp-pppoe vlan iputils \
    dnsmasq hostapd wpa_supplicant iw wireless-regdb \
    wireguard-tools openvpn strongswan stunnel tor sing-box \
    docker docker-cli containerd runc android-tools squashfs-tools fuse3 zram-init \
    util-linux e2fsprogs e2fsprogs-extra dosfstools exfatprogs parted sfdisk lsblk gptfdisk \
    usbutils usb-modeswitch i2c-tools pciutils \
    htop iftop iotop iptraf-ng tcpdump mtr iperf3 nmap fping arping whois bind-tools \
    curl wget jq socat tmux mc vim nano rsync vnstat avahi lldpd inadyn \
    linux-firmware-rtl_nic linux-firmware-rtw88 linux-firmware-mediatek

# Copy kernel, DTBs, modules, optional firmware & OOT binaries
log "Installing kernel ${ACTUAL_KREL}, DTBs, modules, and r28s-webui ..."
cp -f "${K_ART}/boot/Image" "${MNT}/boot/Image"
mkdir -p "${MNT}/boot/dtbs/rockchip" "${MNT}/boot/extlinux"
cp -f "${K_ART}/boot/dtbs/rockchip/"*.dtb "${MNT}/boot/dtbs/rockchip/"
mkdir -p "${MNT}/lib/modules"
cp -a "${K_ART}/modules/lib/modules/${ACTUAL_KREL}" "${MNT}/lib/modules/"

if [ -d "${K_ART}/firmware" ] && [ -n "$(ls -A "${K_ART}/firmware" 2>/dev/null || true)" ]; then
    mkdir -p "${MNT}/lib/firmware"
    cp -rf "${K_ART}/firmware/." "${MNT}/lib/firmware/"
fi

if [ -d "${K_ART}/oot-bin" ] && [ -n "$(ls -A "${K_ART}/oot-bin" 2>/dev/null || true)" ]; then
    mkdir -p "${MNT}/usr/local/bin"
    cp -f "${K_ART}/oot-bin/"* "${MNT}/usr/local/bin/"
    chmod 0755 "${MNT}/usr/local/bin/"*
fi

mkdir -p "${MNT}/usr/local/bin"
cp -f "${W_ART}/r28s-webui" "${MNT}/usr/local/bin/r28s-webui"
chmod 0755 "${MNT}/usr/local/bin/r28s-webui"

# Copy system overlay (pure LF, executable bits enforced)
cp -af "${COS_DIR}/overlay/." "${MNT}/"
chmod 0755 "${MNT}/etc/init.d/"r28s-* "${MNT}/usr/local/sbin/"r28s-*
cp -f "${K_ART}/oot-modules.txt" "${MNT}/etc/r28s/oot-modules.txt"

# Boot files: uEnv.txt, boot.scr, extlinux/extlinux.conf
cat > "${MNT}/boot/uEnv.txt" <<EOF
root_partuuid=${ACTUAL_PARTUUID}
console=ttyS0,1500000n8
fdtfile=rockchip/rk3528-nanopi-r28s.dtb
EOF

"${MKIMAGE}" -C none -A arm -T script -d "${COS_DIR}/config/boot/boot.cmd" "${MNT}/boot/boot.scr" >/dev/null

cat > "${MNT}/boot/extlinux/extlinux.conf" <<EOF
DEFAULT r28s-os
PROMPT 0
TIMEOUT 10

LABEL r28s-os
    MENU LABEL R28S-OS ${OS_VER} (Linux ${ACTUAL_KREL})
    LINUX /Image
    FDT /dtbs/rockchip/rk3528-nanopi-r28s.dtb
    APPEND console=ttyS0,1500000n8 root=PARTUUID=${ACTUAL_PARTUUID} rootfstype=ext4 rootwait rw cgroup_enable=memory swapaccount=1 psi=1
EOF

# Core system config files
cat > "${MNT}/etc/fstab" <<EOF
PARTUUID=${ACTUAL_PARTUUID}  /      ext4  defaults,noatime,errors=remount-ro  0  1
LABEL=R28SBOOT               /boot  vfat  defaults,utf8                       0  2
tmpfs                        /tmp   tmpfs defaults,nosuid,nodev,size=192m     0  0
EOF

printf '%s\n' "r28s-router" > "${MNT}/etc/hostname"
printf 'R28S-OS %s (Alpine %s / Linux %s) — NanoPi R28S\n' "${OS_VER}" "${ALPINE_BRANCH}" "${ACTUAL_KREL}" > "${MNT}/etc/os-release-r28s"

# Serial console @ 1500000 baud for RK3528A UART0
if grep -q 'ttyS0' "${MNT}/etc/inittab"; then
    sed -i 's|^.*ttyS0.*$|ttyS0::respawn:/sbin/getty -L 1500000 ttyS0 vt100|' "${MNT}/etc/inittab"
else
    printf 'ttyS0::respawn:/sbin/getty -L 1500000 ttyS0 vt100\n' >> "${MNT}/etc/inittab"
fi

# Allow root SSH login for initial setup (change default password after first boot)
if [ -f "${MNT}/etc/ssh/sshd_config" ]; then
    sed -i 's/^#*PermitRootLogin.*/PermitRootLogin yes/' "${MNT}/etc/ssh/sshd_config"
    sed -i 's/^#*PasswordAuthentication.*/PasswordAuthentication yes/' "${MNT}/etc/ssh/sshd_config"
fi

# Set default root password (documented; user should change immediately)
chroot "${MNT}" /bin/sh -c "printf 'root:r28s-admin\n' | chpasswd"

# Run depmod inside target rootfs
chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin depmod -a "${ACTUAL_KREL}"

# Configure OpenRC runlevels (docker intentionally starts on-demand to preserve 1 GB RAM)
for svc in devfs dmesg udev udev-trigger udev-settle; do
    chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" sysinit >/dev/null 2>&1 || true
done
for svc in hwclock modules sysctl hostname bootmisc r28s-zram r28s-firstboot r28s-network r28s-firewall; do
    chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" boot >/dev/null 2>&1 || true
done
for svc in sshd chronyd dnsmasq r28s-webui r28s-vpn-watch; do
    chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" default >/dev/null 2>&1 || true
done

# Replace temporary build DNS with clean local resolver symlink/file
cat > "${MNT}/etc/resolv.conf" <<EOF
nameserver 127.0.0.1
nameserver 1.1.1.1
EOF

# Unmount chroot & filesystems cleanly before writing bootloader
if [ "${HOST_ARCH}" != "aarch64" ]; then
    unmount_safe "${MNT}/usr/bin/qemu-aarch64-static"
fi
unmount_safe "${MNT}/dev/pts"
unmount_safe "${MNT}/dev"
unmount_safe "${MNT}/proc"
unmount_safe "${MNT}/sys"
unmount_safe "${MNT}/tmp"
sync
unmount_safe "${MNT}/boot"
unmount_safe "${MNT}"
rmdir "${MNT}"
MNT=""
losetup -d "${LOOP_DEV}"
LOOP_DEV=""

# Write U-Boot 2026.10 at offset 32 KiB
log "Writing u-boot-rockchip.bin at offset ${UBOOT_OFFSET_KB} KiB ..."
dd if="${UB_ART}/u-boot-rockchip.bin" of="${TMP_IMG}" bs=1024 seek="${UBOOT_OFFSET_KB}" conv=notrunc status=none
sync

mv -f "${TMP_IMG}" "${OUT_IMG}"
log "Image built: ${OUT_IMG} ($(du -h "${OUT_IMG}" | awk '{print $1}'))"

if [ "${COMPRESS}" -eq 1 ]; then
    log "Compressing with xz -T0 -${XZ_LEVEL} ..."
    rm -f "${OUT_IMG}.xz" "${OUT_IMG}.xz.sha256"
    xz -T0 -"${XZ_LEVEL}" -k -f "${OUT_IMG}"
    (cd "$(dirname "${OUT_IMG}")" && sha256sum "$(basename "${OUT_IMG}").xz" > "$(basename "${OUT_IMG}").xz.sha256")
    log "Compressed: ${OUT_IMG}.xz ($(du -h "${OUT_IMG}.xz" | awk '{print $1}'))"
fi

log "Rootfs image build COMPLETE in $(( $(date +%s) - START_TS ))s"
