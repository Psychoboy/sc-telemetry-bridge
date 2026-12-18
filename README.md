# SC Telemetry Bridge

Runs on the PC that plays Star Citizen. It reads the game's **Game Telemetry** API and serves it on your
LAN, so a bot on another PC (e.g. PenguinTwitchBot on the stream PC) can answer chat commands like
`!location`, and let viewers trigger the game actions you allow (landing gear, lights, helmet, emotes, …).

It never talks to the internet and does nothing until something calls it.

## Setup

1. **In the game:** Options → Comms → turn on **Game Telemetry**. Turn on **Game Telemetry Actions** too if
   you want viewer actions. Copy the **passphrase** shown there.
2. **Run** `sc-telemetry-bridge.exe` on the game PC. It creates `config.json` next to itself.
   Windows Firewall will ask: allow **private networks** so the stream PC can reach it.
3. **Open** <http://localhost:8742> on the game PC, paste the passphrase under **Settings**, Save.
   The header turns green (**Connected**) once you're in the game.
4. In **For the bot**, copy the URLs and the **API token** into your bot (below).

Settings can only be changed on the game PC. From another PC the page asks for the token and is read-only.

If the game makes a new passphrase, paste the new one in Settings.

## OBS overlays

Open **Overlays & texts** (top right of the page, or <http://localhost:8742/studio>) on the game PC.
Pick a preset (location, ship status, quantum travel, flight, vitals, wallet, contract, event alerts) and
press **New overlay**, change it if you like, then **Copy URL** and add it in OBS as a **Browser** source
(e.g. 800 × 200). The background is transparent, and edits reach OBS within a second, without a refresh.

- **Text** overlays show one or more lines of live data, written as templates (below). **Show only if**
  hides the overlay unless a field is set, e.g. `vehicle.state` (in a ship), `!vehicle.state` (not),
  `vehicle.state.quantum_travel.eta_seconds` (during a quantum jump).
- **Alerts** overlays pop up events ("Quantum jump to ArcCorp, ETA 42s!") for a few seconds. Tick the event
  types to show.
- **Style**: font, size, colours, background, alignment, padding, corners, shadow, plus custom CSS
  (`#box`, `.line-1`, `.line-2`, `.alert`, `.alert-qt_start`, …).

The URLs carry the **overlay key**, which can read overlay data and events and nothing else, so a URL seen
on stream can't trigger anything. **New key** replaces it (then update the URLs in OBS).

## Templates

Used by overlays and custom chat texts: text with `{field|filter}` placeholders.

```
📍 {actor.state.location.hierarchy.-1.display_name}
{vehicle.state.name}: shields {vehicle.state.shields.level|pct}, hull {vehicle.state.health|pct|or:n/a}
{actor.state.uec_balance|num} aUEC
{actor.state.location.hierarchy.*.display_name|reverse|join: · }
```

- **Fields** are named as in `/api/state`; the **Fields** panel lists every one with its current value
  (click to insert). A list takes an index (`.0`, `.-1` for the last) or `.*` for all.
- **Filters**: `pretty` (enum → words, e.g. `On foot`), `pct` (0–1 or a gauge → `85%`), `num` (`1,234`),
  `round:1`, `dur` (seconds → `1m 5s`), `dist` (meters → `12.3 km`), `onoff`, `upper`, `lower`,
  `join:sep`, `reverse`, `first`, `last`, `count`, `or:text` (shown when the value is missing).
- The **Template tester** shows the result live.

## Viewer actions

The game decides which actions can be triggered: about 190, from ship controls to `toggleEquipHelmet`,
`toggle_flashlight` and 34 emotes (see [docs/actions.md](docs/actions.md)). The **Viewer actions** panel lists
them with a filter box. Nothing can be triggered until you tick it. Dangerous ones (self-destruct, eject,
power off, jettison, unlocking doors, …) are tagged **risky**: don't give those to chat. For each action you set:

- **Chat label**: the name used in the bot's reply ("Landing gear triggered!").
- **Cooldown**: seconds before viewers can use it again.
- **Hold ms**: for holdable actions only, how long the button is held.

The **Viewer actions** switch at the top turns every action off at once. Actions also refuse while you're
not in the game or a menu is open, and the game itself refuses ones that make no sense right now
(e.g. landing gear while on foot): the bot then replies `Can't do Landing gear right now.` **Test** runs an action exactly as the bot would.

## PenguinTwitchBot

Use the **ExternalApi** sub-action. The **Copy** buttons give URLs with the token in them
(`?token=…`), so they work as-is; or leave it out of the URL and send the header
`Authorization: Bearer <your API token>`. Either way, keep the bridge off the internet. The bot puts the reply text into chat as-is.
Replace `192.168.1.50` below with the game PC's address (shown in **For the bot**).

### `!location`

| Field  | Value |
|--------|-------|
| Method | `GET` |
| URL    | `http://192.168.1.50:8742/api/text/location` |
| Header | `Authorization: Bearer <token>` |

Reply: `Lorville, Hurston, Stanton (armistice zone)`

Built-in texts (each `/api/text/<name>`):

| Name | Example |
|------|---------|
| `summary` | `SuperPenguinTV is on foot at Levski, Nyx.` |
| `location` | `Levski, Nyx, Nyx System` |
| `jurisdiction` | `Ungoverned` |
| `player` | `SuperPenguinTV` |
| `health` | `Health 100%, oxygen 100%, hunger 100%, thirst 100%, body 36.5°C.` |
| `wallet` | `15,017,061 aUEC` |
| `crimestat` | `No CrimeStat in Ungoverned.` |
| `contract` | `Delivery: Deliver 3/5 boxes to Area18 (2/4 done, 1h 12m left)` |
| `ship` | `RSI Aurora Mk I MR` |
| `shipstatus` | `RSI Aurora Mk I MR: NAV mode, landed, gear down, lights off, hull 100%, shields 100%, hydrogen 90%.` |
| `flight` | `230 m/s, 1.2 km altitude, heading 270°, 1.1 G (peak 4.2).` |
| `qt` | `Quantum traveling to ArcCorp, 12,345 km to go, arriving in 1m 12s.` |
| `weapons` | `All Weapons: 4 of 4 ready, 12 flares, 8 chaff.` |
| `game` | `In the 'verse.` |
| `perf` | `62 fps, 45 ms ping, server 30 fps.` (only while the game's debug display info is on) |

Make your own on the **Overlays & texts** page: a name and a template (see Templates), e.g. `cash` =
`{actor.state.uec_balance|num} aUEC` gives `/api/text/cash`. A custom text with a built-in's name replaces it.
For a one-off, `/api/text?t=<URL-encoded template>` works too.

### `!gear`

Tick `v_toggle_landing_system` in **Viewer actions** (label it e.g. `Landing gear`, cooldown 60), press its
**Copy URL** and paste that into the ExternalApi sub-action with method **POST**:

| Field  | Value |
|--------|-------|
| Method | `POST` |
| URL    | `http://192.168.1.50:8742/api/actions/v_toggle_landing_system?format=text` |
| Header | `Authorization: Bearer <token>` |

Replies: `Landing gear triggered!`, `Landing gear is on cooldown for 42s.`,
`Can't do that right now, not in the 'verse.`, `Viewer actions are turned off right now.`

### `!lights`

Same as `!gear` with `v_lights` (toggle) in the URL.

### `!helmet`, `!wave`, …

Same again with `toggleEquipHelmet`, `toggle_flashlight`, `emote_wave`, `emote_dance`, etc.

## HTTP API

The game PC itself (localhost or its own LAN address) needs no token; any other machine needs the token, as `Authorization: Bearer <token>` or `?token=<token>`
(and, if **Allowed IPs** is set, one of those addresses).

| Endpoint | What |
|----------|------|
| `GET /api/text/{name}` | One line of plain text for chat (built-in or custom) |
| `GET /api/text?t=<template>` | Fill a template once |
| `GET /api/texts` | Every text with its current reply |
| `GET /api/value/{path}` | One field as plain text, e.g. `/api/value/actor/state/uec_balance` (`?default=` when missing) |
| `GET /api/fields` | Every field path with its current value |
| `GET /api/status` | Connection state: `connected`, `game_offline`, `no_passphrase`, `auth_failed`, … |
| `GET /api/state` | Full latest telemetry frame as JSON; `/api/state/{actor,vehicle,game,…}` for one part |
| `GET /api/actions` | Actions the game offers, with your settings |
| `POST /api/actions/{name}` | Trigger one; JSON reply, or plain text with `?format=text` |
| `GET /api/events` | Live events as Server-Sent Events (resumes from `Last-Event-ID`) |
| `GET /api/events/recent` | Last 100 events as JSON (`?since=<id>`) |

Event types: `spawn`, `dead`, `downed`, `respawn`, `seat_enter`, `seat_leave`, `vehicle_enter`,
`vehicle_exit`, `qt_start`, `qt_arrive`, `crimestat`, `location`, `contract_tracked`, `contract_objective`,
`missile_warning`, `shields_down`, `game_state`. Each has a chat-ready `text`.

## Options

- `-config <path>`: config file (default: `config.json` next to the exe).
- `-demo`: run against a built-in fake game, to try things without Star Citizen.

The listen address and port are in Settings (restart after changing them). Default `0.0.0.0:8742`.

## Licence

Uses the Star Citizen SDK's telemetry protocol; see `STARCITIZEN-SDK-LICENSE.txt`. Under that licence,
every action must be started deliberately by a person (here: a viewer's chat command). Never wire events
to actions automatically.
