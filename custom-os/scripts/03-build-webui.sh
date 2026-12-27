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
go test -v ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "${WEBUI_ART}/r28s-webui" .
chmod 0755 "${WEBUI_ART}/r28s-webui"
(cd "${WEBUI_ART}" && sha256sum r28s-webui > r28s-webui.sha256)

log "r28s-webui built in $(( $(date +%s) - START_TS ))s: $(du -h "${WEBUI_ART}/r28s-webui" | awk '{print $1}')"
