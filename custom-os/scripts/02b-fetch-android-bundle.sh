#!/usr/bin/env bash
# Fetch & verify offline Android (Redroid 11 arm64) Docker image + microG APKs
# for baking directly into the R28S-OS firmware image (zero WAN required on router).

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

cos_ensure_dirs

ANDROID_IMAGE="${ANDROID_IMAGE:-${ANDROID_DEFAULT_IMAGE:-redroid/redroid:11.0.0-latest}}"
OUT_DIR_AND="${COS_ART_DIR}/android"
BUNDLE_FILE="${OUT_DIR_AND}/redroid-11.0.0.tar.zst"
REF_FILE="${OUT_DIR_AND}/image-ref.txt"
MICROG_OUT="${OUT_DIR_AND}/microg"
TMP_TAR=""

cleanup() {
    set +e
    rm -f "${BUNDLE_FILE}.tmp" "${MICROG_OUT}/com.google.android.gms.apk.tmp" "${MICROG_OUT}/com.android.vending.apk.tmp"
    [ -n "${TMP_TAR}" ] && rm -f "${TMP_TAR}"
}
trap cleanup EXIT

mkdir -p "${OUT_DIR_AND}" "${MICROG_OUT}"

verify_bundle_tar_zst() {
    local path="$1" expected_ref="$2"
    [ -s "${path}" ] || return 1
    local sz
    sz="$(stat -c '%s' "${path}")"
    if [ "${sz}" -lt 104857600 ]; then
        log "[WARN] Bundle ${path} is too small (${sz} bytes)"
        return 1
    fi
    if ! zstd -t "${path}" >/dev/null 2>&1; then
        log "[WARN] zstd integrity check failed for ${path}"
        return 1
    fi
    local manifest cfg cfg_json
    manifest="$(tar --zstd -xOf "${path}" manifest.json 2>/dev/null || tar --zstd -xOf "${path}" ./manifest.json 2>/dev/null || true)"
    [ -n "${manifest}" ] || { log "[WARN] manifest.json missing inside ${path}"; return 1; }
    cfg="$(printf '%s' "${manifest}" | python3 -c '
import json, sys
expected = sys.argv[1]
alts = {expected, f"docker.io/{expected}", f"docker.io/library/{expected}"}
data = json.load(sys.stdin)
if not isinstance(data, list) or not data:
    raise SystemExit("manifest.json is empty or not a list")
tags = data[0].get("RepoTags") or []
if not any(t in alts for t in tags):
    raise SystemExit(f"expected tag {expected!r} not found in RepoTags={tags!r}")
cfg = data[0].get("Config") or ""
if not cfg:
    raise SystemExit("manifest.json missing Config path")
print(cfg)
' "${expected_ref}")" || return 1
    cfg_json="$(tar --zstd -xOf "${path}" "${cfg}" 2>/dev/null || tar --zstd -xOf "${path}" "./${cfg}" 2>/dev/null || true)"
    [ -n "${cfg_json}" ] || { log "[WARN] image config ${cfg} missing inside ${path}"; return 1; }
    printf '%s' "${cfg_json}" | python3 -c '
import json, sys
meta = json.load(sys.stdin)
arch = (meta.get("architecture") or "").lower()
if arch != "arm64":
    raise SystemExit(f"unexpected image architecture: {arch!r} (expected arm64)")
' || return 1
    log "Verifying uncompressed layer diffIDs inside ${path} ..."
    local vtar="${COS_WORK_DIR}/verify-diffid.tar"
    rm -f "${vtar}"
    if ! zstd -dc "${path}" > "${vtar}"; then
        rm -f "${vtar}"
        log "[WARN] Failed to decompress ${path} for diffID verification"
        return 1
    fi
    if ! python3 - "${vtar}" <<'PYDIFF'
import gzip, hashlib, json, sys, tarfile

def find_member(tf, name):
    cands = (name, "./" + name.lstrip("./"), name.lstrip("./"))
    for c in cands:
        try:
            return tf.getmember(c)
        except KeyError:
            pass
    return None

def sha256_layer(fobj):
    head = fobj.read(2)
    fobj.seek(0)
    src = gzip.GzipFile(fileobj=fobj) if head == b"\x1f\x8b" else fobj
    h = hashlib.sha256()
    while True:
        buf = src.read(1024 * 1024)
        if not buf:
            break
        h.update(buf)
    return "sha256:" + h.hexdigest()

with tarfile.open(sys.argv[1], mode="r:") as tf:
    mm = find_member(tf, "manifest.json")
    if mm is None:
        raise SystemExit("manifest.json missing")
    manifest = json.load(tf.extractfile(mm))
    layers = manifest[0].get("Layers") or []
    cfg_name = manifest[0].get("Config") or ""
    cm = find_member(tf, cfg_name)
    if cm is None:
        raise SystemExit(f"config {cfg_name!r} missing")
    cfg = json.load(tf.extractfile(cm))
    diff_ids = ((cfg.get("rootfs") or {}).get("diff_ids")) or []
    if not layers or len(layers) != len(diff_ids):
        raise SystemExit(f"layer count mismatch: layers={len(layers)} diff_ids={len(diff_ids)}")
    for idx, (layer_path, expected) in enumerate(zip(layers, diff_ids)):
        lm = find_member(tf, layer_path)
        if lm is None:
            raise SystemExit(f"layer {idx} ({layer_path}) missing in archive")
        got = sha256_layer(tf.extractfile(lm))
        if got != expected:
            raise SystemExit(f"invalid diffID for layer {idx}: expected {expected}, got {got}")
    print(f"Verified {len(layers)} layer diffIDs OK")
PYDIFF
    then
        rm -f "${vtar}"
        log "[WARN] Layer diffID verification failed for ${path}"
        return 1
    fi
    rm -f "${vtar}"
}

