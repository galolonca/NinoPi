#!/usr/bin/env bash
# Read-only 13-point verification of the produced NanoCore OS disk image.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

IMG="${1:-${COS_OUT_DIR}/${DEFAULT_OS_IMG_NAME}}"
[ "$(id -u)" -eq 0 ] || die "Must run as root (use sudo)"
[ -s "${IMG}" ] || die "Image not found: ${IMG}"

UB_BIN="${COS_ART_DIR}/uboot/u-boot-rockchip.bin"
K_CFG="${COS_ART_DIR}/kernel/kernel.config"
PASS=0
FAIL=0

ok()   { printf '[PASS] %s\n' "$*"; PASS=$((PASS + 1)); }
bad()  { printf '[FAIL] %s\n' "$*"; FAIL=$((FAIL + 1)); }

MNT="$(mktemp -d "${COS_WORK_DIR}/mnt-verify.XXXXXX")"
cleanup() {
    set +e
    mountpoint -q "${MNT}/boot" 2>/dev/null && umount "${MNT}/boot"
    mountpoint -q "${MNT}" 2>/dev/null && umount "${MNT}"
    rmdir "${MNT}" 2>/dev/null || true
}
trap cleanup EXIT

echo "=== Verifying NanoCore OS image: ${IMG} ==="

# 1. Partition layout check (p1 start >= 32768)
PART_INFO="$(sfdisk -J "${IMG}" | python3 -c '
import json, sys
p = json.load(sys.stdin)["partitiontable"]["partitions"]
for i in range(2):
    print(p[i]["start"], p[i]["size"])
')"
read -r P1_START P1_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '1p')
read -r P2_START P2_SIZE < <(printf '%s\n' "${PART_INFO}" | sed -n '2p')
if [ "${P1_START}" -ge 32768 ]; then
    ok "1/13 Partition layout valid (p1 start=${P1_START} >= 32768, p2 start=${P2_START})"
else
    bad "1/13 Partition p1 overlaps U-Boot area (start=${P1_START})"
fi

# 2. U-Boot @ 32 KiB magic, no overlap with p1, & byte-exact match
MAGIC="$(dd if="${IMG}" bs=1 skip=32768 count=4 status=none | tr -cd 'A-Z')"
if [ -s "${UB_BIN}" ]; then
    USIZE="$(stat -c '%s' "${UB_BIN}")"
    if [ $(( 32768 + USIZE )) -gt $(( P1_START * 512 )) ]; then
        bad "2/13 U-Boot @32 KiB overlaps p1 (end=$(( 32768 + USIZE )) > $(( P1_START * 512 )))"
    elif [ "${MAGIC}" = "RKNS" ] && dd if="${IMG}" bs=1 skip=32768 count="${USIZE}" status=none | cmp -s - "${UB_BIN}"; then
        ok "2/13 U-Boot @32 KiB matches artifact (${USIZE} B, magic=${MAGIC}, no p1 overlap)"
    else
        bad "2/13 U-Boot @32 KiB mismatch (magic=${MAGIC})"
    fi
else
    bad "2/13 U-Boot artifact missing for comparison"
fi

mount -o "ro,loop,offset=$(( P2_START * 512 )),sizelimit=$(( P2_SIZE * 512 ))" "${IMG}" "${MNT}"
mount -o "ro,loop,offset=$(( P1_START * 512 )),sizelimit=$(( P1_SIZE * 512 ))" "${IMG}" "${MNT}/boot"

# 3. Kernel Image ARM64 magic ("ARMd" at offset 56)
KM="$(dd if="${MNT}/boot/Image" bs=1 skip=56 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
[ "${KM}" = "41524d64" ] && ok "3/13 Kernel Image ARMd magic OK" || bad "3/13 Kernel Image magic=${KM}"

# 4. R28S DTB FDT magic (d00dfeed)
DM="$(dd if="${MNT}/boot/dtbs/rockchip/rk3528-nanopi-r28s.dtb" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
[ "${DM}" = "d00dfeed" ] && ok "4/13 DTB rk3528-nanopi-r28s.dtb FDT magic OK" || bad "4/13 DTB magic=${DM}"

