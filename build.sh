#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p dist
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/sc-telemetry-bridge.exe .
cp third_party/starcitizen-sdk/LICENSE dist/STARCITIZEN-SDK-LICENSE.txt
