#!/usr/bin/env bash
# Build bootable Alpine Linux v3.23 (aarch64) NanoCore OS raw disk image for NanoPi R28S.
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
ANDROID_ART="${COS_ART_DIR}/android"
ANDROID_BUNDLE="${ANDROID_ART}/redroid-11.0.0.tar.zst"

[ -s "${UB_ART}/u-boot-rockchip.bin" ] || die "Missing ${UB_ART}/u-boot-rockchip.bin (run 01-build-uboot.sh)"
[ -s "${K_ART}/boot/Image" ] || die "Missing ${K_ART}/boot/Image (run 02-build-kernel.sh)"
[ -s "${K_ART}/boot/dtbs/rockchip/rk3528-nanopi-r28s.dtb" ] || die "Missing R28S DTB"
[ -s "${W_ART}/r28s-webui" ] || die "Missing ${W_ART}/r28s-webui (run 03-build-webui.sh)"

EFF_IMG_SIZE_MIB="${IMG_SIZE_MIB}"
if [ "${BUNDLE_ANDROID}" = "1" ]; then
    [ -s "${ANDROID_BUNDLE}" ] || die "Missing offline Android bundle ${ANDROID_BUNDLE} (run 02b-fetch-android-bundle.sh or set BUNDLE_ANDROID=0)"
    BUNDLE_MIB="$(( ( $(stat -c '%s' "${ANDROID_BUNDLE}") + 1048575 ) / 1048576 ))"
    MICROG_MIB=32
    if [ -d "${ANDROID_ART}/microg" ]; then
        MICROG_MIB="$(du -sm "${ANDROID_ART}/microg" | awk '{print $1}')"
        case "${MICROG_MIB}" in ''|*[!0-9]*) MICROG_MIB=32 ;; esac
    fi
    NEED_MIB="$(( 1600 + BUNDLE_MIB + MICROG_MIB + 256 ))"
    if [ "${EFF_IMG_SIZE_MIB}" -lt "${NEED_MIB}" ]; then
        EFF_IMG_SIZE_MIB="${NEED_MIB}"
    fi
    log "Offline Android bundle detected (${BUNDLE_MIB} MiB + microG ${MICROG_MIB} MiB); raw image size: ${EFF_IMG_SIZE_MIB} MiB"
fi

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
truncate -s "${EFF_IMG_SIZE_MIB}M" "${TMP_IMG}"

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
INITRD_DIR=""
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
    if [ -n "${INITRD_DIR}" ] && [ -d "${INITRD_DIR}" ]; then
        rm -rf "${INITRD_DIR}"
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
    alpine-base openrc eudev eudev-openrc kmod busybox-static \
    ca-certificates tzdata bash shadow openssh chrony brotli-libs \
    iproute2 iproute2-tc nftables iptables iptables-legacy conntrack-tools \
    libnetfilter_queue libnfnetlink libmnl zlib openresolv \
    ethtool ppp ppp-pppoe iputils \
    dnsmasq hostapd iw wireless-regdb \
    wireguard-tools openvpn sing-box \
    docker docker-cli docker-openrc containerd containerd-openrc runc android-tools zstd \
    util-linux e2fsprogs e2fsprogs-extra findmnt partx dosfstools exfatprogs parted sfdisk lsblk \
    usbutils usb-modeswitch \
    htop tcpdump mtr iperf3 bind-tools \
    curl wget jq tmux nano \
    linux-firmware-rtl_nic linux-firmware-rtw88 linux-firmware-mediatek

# Copy kernel, DTBs, modules, optional firmware & OOT binaries
log "Installing kernel ${ACTUAL_KREL}, DTBs, modules, and r28s-webui ..."
cp -f "${K_ART}/boot/Image" "${MNT}/boot/Image"
mkdir -p "${MNT}/boot/dtbs/rockchip" "${MNT}/boot/extlinux"
cp -f "${K_ART}/boot/dtbs/rockchip/"*.dtb "${MNT}/boot/dtbs/rockchip/"
mkdir -p "${MNT}/lib/modules"
cp -a "${K_ART}/modules/lib/modules/${ACTUAL_KREL}" "${MNT}/lib/modules/"
rm -f "${MNT}/lib/modules/${ACTUAL_KREL}/build" "${MNT}/lib/modules/${ACTUAL_KREL}/source"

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
if [ -s "${W_ART}/amneziawg-go" ]; then
    cp -f "${W_ART}/amneziawg-go" "${MNT}/usr/local/bin/amneziawg-go"
    chmod 0755 "${MNT}/usr/local/bin/amneziawg-go"
