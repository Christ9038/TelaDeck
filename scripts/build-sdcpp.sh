#!/usr/bin/env bash
# Builds sd-cli (stable-diffusion.cpp) with CUDA, which TelaDeck uses for SeedVR2 upscaling.
# Needs git, cmake, ninja and the CUDA toolkit. Usage: scripts/build-sdcpp.sh [data-dir]
set -euo pipefail
TAG=master-1206-baf0da0
DATA=${1:-${TELADECK_DATA:-$HOME/.teladeck}}
SRC=$DATA/tools/src/stable-diffusion.cpp
mkdir -p "$DATA/tools/src"
[ -d "$SRC" ] || git clone --recursive https://github.com/leejet/stable-diffusion.cpp "$SRC"
git -C "$SRC" fetch --tags -q
git -C "$SRC" checkout -q "$TAG"
git -C "$SRC" submodule update --init --recursive -q
cmake -S "$SRC" -B "$SRC/build" -G Ninja -DCMAKE_BUILD_TYPE=Release -DSD_CUDA=ON -DSD_SERVER_BUILD_FRONTEND=OFF
cmake --build "$SRC/build" --target sd-cli
ln -sfn "$SRC/build/bin/sd-cli" "$DATA/tools/sd-cli"
echo "sd-cli installed at $DATA/tools/sd-cli"
