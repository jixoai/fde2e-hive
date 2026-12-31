#!/usr/bin/env bash
# Build the FDE2E Account icon from scratch, deterministically.
#
#   1. generate the layered SVG artwork (scripts/gen-artwork.py)
#   2. create the layered Icon Composer document with `vitro new`
#   3. set Liquid Glass materials, gradient fills and the dark / mono annotations
#   4. render the appearances, the 1024 master, the size ladder and the web files
#
# Run from the account-icon directory:  bash scripts/build-icon.sh
set -euo pipefail

HERE="$(cd "$(dirname "$0")/.." && pwd)"
V="${VITRO:-/Applications/Vitro.app/Contents/Resources/vitro}"
cd "$HERE"

python3 scripts/gen-artwork.py

rm -rf account.icon
"$V" new account.icon \
  --group "Nodes=assets/identity.svg,assets/node-account.svg,assets/node-cyan.svg,assets/node-violet.svg,assets/node-green.svg,assets/node-red.svg" \
  --group "Branches=assets/branches.svg" \
  --background "linear:#161154,#4636DE" \
  --platform ios,macos

# ---- Default appearance -----------------------------------------------------
# Nodes: coloured glass beads with outside highlights and a chromatic shadow
# (the coloured nodes cast tinted shadows on the indigo background).
"$V" set account.icon --group "Nodes" specular=outside shadow=chromatic:0.5 translucency=0.28 refractivity=0.12,0.2 --in-place
"$V" set account.icon --layer "Nodes/node-account" "fill=linear:#FFD05E,#E8A22B" --in-place
"$V" set account.icon --layer "Nodes/node-cyan"    "fill=linear:#8AE0FF,#2AB4EA" --in-place
"$V" set account.icon --layer "Nodes/node-violet"  "fill=linear:#BEABFF,#7F5CE8" --in-place
"$V" set account.icon --layer "Nodes/node-green"   "fill=linear:#8FF0BC,#3FC57F" --in-place
"$V" set account.icon --layer "Nodes/node-red"     "fill=linear:#FF8A77,#DB4330" --in-place
"$V" set account.icon --layer "Nodes/identity"     "fill=#FFFFFF" --in-place

# Branches: one fused piece of clear glass (no refraction — moderate values
# notch the drops at 32 px), white -> pale periwinkle.
"$V" set account.icon --group "Branches" specular=outside shadow=neutral:0.45 translucency=0.15 --in-place
"$V" set account.icon --layer "Branches/branches" "fill=linear:#FFFFFF,#DCE4FF" --in-place

# ---- Dark appearance --------------------------------------------------------
# System dark background; the nodes keep their colours but are slightly subdued
# and cast layer-colour shadows; the branches become solid white glass.
"$V" set account.icon fill=system-dark --appearance dark --in-place
"$V" set account.icon --group "Nodes" --appearance dark shadow=layer-color:0.55 translucency=0.22 --in-place
"$V" set account.icon --group "Branches" --appearance dark translucency=off shadow=neutral:0.35 --in-place
"$V" set account.icon --layer "Branches/branches" --appearance dark "fill=#FFFFFF" --in-place

# ---- Mono annotation (clear + tinted) --------------------------------------
# Values only: the gold root is near-white (the recognizable element), the four
# children sit at distinct mid grays, the branches are bright neutral glass.
# No translucency, so the clear appearance stays crisp; neutral shadows.
"$V" set account.icon --group "Nodes" --appearance mono translucency=off shadow=neutral:0.6 specular=outside --in-place
"$V" set account.icon --group "Branches" --appearance mono translucency=off --in-place
"$V" set account.icon --layer "Nodes/node-account" --appearance mono "fill=linear:#FFFFFF,#ECECEC" --in-place
"$V" set account.icon --layer "Nodes/node-cyan"    --appearance mono "fill=linear:#B4B4B4,#8E8E8E" --in-place
"$V" set account.icon --layer "Nodes/node-violet"  --appearance mono "fill=linear:#A6A6A6,#808080" --in-place
"$V" set account.icon --layer "Nodes/node-green"   --appearance mono "fill=linear:#A6A6A6,#808080" --in-place
"$V" set account.icon --layer "Nodes/node-red"     --appearance mono "fill=linear:#A6A6A6,#808080" --in-place
"$V" set account.icon --layer "Nodes/identity"     --appearance mono "fill=#5A5A5A" --in-place
"$V" set account.icon --layer "Branches/branches"  --appearance mono "fill=linear:#FFFFFF,#D2D2D2" --in-place

# ---- Render: master, ladder, web, appearances ------------------------------
mkdir -p renders web screens
# 1024 master (full-bleed squircle, transparent corners outside the shape)
"$V" render account.icon --appearance default --size 1024 -o renders/icon-1024.png
# Size ladder (sips Lanczos-equivalent, same as the center catalog pipeline)
for n in 16 32 64 128 256 512; do
  sips -z "$n" "$n" renders/icon-1024.png --out "renders/$n.png" >/dev/null
done
cp renders/icon-1024.png renders/1024.png
# Web files the UX lane copies to apps/web/public/account-icon/
cp renders/256.png web/icon-256.png
cp renders/64.png  web/icon-64.png
cp renders/32.png  web/icon-32.png
# Apple touch icon: full-bleed square (opaque, system applies its own mask)
"$V" render account.icon --appearance default --size 180 --no-shape -o web/apple-touch-icon.png
# Appearance evidence (1024 each)
"$V" render account.icon --appearance default,dark,clear-light,clear-dark,tinted-light,tinted-dark -o renders
mv renders/account-Default.png      renders/appearance-default.png
mv renders/account-Dark.png         renders/appearance-dark.png
mv renders/account-ClearLight.png   renders/appearance-clear-light.png
mv renders/account-ClearDark.png    renders/appearance-clear-dark.png
mv renders/account-TintedLight.png  renders/appearance-tinted-light.png
mv renders/account-TintedDark.png   renders/appearance-tinted-dark.png
"$V" render account.icon --appearance all --overview -o screens/appearances

echo "build done"