fi

# Compile & install real Zapret nfqws (v72.13) AND native musl amneziawg-tools (awg + awg-quick) inside Alpine chroot
ZAPRET_TAG="v72.13"
ZAPRET_SRC="${COS_SRC_DIR}/zapret"
AWG_TOOLS_SRC="${COS_SRC_DIR}/amneziawg-tools"
log "Building Zapret nfqws (${ZAPRET_TAG}) & musl amneziawg-tools inside Alpine chroot ..."
rm -rf "${ZAPRET_SRC}" "${AWG_TOOLS_SRC}" "${MNT}/tmp/zapret-build" "${MNT}/tmp/awg-tools-build"
git clone --depth 1 --branch "${ZAPRET_TAG}" https://github.com/bol-van/zapret.git "${ZAPRET_SRC}" 2>&1 \
    || die "Failed to clone bol-van/zapret (${ZAPRET_TAG})"
git clone --depth 1 https://github.com/amnezia-vpn/amneziawg-tools.git "${AWG_TOOLS_SRC}" 2>&1 \
    || die "Failed to clone amnezia-vpn/amneziawg-tools"
mkdir -p "${MNT}/tmp/zapret-build" "${MNT}/tmp/awg-tools-build"
cp -a "${ZAPRET_SRC}/nfq" "${MNT}/tmp/zapret-build/"
cp -a "${ZAPRET_SRC}/files/fake" "${MNT}/tmp/zapret-build/"
cp -a "${AWG_TOOLS_SRC}/src/." "${MNT}/tmp/awg-tools-build/"
chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin sh -eu -c '
    apk add --no-cache --virtual .native-build build-base linux-headers bsd-compat-headers libcap-dev libnetfilter_queue-dev libnfnetlink-dev libmnl-dev zlib-dev
    make -C /tmp/zapret-build/nfq OPTIMIZE=-O2
    install -D -m 0755 /tmp/zapret-build/nfq/nfqws /usr/local/bin/nfqws
    mkdir -p /usr/local/share/zapret/fake
    cp -a /tmp/zapret-build/fake/. /usr/local/share/zapret/fake/
    make -C /tmp/awg-tools-build wg
    install -D -m 0755 /tmp/awg-tools-build/wg /usr/bin/awg
    install -D -m 0755 /tmp/awg-tools-build/wg-quick/linux.bash /usr/bin/awg-quick
    install -d -m 0700 /etc/amnezia/amneziawg
    ln -sf /usr/bin/awg /usr/local/bin/awg
    ln -sf /usr/bin/awg-quick /usr/local/bin/awg-quick
    apk del .native-build
    rm -rf /tmp/zapret-build /tmp/awg-tools-build
    test -x /usr/local/bin/nfqws
    if ldd /usr/local/bin/nfqws 2>&1 | grep -q "not found"; then
        ldd /usr/local/bin/nfqws
        exit 1
    fi
    /usr/bin/awg --version
    if ldd /usr/bin/awg 2>&1 | grep -qE "not found|ld-linux"; then
        ldd /usr/bin/awg
        exit 1
    fi
'
if [ "${CLEAN_SRC}" -eq 1 ]; then
    rm -rf "${ZAPRET_SRC}" "${AWG_TOOLS_SRC}"
fi

