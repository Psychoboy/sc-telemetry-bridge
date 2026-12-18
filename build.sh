#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$HOME/.local/protoc/bin:$PATH"
mkdir -p dist
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/sc-telemetry-bridge.exe .
cp third_party/starcitizen-sdk/LICENSE dist/STARCITIZEN-SDK-LICENSE.txt
