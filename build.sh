#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
mkdir -p dist

VERSION="${VERSION:-2.2.2}"
VERSION="${VERSION#v}"
REPO="${REPO:-qianshou330-cyber/contract-order-checker}"
NOTES="${RELEASE_NOTES:-1. 彻底修复云盘同步桌面目录或杀软占用导致在线更新报 Access is denied 的问题\n2. 升级双阶段安全自更新：先在系统临时目录下载并完成 SHA-256 校验，原地改名受阻时自动切换纯 Go 无黑框退出接力替换（含重试与原地覆写容错），全程保留本机 config.json\n3. 保留登录后「已登录 · 待命」按需点击「💎 采集当天增值订单」或「📋 采集本月+上月」全部特性}"

ASSET_NAME="contract-order-checker-win64.exe"
OUT_ASCII="dist/${ASSET_NAME}"
OUT_CN="dist/期货跟单核对助手.exe"

echo "Building Windows x64 GUI executable v${VERSION}..."
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath \
  -ldflags="-s -w -H=windowsgui -X contract-order-checker/internal/version.Version=${VERSION}" \
  -o "$OUT_ASCII" ./cmd/checker

cp "$OUT_ASCII" "$OUT_CN"

SHA256=$(sha256sum "$OUT_ASCII" | awk '{print $1}')
PUBLISHED_AT=$(date -u +"%Y-%m-%dT%H:%M:%SZ")

VERSION="$VERSION" PUBLISHED_AT="$PUBLISHED_AT" NOTES="$NOTES" ASSET_NAME="$ASSET_NAME" SHA256="$SHA256" REPO="$REPO" python3 -c '
import json, os
repo = os.environ["REPO"]
ver = os.environ["VERSION"]
asset = os.environ["ASSET_NAME"]
manifest = {
    "version": ver,
    "published_at": os.environ["PUBLISHED_AT"],
    "notes": os.environ["NOTES"].replace("\\n", "\n"),
    "asset_name": asset,
    "sha256": os.environ["SHA256"],
    "download_urls": [
        f"https://github.com/{repo}/releases/download/v{ver}/{asset}"
    ]
}
with open("dist/latest.json", "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=2)
    f.write("\n")
'

ls -lh "$OUT_ASCII" "$OUT_CN" dist/latest.json
file "$OUT_ASCII" || true
echo "SHA256: $SHA256"
