#!/usr/bin/env bash
# Regenerates Go code from the vendored protos. Run after copying protos from a new SDK release.
set -euo pipefail
cd "$(dirname "$0")"
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$HOME/.local/protoc/bin:$PATH"
M="Msc/game/telemetry/v1/api.proto=sc-telemetry-bridge/internal/pb;pb,Msc/game/telemetry/v1/types.proto=sc-telemetry-bridge/internal/pb;pb"
mkdir -p internal/pb
protoc -I proto \
  --go_out=. --go_opt=module=sc-telemetry-bridge --go_opt="$M" \
  --go-grpc_out=. --go-grpc_opt=module=sc-telemetry-bridge --go-grpc_opt="$M" \
  sc/game/telemetry/v1/api.proto sc/game/telemetry/v1/types.proto
