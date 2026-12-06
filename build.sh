#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
mkdir -p dist

VERSION="${VERSION:-2.2.0}"
VERSION="${VERSION#v}"
REPO="${REPO:-qianshou330-cyber/contract-order-checker}"
NOTES="${RELEASE_NOTES:-1. 默认回归纯翻页智能采集（不再点击无权限的「导出」按钮，支持自动切换每页最大条数加速翻页）\n2. 新增「💎 增值订单查询（偷跟核查）」：仅查当天（周六/周日及内置2025-2027中国官方法定节假日）结束时间 20:05 与 21:05 全品种订单，支持日期早停极速采集\n3. 粘贴合规白名单后自动反查所有偷跟增值订单人群，按累加「交易金额」降序展示并支持一键复制与导出 Excel}"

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
