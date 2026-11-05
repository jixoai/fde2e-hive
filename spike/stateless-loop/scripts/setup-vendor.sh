#!/usr/bin/env bash
# 复跑准备：拉取 pi（pinned commit）→ 安装 workspace → 编译 pi-ai dist
set -euo pipefail
cd "$(dirname "$0")/.."

PI_REPO="https://github.com/earendil-works/pi.git"
PI_COMMIT="d57c2d2"

if [ ! -d vendor/pi/.git ]; then
  mkdir -p vendor
  git clone --depth 50 "$PI_REPO" vendor/pi
  git -C vendor/pi fetch --depth 1 origin "$PI_COMMIT"
  git -C vendor/pi checkout -q "$PI_COMMIT"
fi

npm install --no-audit --no-fund

# pi-ai 是唯一没有 "source" 导出条件的包，必须编译 dist；
# 浅克隆缺内置 provider 的 model-data JSON，tsc 会报缺 JSON 但会 emit——
# 本 MVP 只用 faux/custom provider，不需要内置模型目录。
if [ ! -f vendor/pi/packages/ai/dist/index.js ]; then
  (cd vendor/pi/packages/ai && ../../../../node_modules/typescript/bin/tsc -p tsconfig.build.json || true)
fi

echo "ready: npm start / npm run e2e"