# Copy system overlay (pure LF, executable bits enforced)
cp -af "${COS_DIR}/overlay/." "${MNT}/"
chmod 0755 "${MNT}/etc/init.d/"r28s-* "${MNT}/usr/local/sbin/"r28s-* "${MNT}/usr/local/sbin/"nanocore-* 2>/dev/null || true
chmod 0755 "${MNT}/etc/periodic/hourly/"r28s-* "${MNT}/etc/periodic/daily/"r28s-* 2>/dev/null || true
cp -f "${K_ART}/oot-modules.txt" "${MNT}/etc/r28s/oot-modules.txt"

# Keep openresolv from overwriting /etc/resolv.conf (dnsmasq manages local DNS)
cat > "${MNT}/etc/resolvconf.conf" <<'RCEOF'
# Keep /etc/resolv.conf pointing to local dnsmasq (127.0.0.1)
resolv_conf=/run/resolvconf-vpn.conf
RCEOF

# Ensure root crontab runs Alpine periodic hourly/daily jobs
mkdir -p "${MNT}/etc/crontabs"
if [ ! -s "${MNT}/etc/crontabs/root" ]; then
    cat > "${MNT}/etc/crontabs/root" <<'CRONEOF'
0 * * * * run-parts /etc/periodic/hourly
0 4 * * * run-parts /etc/periodic/daily
CRONEOF
    chmod 0600 "${MNT}/etc/crontabs/root"
fi

# Embed offline Android (Redroid 11) bundle & microG APKs directly inside image
if [ "${BUNDLE_ANDROID}" = "1" ]; then
    log "Embedding offline Android image & microG APKs into rootfs ..."
    mkdir -p "${MNT}/var/lib/r28s/images" "${MNT}/var/lib/r28s/microg"
    cp -f "${ANDROID_BUNDLE}" "${MNT}/var/lib/r28s/images/redroid-11.0.0.tar.zst"
    if [ -s "${ANDROID_BUNDLE}.sha256" ]; then
        cp -f "${ANDROID_BUNDLE}.sha256" "${MNT}/var/lib/r28s/images/redroid-11.0.0.tar.zst.sha256"
    fi
    if [ -s "${ANDROID_ART}/image-ref.txt" ]; then
        cp -f "${ANDROID_ART}/image-ref.txt" "${MNT}/var/lib/r28s/images/image-ref.txt"
    else
        printf '%s\n' "${ANDROID_DEFAULT_IMAGE}" > "${MNT}/var/lib/r28s/images/image-ref.txt"
    fi
    if [ -s "${ANDROID_ART}/microg/com.google.android.gms.apk" ]; then
        cp -f "${ANDROID_ART}/microg/com.google.android.gms.apk" "${MNT}/var/lib/r28s/microg/"
    fi
    if [ -s "${ANDROID_ART}/microg/com.android.vending.apk" ]; then
        cp -f "${ANDROID_ART}/microg/com.android.vending.apk" "${MNT}/var/lib/r28s/microg/"
    fi
    chmod 0644 "${MNT}/var/lib/r28s/images/"* "${MNT}/var/lib/r28s/microg/"* 2>/dev/null || true
fi

# Create Desktop OS folders & welcome note
mkdir -p "${MNT}/root/Desktop" "${MNT}/mnt/usb"
cat > "${MNT}/root/Desktop/Добро_пожаловать.txt" <<WELCOMEEOF
Добро пожаловать в NanoCore OS v${OS_VER} (NanoPi R28S)!

Это папка вашего рабочего стола: /root/Desktop
Сюда можно сохранять файлы, папки и ярлыки (.r28s.json).

Подключённые USB-накопители можно монтировать из «Проводника»
в каталог /mnt/usb/<раздел>.

Переключение между «Рабочим столом» и «Классической панелью»
доступно в меню «Пуск», в трее и на странице «Система».
WELCOMEEOF

# Enforce root:root ownership on files copied from CI runner workspace
for own_path in \
    "${MNT}/lib/modules/${ACTUAL_KREL}" \
    "${MNT}/lib/firmware" \
    "${MNT}/usr/local" \
    "${MNT}/etc/r28s" \
    "${MNT}/etc/docker" \
    "${MNT}/etc/conf.d" \
    "${MNT}/etc/sysctl.d" \
    "${MNT}/etc/network" \
    "${MNT}/etc/periodic" \
    "${MNT}/etc/crontabs" \
    "${MNT}/var/lib/r28s" \
    "${MNT}/root"; do
    [ -e "${own_path}" ] && chown -R 0:0 "${own_path}"