verify_apk_zip() {
    local path="$1"
    [ -s "${path}" ] || return 1
    local sz
    sz="$(stat -c '%s' "${path}")"
    [ "${sz}" -ge 102400 ] || return 1
    python3 - "${path}" <<'PYEOF'
import sys, zipfile
p = sys.argv[1]
with zipfile.ZipFile(p, "r") as zf:
    bad = zf.testzip()
    if bad is not None:
        raise SystemExit(f"corrupt zip entry: {bad}")
PYEOF
}

log "=== [2b/5] Preparing offline Android bundle: ${ANDROID_IMAGE} ==="

if [ -s "${BUNDLE_FILE}" ] && verify_bundle_tar_zst "${BUNDLE_FILE}" "${ANDROID_IMAGE}"; then
    log "Existing offline Redroid bundle verified: ${BUNDLE_FILE}"
else
    DOCKER=()
    if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
        DOCKER=(docker)
    elif command -v sudo >/dev/null 2>&1 && command -v docker >/dev/null 2>&1 && sudo -n docker info >/dev/null 2>&1; then
        DOCKER=(sudo docker)
    fi

    fetched=0
    if command -v skopeo >/dev/null 2>&1; then
        log "Pulling ${ANDROID_IMAGE} (linux/arm64) via skopeo (canonical docker-archive) ..."
        TMP_TAR="${COS_WORK_DIR}/redroid-tmp.tar"
        rm -f "${TMP_TAR}"
        if skopeo copy --retry-times 3 --override-os linux --override-arch arm64 \
            "docker://docker.io/${ANDROID_IMAGE}" \
            "docker-archive:${TMP_TAR}:${ANDROID_IMAGE}"; then
            log "Compressing ${TMP_TAR} -> ${BUNDLE_FILE}.tmp ..."
            zstd -T0 -6 -q "${TMP_TAR}" -o "${BUNDLE_FILE}.tmp"
            rm -f "${TMP_TAR}"
            TMP_TAR=""
            fetched=1
        else
            log "[WARN] skopeo fetch failed; falling back to Docker pull/save..."
            rm -f "${TMP_TAR}"
            TMP_TAR=""
        fi
    fi

    if [ "${fetched}" -eq 0 ] && [ "${#DOCKER[@]}" -gt 0 ]; then
        log "Pulling ${ANDROID_IMAGE} (linux/arm64) via Docker ..."
        pulled=0
        for attempt in 1 2 3; do
            if "${DOCKER[@]}" pull --platform linux/arm64 "${ANDROID_IMAGE}"; then
                pulled=1
                break
            fi
            log "[WARN] Docker pull attempt ${attempt}/3 failed; retrying in 5s..."
            sleep 5
        done
        [ "${pulled}" -eq 1 ] || die "Failed to pull ${ANDROID_IMAGE} via Docker"
        arch="$("${DOCKER[@]}" image inspect -f '{{.Architecture}}' "${ANDROID_IMAGE}" 2>/dev/null || true)"
        [ "${arch}" = "arm64" ] || die "Pulled image arch is '${arch}', expected 'arm64'"
        log "Saving & compressing ${ANDROID_IMAGE} -> ${BUNDLE_FILE}.tmp ..."
        "${DOCKER[@]}" save "${ANDROID_IMAGE}" | zstd -T0 -6 -q -o "${BUNDLE_FILE}.tmp"
        "${DOCKER[@]}" rmi -f "${ANDROID_IMAGE}" >/dev/null 2>&1 || true
        fetched=1
    fi

    [ "${fetched}" -eq 1 ] || die "Neither skopeo nor Docker daemon could fetch ${ANDROID_IMAGE}"

    verify_bundle_tar_zst "${BUNDLE_FILE}.tmp" "${ANDROID_IMAGE}" || die "Bundle verification failed for ${BUNDLE_FILE}.tmp"

    if [ "${#DOCKER[@]}" -gt 0 ]; then
        log "Running real docker load round-trip test on ${BUNDLE_FILE}.tmp ..."
        "${DOCKER[@]}" rmi -f "${ANDROID_IMAGE}" >/dev/null 2>&1 || true
        if ! zstd -dc "${BUNDLE_FILE}.tmp" | "${DOCKER[@]}" load; then
            die "docker load round-trip test FAILED for ${BUNDLE_FILE}.tmp"
        fi
        if ! "${DOCKER[@]}" image inspect "${ANDROID_IMAGE}" >/dev/null 2>&1; then
            die "docker load succeeded but ${ANDROID_IMAGE} is missing in docker image inspect"
        fi
        "${DOCKER[@]}" rmi -f "${ANDROID_IMAGE}" >/dev/null 2>&1 || true
        log "docker load round-trip test PASSED!"
    fi
    mv -f "${BUNDLE_FILE}.tmp" "${BUNDLE_FILE}"