# 5. boot.scr/uInit/initrd.img magic + extlinux.conf LABEL=R28SROOT + FS labels check
SM="$(dd if="${MNT}/boot/boot.scr" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
UM="$(dd if="${MNT}/boot/uInit" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
IM="$(dd if="${MNT}/boot/initrd.img" bs=1 count=2 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
BOOT_LBL="$(blkid -s LABEL -o value "$(findmnt -n -o SOURCE "${MNT}/boot" 2>/dev/null || true)" 2>/dev/null || true)"
ROOT_LBL="$(blkid -s LABEL -o value "$(findmnt -n -o SOURCE "${MNT}" 2>/dev/null || true)" 2>/dev/null || true)"
if [ "${SM}" = "27051956" ] && [ "${UM}" = "27051956" ] && [ "${IM}" = "1f8b" ] \
    && [ "${BOOT_LBL}" = "R28SBOOT" ] && [ "${ROOT_LBL}" = "R28SROOT" ] \
    && grep -q 'INITRD /initrd.img' "${MNT}/boot/extlinux/extlinux.conf" 2>/dev/null \
    && grep -q 'root=LABEL=R28SROOT' "${MNT}/boot/extlinux/extlinux.conf" 2>/dev/null; then
    ok "5/13 boot.scr/uInit/initrd.img/extlinux.conf & FS labels valid (R28SBOOT/R28SROOT)"
else
    bad "5/13 Boot metadata/label mismatch (boot.scr=${SM}, uInit=${UM}, initrd=${IM}, boot_lbl=${BOOT_LBL}, root_lbl=${ROOT_LBL})"
fi

# 6. Lean kernel config assertions (initrd/reset-gpio/binder/zram/nftables ON; DRM/SOUND/MEDIA OFF)
if [ -s "${K_CFG}" ] \
    && grep -q '^CONFIG_BLK_DEV_INITRD=y$' "${K_CFG}" \
    && grep -q '^CONFIG_RESET_GPIO=y$' "${K_CFG}" \
    && grep -q '^CONFIG_ANDROID_BINDER_IPC=y$' "${K_CFG}" \
    && grep -q '^CONFIG_ANDROID_BINDERFS=y$' "${K_CFG}" \
    && grep -q '^CONFIG_ZRAM=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NF_TABLES=y$' "${K_CFG}" \
    && grep -q '^CONFIG_SYN_COOKIES=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NF_LOG_SYSLOG=y$' "${K_CFG}" \
    && grep -q '^CONFIG_USB_DWC3_HOST=y$' "${K_CFG}" \
    && grep -q '^CONFIG_CGROUP_BPF=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NETFILTER_XTABLES_LEGACY=y$' "${K_CFG}" \
    && grep -q '^CONFIG_IP_NF_RAW=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NETFILTER_NETLINK_QUEUE=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NFT_QUEUE=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NETFILTER_XT_MATCH_IPVS=y$' "${K_CFG}" \
    && grep -q '^CONFIG_FW_LOADER_COMPRESS=y$' "${K_CFG}" \
    && grep -q '^CONFIG_FW_LOADER_COMPRESS_ZSTD=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NETFILTER_XT_MATCH_PHYSDEV=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NETFILTER_XT_TARGET_REDIRECT=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NETFILTER_XT_TARGET_TCPMSS=y$' "${K_CFG}" \
    && grep -q '^CONFIG_NF_TABLES_BRIDGE=y$' "${K_CFG}" \
    && ! grep -qE '^CONFIG_(DRM|SOUND|MEDIA_SUPPORT)=[ym]$' "${K_CFG}"; then
    ok "6/13 Kernel config verified (initrd/fw-zstd/binderfs/zram/nftables/nfqueue/ipvs/physdev ON; DRM/SOUND/MEDIA OFF)"
else
    bad "6/13 Kernel config check failed"
fi

# 7. r28s-webui binary present & AArch64 ELF
if [ -x "${MNT}/usr/local/bin/r28s-webui" ] && file "${MNT}/usr/local/bin/r28s-webui" | grep -q 'ARM aarch64'; then
    ok "7/13 r28s-webui ARM64 binary present and executable"
else
    bad "7/13 r28s-webui missing or wrong arch"
fi