done
chown 0:0 "${MNT}/etc/init.d/"r28s-* "${MNT}/etc/resolvconf.conf" 2>/dev/null || true

# Build tiny self-contained BusyBox initramfs (boots by LABEL, then PARTUUID, then mmcblk fallback)
log "Building self-contained BusyBox initramfs (/boot/initrd.img + /boot/uInit) ..."
[ -x "${MNT}/bin/busybox.static" ] || die "Missing ${MNT}/bin/busybox.static from busybox-static package"
INITRD_DIR="$(mktemp -d "${COS_WORK_DIR}/initrd.XXXXXX")"
mkdir -p "${INITRD_DIR}/bin" "${INITRD_DIR}/sbin" "${INITRD_DIR}/dev" "${INITRD_DIR}/proc" "${INITRD_DIR}/sys" "${INITRD_DIR}/newroot"
cp -f "${MNT}/bin/busybox.static" "${INITRD_DIR}/bin/busybox"
chmod 0755 "${INITRD_DIR}/bin/busybox"
ln -sf busybox "${INITRD_DIR}/bin/sh"
mknod -m 600 "${INITRD_DIR}/dev/console" c 5 1
mknod -m 666 "${INITRD_DIR}/dev/null" c 1 3

cat > "${INITRD_DIR}/init" <<'INITEOF'
#!/bin/sh
PATH=/bin:/sbin
export PATH

/bin/busybox mount -t devtmpfs devtmpfs /dev
/bin/busybox mount -t proc proc /proc
/bin/busybox mount -t sysfs sysfs /sys

log() {
    echo "[NANOCORE-INITRD] $*" > /dev/console 2>/dev/null || echo "[NANOCORE-INITRD] $*"
}

HINT_DEV=""
for tok in $(/bin/busybox cat /proc/cmdline 2>/dev/null || true); do
    case "$tok" in
        nanocore_mmc=[0-9]*)
            HINT_NUM="${tok#nanocore_mmc=}"
            case "$HINT_NUM" in
                *[!0-9]*|'') ;;
                *) HINT_DEV="/dev/mmcblk${HINT_NUM}p2" ;;
            esac
            ;;
    esac
done

log "Starting rootfs lookup (hint=${HINT_DEV:-none} -> LABEL=R28SROOT -> PARTUUID=28520000-02 -> mmcblk1p2/mmcblk0p2)..."

ROOT_DEV=""
i=0
while [ "$i" -lt 30 ]; do
    for cand in \
        "${HINT_DEV}" \
        "$(/bin/busybox findfs LABEL=R28SROOT 2>/dev/null || true)" \
        "$(/bin/busybox findfs PARTUUID=28520000-02 2>/dev/null || true)" \
        "/dev/mmcblk1p2" \
        "/dev/mmcblk0p2"; do
        [ -n "$cand" ] && [ -b "$cand" ] || continue
        if /bin/busybox mount -t ext4 -o ro "$cand" /newroot 2>/dev/null; then
            if [ -x /newroot/sbin/init ] && [ -f /newroot/etc/os-release-r28s ]; then
                ROOT_DEV="$cand"
                break 2
            fi
            /bin/busybox umount /newroot 2>/dev/null || true
        fi
    done
    /bin/busybox sleep 0.5
    i=$((i + 1))
done

if [ -z "$ROOT_DEV" ]; then
    log "ERROR: Failed to locate/mount NanoCore OS rootfs!"
    log "Available block devices:"
    /bin/busybox ls -la /dev/mmcblk* > /dev/console 2>&1 || true
    /bin/busybox cat /proc/partitions > /dev/console 2>&1 || true
    exec /bin/sh </dev/console >/dev/console 2>&1
fi