fi

printf '%s\n' "${ANDROID_IMAGE}" > "${REF_FILE}"
(cd "${OUT_DIR_AND}" && sha256sum "$(basename "${BUNDLE_FILE}")" > "$(basename "${BUNDLE_FILE}").sha256")

# Fetch offline microG APKs (GmsCore + FakeStore Companion)
GMS_APK="${MICROG_OUT}/com.google.android.gms.apk"
VENDING_APK="${MICROG_OUT}/com.android.vending.apk"

if verify_apk_zip "${GMS_APK}" && verify_apk_zip "${VENDING_APK}"; then
    log "Existing offline microG APKs verified in ${MICROG_OUT}"
else
    log "Fetching latest microG GmsCore & FakeStore APKs for offline use ..."
    CURL_HDR=(-H "User-Agent: r28s-os/2.1")
    if [ -n "${GITHUB_TOKEN:-}" ]; then
        CURL_HDR+=(-H "Authorization: Bearer ${GITHUB_TOKEN}")
    fi
    META="$(curl -fSL --retry 3 --connect-timeout 20 "${CURL_HDR[@]}" \
        "https://api.github.com/repos/microg/GmsCore/releases/latest")"
    read -r GMS_URL VENDING_URL < <(printf '%s' "${META}" | python3 -c '
import json, re, sys
data = json.load(sys.stdin)
gms = vending = ""
for a in data.get("assets") or []:
    name = a.get("name") or ""
    url = a.get("browser_download_url") or ""
    if not gms and re.match(r"^com\.google\.android\.gms-[0-9]+\.apk$", name):
        gms = url
    elif not vending and re.match(r"^com\.android\.vending-[0-9]+\.apk$", name):
        vending = url
if not gms or not vending:
    raise SystemExit(f"Could not resolve microG APK URLs (gms={bool(gms)}, vending={bool(vending)})")
print(gms, vending)
')
    curl -fSL --retry 3 --connect-timeout 30 -o "${GMS_APK}.tmp" "${GMS_URL}"
    verify_apk_zip "${GMS_APK}.tmp" || die "Downloaded GmsCore APK failed ZIP verification"
    mv -f "${GMS_APK}.tmp" "${GMS_APK}"

    curl -fSL --retry 3 --connect-timeout 30 -o "${VENDING_APK}.tmp" "${VENDING_URL}"
    verify_apk_zip "${VENDING_APK}.tmp" || die "Downloaded FakeStore APK failed ZIP verification"
    mv -f "${VENDING_APK}.tmp" "${VENDING_APK}"
fi

BUNDLE_SZ="$(stat -c '%s' "${BUNDLE_FILE}")"
BUNDLE_SHA="$(sha256sum "${BUNDLE_FILE}" | awk '{print $1}')"
GMS_SZ="$(stat -c '%s' "${GMS_APK}")"
VENDING_SZ="$(stat -c '%s' "${VENDING_APK}")"
cat > "${OUT_DIR_AND}/bundle-info.txt" <<EOF
image_ref=${ANDROID_IMAGE}
bundle_file=$(basename "${BUNDLE_FILE}")
bundle_bytes=${BUNDLE_SZ}
bundle_sha256=${BUNDLE_SHA}
microg_gms_bytes=${GMS_SZ}
microg_vending_bytes=${VENDING_SZ}
built_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)
EOF

log "Offline Android bundle ready: ${BUNDLE_FILE} ($(du -h "${BUNDLE_FILE}" | awk '{print $1}')); microG GMS=$(du -h "${GMS_APK}" | awk '{print $1}'), FakeStore=$(du -h "${VENDING_APK}" | awk '{print $1}')"
