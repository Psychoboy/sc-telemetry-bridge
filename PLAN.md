# SC Telemetry Bridge — Plan

Small self-hosted Go app that runs on the game PC, reads Star Citizen's Game Telemetry API
(gRPC, `127.0.0.1:2942`, SDK 5.0.4) and exposes it over a LAN HTTP API + web UI.
PenguinTwitchBot (stream PC) calls it with its ExternalApi sub-action. Never exposed to the internet.

## Decisions
- Go, single Windows binary, embedded plain HTML/JS UI (no build step), low memory/CPU.
- HTTP on `0.0.0.0:8742` by default, port configurable.
- Bearer token auth (generated on first run, shown in UI); optional caller IP allowlist.
- Viewer actions: on, but only ever run when the API is called. Per-action allowlist, cooldown,
  optional hold_ms, global kill switch, in-game/not-in-menu guard. Game status returned as JSON.
- Protos vendored from `cig-oss/starcitizen-sdk` per game release (no backward-compat guarantee).
- Git: repo set up by the user (2026-12-18). Commit only when asked.

## Phases
1. [x] Skeleton: Go module, vendored protos + generated code, config file, telemetry client
       with reconnect/backoff, `GET /api/state`. Cross-compile `windows/amd64`.
       Done: `GET /api/status`, `GET /api/state[/{part}]`, `GET /api/text/{location|ship|qt}`
       (plain text for the bot, which only gets the raw reply). Loopback needs no token.
       ~12 MB RSS idle, 13 MB exe. Race tests need gcc (not installed).
2. [x] Actions: `GET /api/actions` (game list + allowlist settings), `POST /api/actions/{name}`
       with token, allowlist, cooldowns, kill switch.
       Done: rules in config.json `actions` ({enabled, cooldownSec, holdMs, label}) + `actionsEnabled`.
       Hold comes from the rule only, never the caller. `?format=text` gives a chat-ready reply.
       `-demo` flag: built-in fake game (60s loop Lorville → QT → Area18, 5 actions) — also used by tests.
3. [x] UI: connection status, live state (~4 Hz), action allowlist + test buttons, settings.
       Done: `internal/server/ui/index.html` embedded, served at `/` (no token needed for the page itself;
       remote browsers prompt for the token, kept in localStorage). Polls status/state every 250 ms, paused when hidden.
       `GET/PATCH /api/config`, `POST /api/config/token` are game-PC-only (loopback) so the bot's token can't
       widen its own allowlist or flip the kill switch; remote browsers get a read-only view.
       PATCH applies only the fields sent; an action rule set to null is removed; apiToken is ignored.
       Bind/port changes need a restart (`restartNeeded` flag). User checked it in a browser.
4. [x] Change detector: derived events (death, downed, QT start/arrive, location, CrimeStat,
       vehicle enter/exit), `GET /api/events` (SSE).
       Done: `internal/events` (Detector diffs every frame via `telemetry.Client.OnFrame`; Hub keeps the last 100,
       fans out to subscribers, drops slow ones). Types: spawn, dead, downed, respawn, seat_enter, seat_leave
       (from the game's own events), vehicle_enter/exit, qt_start/qt_arrive (on TRAVELING), crimestat,
       location (must hold 3s, not reported mid-quantum), game_state. Each has chat-ready `text`.
       `GET /api/events` SSE (resumes from Last-Event-ID or `?since=`, 20s pings, no named events),
       `GET /api/events/recent[?since=]` JSON. UI has a live event log (fetch-streamed so it can send the token).
       Demo loop now also walks outside the ship at 50-58s.
5. [x] Docs: README with in-game setup and example bot ExternalApi configs (`!location`, `!gear`, `!lights`).
       Done: README.md, docs/actions.md (real list from the game, 2026-12-18).
       Real game (Alpha 5.0.0): 191 actions, not just ship ones: player (toggleEquipHelmet, toggle_flashlight,
       visor_wipe, mobiglas), 34 emotes, v_lights. Same list in loading and on foot; the game rejects at trigger time.
       UI panel renamed "Viewer actions", has a filter and tags risky ones (self-destruct, eject, power off, …).
       Live data and events confirmed against the real game (location, game_state). Oxygen gauge is 0-1, health 0-100.
       Not yet: a real action triggered from the UI's Test button.

6. [x] More data, as plain text (until the bot can parse JSON): built-in texts summary, location, jurisdiction,
       player, health, wallet, crimestat, contract, ship, shipstatus, flight, qt, weapons, game, perf.
       Templates `{path|filter}` (values.go, checked against the schema on save); custom named texts in
       config `texts` (override built-ins); `/api/text?t=`, `/api/value/{path...}`, `/api/fields`.
       Contract details are sent once per revision: telemetry client caches them per stream (keepContract).
       New events: contract_tracked, contract_objective, missile_warning (annunciator, 15s repeat guard), shields_down.
7. [x] OBS overlays: config `overlays` (kind text|alerts, lines, showIf, events, seconds, style incl. custom CSS),
       `/overlay/{name}` page (public, transparent, polls `/overlay/{name}/data` 4 Hz; alerts stream `/api/events`),
       `/studio` editor page (presets, live preview with `?demo=1`, field browser, template tester, chat texts).
       Overlay key (`?key=`, config `overlayKey`) reads only overlay data + events; tested that it opens nothing else.
       URLs prefer 192.168.x; address picker in the studio.
       Checked with headless Chrome screenshots against the demo; not yet in OBS itself.

## SDK licence
- User reviewed §4/§5 (2026-12-18) and chose viewer-triggered actions as originally planned:
  manual, per-call interaction for streams, not automation.

## Follow-up (separate)
- Inbound webhook trigger in PenguinTwitchBot + webhook outputs here (event → bot action).