if [ ! -e /newroot/etc/runlevels/boot/root ]; then
    /bin/busybox mount -o remount,rw /newroot 2>/dev/null || true
fi

log "Mounted $ROOT_DEV -> /newroot, switching root..."
/bin/busybox mount --move /dev /newroot/dev 2>/dev/null || /bin/busybox umount /dev 2>/dev/null || true
/bin/busybox umount /proc /sys 2>/dev/null || true
exec /bin/busybox switch_root /newroot /sbin/init
INITEOF
chmod 0755 "${INITRD_DIR}/init"

(cd "${INITRD_DIR}" && find . -print0 | cpio --null -H newc -o --quiet | gzip -9 > "${MNT}/boot/initrd.img")
rm -rf "${INITRD_DIR}"
INITRD_DIR=""
"${MKIMAGE}" -A arm64 -O linux -T ramdisk -C gzip -n "NanoCore OS initrd" -d "${MNT}/boot/initrd.img" "${MNT}/boot/uInit" >/dev/null

# Boot files: uEnv.txt, boot.scr, extlinux/extlinux.conf
cat > "${MNT}/boot/uEnv.txt" <<EOF
root_label=R28SROOT
root_partuuid=${ACTUAL_PARTUUID}
console=ttyS0,1500000n8
fdtfile=rockchip/rk3528-nanopi-r28s.dtb
EOF

"${MKIMAGE}" -C none -A arm -T script -d "${COS_DIR}/config/boot/boot.cmd" "${MNT}/boot/boot.scr" >/dev/null

cat > "${MNT}/boot/extlinux/extlinux.conf" <<EOF
DEFAULT nanocore-os
PROMPT 0
TIMEOUT 10

LABEL nanocore-os
    MENU LABEL NanoCore OS ${OS_VER} (Linux ${ACTUAL_KREL})
    LINUX /Image
    INITRD /initrd.img
    FDT /dtbs/rockchip/rk3528-nanopi-r28s.dtb
    APPEND console=ttyS0,1500000n8 root=LABEL=R28SROOT rootfstype=ext4 rootwait rw cgroup_no_v1=all cgroup_enable=memory swapaccount=1 psi=1 usbcore.autosuspend=-1
EOF

# Core system config files
cat > "${MNT}/etc/fstab" <<EOF
LABEL=R28SROOT  /      ext4  defaults,noatime,commit=15,errors=remount-ro  0  1
LABEL=R28SBOOT  /boot  vfat  defaults,utf8                       0  2
tmpfs           /tmp   tmpfs defaults,nosuid,nodev,size=192m     0  0
EOF

printf '%s\n' "nanocore-router" > "${MNT}/etc/hostname"
cat > "${MNT}/etc/os-release" <<EOF
NAME="NanoCore OS"
ID=nanocore
ID_LIKE=alpine
VERSION_ID="${OS_VER}"
PRETTY_NAME="NanoCore OS ${OS_VER} (Alpine ${ALPINE_BRANCH} / Linux ${ACTUAL_KREL})"
HOME_URL="https://github.com/galolonca/NinoPi"
EOF
printf 'NanoCore OS %s (Alpine %s / Linux %s) — NanoPi R28S\n' "${OS_VER}" "${ALPINE_BRANCH}" "${ACTUAL_KREL}" > "${MNT}/etc/os-release-r28s"
cat > "${MNT}/etc/motd" <<EOF
Welcome to NanoCore OS v${OS_VER} (FriendlyElec NanoPi R28S / RK3528A)
WebUI: http://192.168.10.1   |   Factory reset: nanocore-factory-reset
EOF

# Serial console @ 1500000 baud with passwordless root auto-login for RK3528A UART0
if grep -q 'ttyS0' "${MNT}/etc/inittab"; then
    sed -i 's|^.*ttyS0.*$|ttyS0::respawn:/sbin/getty -L -n -l /usr/local/sbin/r28s-autologin 1500000 ttyS0 vt100|' "${MNT}/etc/inittab"
else
    printf 'ttyS0::respawn:/sbin/getty -L -n -l /usr/local/sbin/r28s-autologin 1500000 ttyS0 vt100\n' >> "${MNT}/etc/inittab"
