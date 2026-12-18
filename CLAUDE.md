# SC Telemetry Bridge

Go app on the game PC: reads Star Citizen's Game Telemetry gRPC API and serves a LAN HTTP API + UI.
PenguinTwitchBot (stream PC) calls it with its ExternalApi sub-action, which only gets the raw reply
text — hence the plain-text endpoints (`/api/text/*`, `?format=text`).

`PLAN.md` holds the phases, decisions and status; update it after every step.

## Tooling (not on the default PATH)
`export PATH=$HOME/.local/go/bin:$HOME/go/bin:$HOME/.local/protoc/bin:$PATH`

- `go test ./...` — tests run against `internal/demo` (fake game); no gcc, so no `-race`.
- `./build.sh` — Windows exe + SDK licence into `dist/`.
- `./gen.sh` — regenerate `internal/pb` after copying protos from a new SDK release
  (github.com/cig-oss/starcitizen-sdk, `crates/sc-telemetry-proto/proto`).
- `go run . -demo -config /tmp/x.json` — run against the fake game (the real game is usually not running).

## Notes
- The API has no backward-compat guarantee between game releases; protos in `proto/` are vendored unchanged.
- Viewer-triggered actions are a deliberate user decision (see PLAN.md); keep the allowlist, cooldowns,
  kill switch and in-game guard.
- Keep it small: low memory/CPU, no frontend build step, minimal comments.
