#!/usr/bin/env bash
# 一键构建 Android APK（通用版）
#
# 用法：
#   bash scripts/build-apk.sh            # assembleDebug
#   bash scripts/build-apk.sh release    # assembleRelease
#
# 环境要求：
#   - Node 20+ / pnpm
#   - JDK 17（JAVA_HOME）
#   - Android SDK（ANDROID_HOME 或 front/android/local.properties 里的 sdk.dir）
#
# 构建前请先按 front/.env.example 配置 front/.env，线路地址会在构建时写进产物。
set -euo pipefail

VARIANT="${1:-debug}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
FRONT="$ROOT/front"
ANDROID_DIR="$FRONT/android"
ASSETS="$ANDROID_DIR/app/src/main/assets"

if ! command -v pnpm >/dev/null 2>&1; then
  echo "未找到 pnpm，请先执行: npm install -g pnpm"
  exit 1
fi

if [ -z "${JAVA_HOME:-}" ] && ! command -v java >/dev/null 2>&1; then
  echo "未找到 JAVA_HOME / java，请安装 JDK 17 并设置 JAVA_HOME"
  exit 1
fi

if [ ! -f "$FRONT/.env" ]; then
  echo "提示：未找到 front/.env，将使用默认占位地址（example.com）。"
  echo "      如需 App 自动连接自己的服务器，请先: cp front/.env.example front/.env 并填写。"
fi

VERSION_CODE=$(grep -oE 'versionCode [0-9]+' "$ANDROID_DIR/app/build.gradle" | awk '{print $2}')
echo "== 目标版本 versionCode=$VERSION_CODE variant=$VARIANT =="

echo "== 1/4 安装前端依赖并生成静态站点 =="
cd "$FRONT"
if [ ! -d node_modules ]; then
  pnpm install
fi
pnpm run generate

echo "== 2/4 同步网页产物进 Android 工程 =="
[ -d "$FRONT/.output/public" ] || { echo "缺少前端产物: $FRONT/.output/public"; exit 1; }

# 清掉历史遗留的 public.old* 副本（避免被打进 APK）
if ls "$ASSETS"/public.old* >/dev/null 2>&1; then
  rm -rf "$ASSETS"/public.old*
fi

# 先整体搬走旧目录再全量拷贝，避免清空目录时出现权限/并发问题
if [ -d "$ASSETS/public" ]; then
  mv "$ASSETS/public" "$ASSETS/public.bak.$(date +%s)"
fi
mkdir -p "$ASSETS/public"
cp -a "$FRONT/.output/public/." "$ASSETS/public/"
if ls "$ASSETS"/public.bak.* >/dev/null 2>&1; then
  rm -rf "$ASSETS"/public.bak.*
fi
echo "已同步 $(find "$ASSETS/public" -type f | wc -l) 个文件"

echo "== 3/4 同步 Capacitor 配置/插件 =="
cd "$FRONT"
npx cap sync android

echo "== 4/4 Gradle 构建 =="
cd "$ANDROID_DIR"
# 清理增量资源缓存，确保新网页一定被打进包
./gradlew clean "assemble${VARIANT^}" --console=plain

APK="$ANDROID_DIR/app/build/outputs/apk/$VARIANT/app-$VARIANT.apk"
if [ ! -f "$APK" ]; then
  echo "构建产物不存在: $APK"
  exit 1
fi

DIST="$ROOT/dist"
mkdir -p "$DIST"
OUT="$DIST/pengyouquan-v${VERSION_CODE}-${VARIANT}.apk"
cp "$APK" "$OUT"
echo "== 产物: $OUT =="
ls -lh "$OUT"
