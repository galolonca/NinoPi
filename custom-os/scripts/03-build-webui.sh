#!/usr/bin/env bash
# Vet, test, and cross-compile static ARM64 binary r28s-webui

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "${SCRIPT_DIR}/common.sh"

cos_ensure_dirs
START_TS="$(date +%s)"
log "=== [3/5] Building static ARM64 r28s-webui ==="

command -v go >/dev/null 2>&1 || die "Go compiler not found"
log "Go version: $(go version)"

WEBUI_SRC="${COS_DIR}/webui"
WEBUI_ART="${COS_ART_DIR}/webui"
rm -rf "${WEBUI_ART}"
mkdir -p "${WEBUI_ART}"

cd "${WEBUI_SRC}"
go vet ./...
go test -race -v ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.appVersion=${OS_VER}" -o "${WEBUI_ART}/r28s-webui" .
chmod 0755 "${WEBUI_ART}/r28s-webui"
(cd "${WEBUI_ART}" && sha256sum r28s-webui > r28s-webui.sha256)

log "r28s-webui built in $(( $(date +%s) - START_TS ))s: $(du -h "${WEBUI_ART}/r28s-webui" | awk '{print $1}')"

# Also build static ARM64 amneziawg-go (panic-proof userspace AmneziaWG engine)
AWG_GO_TAG="v3.1.20261221"
AWG_GO_DIR="${COS_SRC_DIR}/amneziawg-go"
rm -rf "${AWG_GO_DIR}"
log "Building userspace amneziawg-go (${AWG_GO_TAG}) for linux/arm64 ..."
if git clone --depth 1 --branch "${AWG_GO_TAG}" https://github.com/amnezia-vpn/amneziawg-go.git "${AWG_GO_DIR}" 2>&1; then
    printf 'package main\n\nconst Version = "%s"\n' "${AWG_GO_TAG}" > "${AWG_GO_DIR}/version.go"
    if (cd "${AWG_GO_DIR}" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "${WEBUI_ART}/amneziawg-go" .); then
        chmod 0755 "${WEBUI_ART}/amneziawg-go"
        log "amneziawg-go built: $(du -h "${WEBUI_ART}/amneziawg-go" | awk '{print $1}')"
    else
        warn "amneziawg-go build failed (non-fatal)"
    fi
else
    warn "amneziawg-go clone failed (non-fatal)"
fi
if [ "${CLEAN_SRC}" -eq 1 ]; then
    rm -rf "${AWG_GO_DIR}"
fi