# 8. Key Alpine router/container binaries present
MISSING_BINS=""
for b in nft dnsmasq docker dockerd containerd runc nfqws awg awg-quick adb sing-box wg jq hostapd iw lsusb zstd resize2fs sfdisk findmnt partx lsblk; do
    found=0
    for d in bin sbin usr/bin usr/sbin usr/local/bin usr/local/sbin; do
        if [ -x "${MNT}/${d}/${b}" ] || [ -L "${MNT}/${d}/${b}" ]; then
            found=1
            break
        fi
    done
    [ "${found}" -eq 1 ] || MISSING_BINS="${MISSING_BINS} ${b}"
done
[ -z "${MISSING_BINS}" ] && ok "8/13 Key router/VPN/Android binaries present" || bad "8/13 Missing binaries:${MISSING_BINS}"

# 9. OpenRC runlevel links (resolved inside ${MNT}, never against host!), /etc/network/interfaces, autologin & libbrotlienc
mnt_exists() {
    local rel="$1"
    local p="${MNT}/${rel}"
    if [ -L "${p}" ]; then
        local tgt
        tgt="$(readlink "${p}")"
        if [[ "${tgt}" = /* ]]; then
            [ -e "${MNT}${tgt}" ]
        else
            [ -e "$(dirname "${p}")/${tgt}" ]
        fi
    else
        [ -e "${p}" ]
    fi
}
MISSING_RC=""
for l in etc/os-release etc/resolvconf.conf etc/periodic/hourly/r28s-logrotate etc/periodic/daily/r28s-maintenance usr/local/sbin/nanocore-factory-reset etc/network/interfaces etc/docker/daemon.json etc/conf.d/docker etc/amnezia/amneziawg etc/init.d/r28s-docker-auto usr/local/sbin/r28s-docker-auto-loop usr/local/sbin/r28s-autologin usr/local/sbin/r28s-dockerctl usr/local/sbin/r28s-zapretctl usr/local/sbin/r28s-ifmap usr/local/sbin/r28s-udhcpc-script usr/lib/libbrotlienc.so.1 etc/runlevels/sysinit/sysfs etc/runlevels/sysinit/cgroups etc/runlevels/boot/fsck etc/runlevels/boot/root etc/runlevels/boot/localmount etc/runlevels/boot/networking etc/runlevels/boot/r28s-zram etc/runlevels/boot/r28s-firstboot etc/runlevels/boot/r28s-network etc/runlevels/boot/r28s-firewall etc/runlevels/default/crond etc/runlevels/default/containerd etc/runlevels/default/docker etc/runlevels/default/r28s-webui etc/runlevels/default/r28s-docker-auto etc/runlevels/default/r28s-vpn etc/runlevels/default/r28s-zapret etc/runlevels/default/r28s-vpn-watch etc/runlevels/default/dnsmasq etc/runlevels/default/sshd etc/runlevels/shutdown/killprocs etc/runlevels/shutdown/mount-ro; do
    mnt_exists "${l}" || MISSING_RC="${MISSING_RC} ${l}"
done
[ -x "${MNT}/usr/local/sbin/r28s-autologin" ] || MISSING_RC="${MISSING_RC} r28s-autologin-not-exec"
[ -z "${MISSING_RC}" ] && ok "9/13 OpenRC runlevels, autologin, and libbrotlienc OK" || bad "9/13 Missing runlevel links/files:${MISSING_RC}"

# 10. Overlay scripts are pure LF, executable, and free of known regressions
BAD_SCRIPTS=""
for f in "${MNT}/etc/init.d/"r28s-* "${MNT}/usr/local/sbin/"r28s-* "${MNT}/usr/local/sbin/"nanocore-* "${MNT}/etc/periodic/"*/*; do
    [ -f "${f}" ] || continue
    [ -x "${f}" ] || BAD_SCRIPTS="${BAD_SCRIPTS} not-exec:$(basename "${f}")"
    if python3 -c 'import sys; sys.exit(1 if b"\r" in open(sys.argv[1],"rb").read() else 0)' "${f}"; then
        :
    else
        BAD_SCRIPTS="${BAD_SCRIPTS} crlf:$(basename "${f}")"
    fi
    if grep -qE 'mktemp[^[:cntrl:]]*XXXXXX[^"'\''[:space:])]' "${f}" 2>/dev/null; then
        BAD_SCRIPTS="${BAD_SCRIPTS} busybox-mktemp-suffix:$(basename "${f}")"
    fi
done
if ! grep -q '"ip-forward-no-drop": true' "${MNT}/etc/docker/daemon.json" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} missing-ip-forward-no-drop"
fi
if grep -qE 'sort[^|]*\|[[:space:]]*head' "${MNT}/usr/local/sbin/r28s-adblock" "${MNT}/usr/local/sbin/r28s-secfeeds" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} pipefail-sort-head"
fi
if ! grep -q 'extra_started_commands="reload"' "${MNT}/etc/init.d/r28s-network" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} missing-reload-network"
fi
if ! grep -q 'extra_started_commands="reload"' "${MNT}/etc/init.d/r28s-firewall" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} missing-reload-firewall"
fi
if grep -q 'grep -qw docker' "${MNT}/usr/local/sbin/r28s-docker-auto-loop" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} grep-qw-docker-auto-loop"
fi
if grep -q 'wps_state=' "${MNT}/usr/local/sbin/r28s-netapply" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} wps_state-in-netapply"
fi
if grep -q -- '---pretend-input-tty' "${MNT}/etc/init.d/r28s-firstboot" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} pretend-input-tty-in-firstboot"
fi
if ! grep -q 'androidboot\.use_memfd=true' "${MNT}/usr/local/sbin/r28s-androidctl" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} missing-use-memfd-in-androidctl"
fi
if grep -q -- '-v /dev/binderfs:/dev/binderfs' "${MNT}/usr/local/sbin/r28s-androidctl" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} binderfs-mount-in-androidctl"
fi
if grep -q '\.active_id' "${MNT}/etc/init.d/r28s-vpn" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} stale-active_id-in-r28s-vpn"
fi
if grep -q 'docker system prune -af' "${MNT}/usr/local/sbin/r28s-androidctl" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} docker-prune-af-in-androidctl"
fi
if grep -q 'from 172\.16\.0\.0/12' "${MNT}/usr/local/sbin/r28s-androidctl" 2>/dev/null; then
    BAD_SCRIPTS="${BAD_SCRIPTS} bad-172-rule-in-androidctl"