fi

# Allow passwordless root SSH login (user can set a password later with passwd)
if [ -f "${MNT}/etc/ssh/sshd_config" ]; then
    sed -i 's/^#*PermitRootLogin.*/PermitRootLogin yes/' "${MNT}/etc/ssh/sshd_config"
    sed -i 's/^#*PasswordAuthentication.*/PasswordAuthentication yes/' "${MNT}/etc/ssh/sshd_config"
    if grep -q '^#*PermitEmptyPasswords' "${MNT}/etc/ssh/sshd_config"; then
        sed -i 's/^#*PermitEmptyPasswords.*/PermitEmptyPasswords yes/' "${MNT}/etc/ssh/sshd_config"
    else
        printf 'PermitEmptyPasswords yes\n' >> "${MNT}/etc/ssh/sshd_config"
    fi
fi

# Remove root password so UART console and SSH require no password
chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin passwd -d root

# Verify chronyd links cleanly against libgnutls/libbrotlienc inside target rootfs
chroot "${MNT}" /usr/sbin/chronyd -v || chroot "${MNT}" /usr/sbin/chronyd --version

# Run depmod inside target rootfs
chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin depmod -a "${ACTUAL_KREL}"

# Configure OpenRC unified cgroups v2 mode for Docker & Redroid
if [ -f "${MNT}/etc/rc.conf" ]; then
    if grep -qE '^#?rc_cgroup_mode=' "${MNT}/etc/rc.conf"; then
        sed -i 's|^#*rc_cgroup_mode=.*|rc_cgroup_mode="unified"|' "${MNT}/etc/rc.conf"
    else
        printf 'rc_cgroup_mode="unified"\n' >> "${MNT}/etc/rc.conf"
    fi
fi

# Configure OpenRC runlevels (fail loudly if any required service is missing)
for svc in sysfs procfs devfs dmesg cgroups udev udev-trigger udev-settle; do
    chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" sysinit
done
for svc in fsck root seedrng; do
    if [ -x "${MNT}/etc/init.d/${svc}" ]; then
        chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" boot
    fi
done
for svc in localmount hwclock modules sysctl hostname bootmisc networking r28s-zram r28s-firstboot r28s-network r28s-firewall; do
    chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" boot
done
for svc in syslog crond; do
    if [ -x "${MNT}/etc/init.d/${svc}" ]; then
        chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" default
    fi
done
for svc in sshd chronyd dnsmasq containerd docker r28s-webui r28s-docker-auto r28s-vpn r28s-zapret r28s-vpn-watch; do
    chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" default
done
for svc in killprocs mount-ro savecache; do
    if [ -x "${MNT}/etc/init.d/${svc}" ]; then
        chroot "${MNT}" /usr/bin/env PATH=/usr/sbin:/usr/bin:/sbin:/bin rc-update add "${svc}" shutdown
    fi
done

# Replace temporary build DNS with clean local resolver file
cat > "${MNT}/etc/resolv.conf" <<EOF
nameserver 127.0.0.1
nameserver 1.1.1.1
EOF

# Unmount chroot & filesystems cleanly before writing bootloader
if [ "${HOST_ARCH}" != "aarch64" ]; then
    unmount_safe "${MNT}/usr/bin/qemu-aarch64-static"
    rm -f "${MNT}/usr/bin/qemu-aarch64-static"
fi
unmount_safe "${MNT}/dev/pts"
unmount_safe "${MNT}/dev"
unmount_safe "${MNT}/proc"
unmount_safe "${MNT}/sys"
unmount_safe "${MNT}/tmp"

# Zero-fill free ext4 space for tighter xz compression
if [ "${COMPRESS}" -eq 1 ]; then
    log "Zero-filling free rootfs space for tighter xz compression ..."
    dd if=/dev/zero of="${MNT}/.nanocore-zero" bs=1M status=none 2>/dev/null || true
    rm -f "${MNT}/.nanocore-zero"
    sync
fi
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
