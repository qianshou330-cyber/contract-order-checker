#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
mkdir -p dist

VERSION="${VERSION:-2.1.0}"
VERSION="${VERSION#v}"
REPO="${REPO:-qianshou330-cyber/contract-order-checker}"
NOTES="${RELEASE_NOTES:-1. 支持后台导出 .xlsx 全量极速解析（自动点击确认弹窗 + 总条数完整性校验 + 异常自动降级翻页）\n2. 支持软件内免 Token 一键在线更新（多镜像加速 + SHA-256 严格校验 + 保留本机 config.json）\n3. 支持顶栏直接导入本地 Excel/CSV 文件秒算核对}"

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