fi
[ -z "${BAD_SCRIPTS}" ] && ok "10/13 Overlay scripts LF-only, executable, and regression-free" || bad "10/13 Script issues:${BAD_SCRIPTS}"

# 11. AIC8800D80 SDIO Wi-Fi 6 modules, modules.dep, firmware & /etc/modules autoload
if grep -q '^aic8800-sdio: SKIPPED' "${MNT}/etc/r28s/oot-modules.txt" 2>/dev/null; then
    ok "11/13 AIC8800 SDIO check skipped (aic8800-sdio: SKIPPED)"
else
    AIC_ERR=""
    grep -q '^aic8800-sdio: BUILT' "${MNT}/etc/r28s/oot-modules.txt" 2>/dev/null || AIC_ERR="${AIC_ERR} not-built"
    ls "${MNT}"/lib/modules/*/extra/aic8800/aic8800_bsp.ko >/dev/null 2>&1 || AIC_ERR="${AIC_ERR} missing-bsp-ko"
    ls "${MNT}"/lib/modules/*/extra/aic8800/aic8800_fdrv.ko >/dev/null 2>&1 || AIC_ERR="${AIC_ERR} missing-fdrv-ko"
    grep -q 'aic8800_fdrv\.ko' "${MNT}"/lib/modules/*/modules.dep 2>/dev/null || AIC_ERR="${AIC_ERR} missing-modules-dep"
    [ -s "${MNT}/lib/firmware/aic8800_fw/SDIO/aic8800D80/fmacfw_8800d80_u02.bin" ] || AIC_ERR="${AIC_ERR} missing-d80-fw"
    grep -qx 'aic8800_fdrv' "${MNT}/etc/modules" 2>/dev/null || AIC_ERR="${AIC_ERR} missing-etc-modules"
    [ -z "${AIC_ERR}" ] && ok "11/13 AIC8800D80 SDIO modules, modules.dep, firmware, and /etc/modules OK" || bad "11/13 AIC8800 SDIO issues:${AIC_ERR}"
fi

# 12. Zapret nfqws & native musl awg (ARM64 ELF) + fake payloads present
NATIVE_ERR=""
if [ -x "${MNT}/usr/local/bin/nfqws" ]; then
    NFQWS_FILE="$(file "${MNT}/usr/local/bin/nfqws")"
    [[ "${NFQWS_FILE}" == *"ARM aarch64"* ]] || NATIVE_ERR="${NATIVE_ERR} bad-nfqws"
else
    NATIVE_ERR="${NATIVE_ERR} bad-nfqws"
fi
for fk in tls_clienthello_www_google_com.bin tls_clienthello_vk_com.bin quic_initial_www_google_com.bin discord-ip-discovery-with-port.bin; do
    [ -s "${MNT}/usr/local/share/zapret/fake/${fk}" ] || NATIVE_ERR="${NATIVE_ERR} missing-fake:${fk}"
done
if [ -x "${MNT}/usr/bin/awg" ]; then
    AWG_FILE="$(file "${MNT}/usr/bin/awg")"
    if [[ "${AWG_FILE}" == *"ARM aarch64"* ]]; then
        if [[ "${AWG_FILE,,}" == *"ld-linux"* ]]; then
            NATIVE_ERR="${NATIVE_ERR} awg-is-glibc"
        fi
    else
        NATIVE_ERR="${NATIVE_ERR} bad-awg"
    fi
else
    NATIVE_ERR="${NATIVE_ERR} bad-awg"
fi
[ -z "${NATIVE_ERR}" ] && ok "12/13 Zapret nfqws + fake payloads & native musl awg verified" || bad "12/13 Native binary issues:${NATIVE_ERR}"

# 13. Offline Android (Redroid 11) bundle & microG APKs baked into image
if [ "${BUNDLE_ANDROID:-1}" = "0" ]; then
    ok "13/13 Offline Android bundle check skipped (BUNDLE_ANDROID=0)"
else
    AND_ERR=""
    BUNDLE_PATH="${MNT}/var/lib/r28s/images/redroid-11.0.0.tar.zst"
    if [ -s "${BUNDLE_PATH}" ]; then
        BSZ="$(stat -c '%s' "${BUNDLE_PATH}")"
        [ "${BSZ}" -ge 104857600 ] || AND_ERR="${AND_ERR} bundle-too-small:${BSZ}"
        if command -v zstd >/dev/null 2>&1; then
            zstd -t "${BUNDLE_PATH}" >/dev/null 2>&1 || AND_ERR="${AND_ERR} bad-zstd"
            MANIFEST="$(tar --zstd -xOf "${BUNDLE_PATH}" manifest.json 2>/dev/null || tar --zstd -xOf "${BUNDLE_PATH}" ./manifest.json 2>/dev/null || true)"
            [[ "${MANIFEST}" == *"redroid/redroid:11.0.0-latest"* ]] || AND_ERR="${AND_ERR} missing-redroid-manifest"
        fi
        if [ -s "${BUNDLE_PATH}.sha256" ]; then
            (cd "${MNT}/var/lib/r28s/images" && sha256sum -c redroid-11.0.0.tar.zst.sha256 >/dev/null 2>&1) || AND_ERR="${AND_ERR} bad-bundle-sha256"
        fi
    else
        AND_ERR="${AND_ERR} missing-redroid-bundle"
    fi
    for apk in com.google.android.gms.apk com.android.vending.apk; do
        ap="${MNT}/var/lib/r28s/microg/${apk}"
        if [ -s "${ap}" ]; then
            AM="$(dd if="${ap}" bs=1 count=4 status=none 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"
            [ "${AM}" = "504b0304" ] || AND_ERR="${AND_ERR} bad-zip:${apk}"
        else
            AND_ERR="${AND_ERR} missing:${apk}"
        fi
    done
    [ -z "${AND_ERR}" ] && ok "13/13 Offline Android (Redroid 11) bundle & microG APKs verified" || bad "13/13 Offline Android issues:${AND_ERR}"
fi

echo "=== Summary: ${PASS} PASS, ${FAIL} FAIL ==="
[ "${FAIL}" -eq 0 ]
