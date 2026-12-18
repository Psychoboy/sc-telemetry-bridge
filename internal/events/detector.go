// Package events turns the telemetry frame stream into discrete, chat-ready events.
package events

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"sc-telemetry-bridge/internal/pb"
)

type Event struct {
	ID   uint64         `json:"id"`
	Time time.Time      `json:"time"`
	Type string         `json:"type"`
	Text string         `json:"text"`
	Data map[string]any `json:"data,omitempty"`
}

// locationSettle is how long a new location must hold before it is reported, so boundaries don't flap.
const locationSettle = 3 * time.Second

// alertRepeat keeps a held warning light from repeating its event.
const alertRepeat = 15 * time.Second

// Detector compares each frame with the one before. Not safe for concurrent use.
type Detector struct {
	missileAt  time.Time
	prev       *pb.TelemetryStreamResponse
	loc        []string // last reported location, outermost first
	pending    []string
	pendingAt  time.Time
	pendingSet bool
}

// Reset forgets the previous frame, so the next one is a new baseline (after a disconnect).
func (d *Detector) Reset() { *d = Detector{} }

func (d *Detector) Feed(f *pb.TelemetryStreamResponse, now time.Time) []Event {
	var out []Event
	add := func(typ, text string, data map[string]any) {
		out = append(out, Event{Time: now, Type: typ, Text: text, Data: data})
	}
	who := cmp.Or(f.GetActor().GetState().GetPlayerName(), "The pilot")

	for _, e := range f.GetEvents().GetEvents() {
		switch e.GetType() {
		case pb.GameEvent_GAME_EVENT_TYPE_ACTOR_SPAWN:
			add("spawn", who+" spawned in.", nil)
		case pb.GameEvent_GAME_EVENT_TYPE_ACTOR_DEAD:
			add("dead", who+" died!", nil)
		case pb.GameEvent_GAME_EVENT_TYPE_ACTOR_DOWNED:
			add("downed", who+" is down!", nil)
		case pb.GameEvent_GAME_EVENT_TYPE_ACTOR_RESPAWN:
			add("respawn", who+" respawned.", nil)
		case pb.GameEvent_GAME_EVENT_TYPE_ACTOR_ENTER_SEAT:
			add("seat_enter", who+" took a seat.", nil)
		case pb.GameEvent_GAME_EVENT_TYPE_ACTOR_LEAVE_SEAT:
			add("seat_leave", who+" left their seat.", nil)
		}
	}

	prev := d.prev
	d.prev = f
	inGame := f.GetGame().GetState() == pb.GameState_GAME_STATE_IN_GAME
	if prev == nil {
		if inGame {
			d.loc = names(f)
		}
		return out
	}

	if ps, s := prev.GetGame().GetState(), f.GetGame().GetState(); ps != s {
		switch s {
		case pb.GameState_GAME_STATE_IN_GAME:
			add("game_state", who+" entered the 'verse.", map[string]any{"state": "in_game"})
		case pb.GameState_GAME_STATE_FRONT_END:
			add("game_state", "Back at the main menu.", map[string]any{"state": "front_end"})
		}
	}
	if !inGame {
		d.pendingSet = false
		return out
	}

	pv, v := prev.GetVehicle().GetState(), f.GetVehicle().GetState()
	switch {
	case pv.GetName() == v.GetName():
	case v == nil:
		add("vehicle_exit", "Left the "+pv.GetName()+".", map[string]any{"vehicle": pv.GetName()})
	default:
		add("vehicle_enter", "Boarded the "+v.GetName()+".", map[string]any{"vehicle": v.GetName(), "manufacturer": v.GetManufacturer()})
	}

	traveling := pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_TRAVELING
	pq, q := pv.GetQuantumTravel(), v.GetQuantumTravel()
	if pq.GetState() != traveling && q.GetState() == traveling {
		data := map[string]any{}
		text := "Quantum jump"
		if dest := q.GetDestination().GetDisplayName(); dest != "" {
			text += " to " + dest
			data["destination"] = dest
		}
		if q.EtaSeconds != nil {
			text += fmt.Sprintf(", ETA %ds", int(q.GetEtaSeconds()))
			data["etaSeconds"] = q.GetEtaSeconds()
		}
		add("qt_start", text+"!", data)
	}
	if pq.GetState() == traveling && q.GetState() != traveling {
		data := map[string]any{}
		text := "Dropped out of quantum."
		if dest := pq.GetDestination().GetDisplayName(); dest != "" {
			text = "Quantum travel to " + dest + " complete."
			data["destination"] = dest
		}
		add("qt_arrive", text, data)
	}

	if alerting(v.GetAnnunciators().GetMisl()) && !alerting(pv.GetAnnunciators().GetMisl()) && now.Sub(d.missileAt) >= alertRepeat {
		d.missileAt = now
		add("missile_warning", "Incoming missile!", nil)
	}
	if pv.GetName() == v.GetName() && pv.GetShields() != nil && v.GetShields() != nil && pv.GetShields().GetLevel() > 0.05 && v.GetShields().GetLevel() <= 0.05 {
		add("shields_down", "Shields are down!", map[string]any{"vehicle": v.GetName()})
	}

	pc, c := prev.GetActor().GetState().GetTrackedContract().GetDetails(), f.GetActor().GetState().GetTrackedContract().GetDetails()
	switch {
	case c == nil:
	case c.GetTitle() != pc.GetTitle():
		add("contract_tracked", "Now on: "+c.GetTitle()+".", map[string]any{"title": c.GetTitle(), "giver": c.GetGiverName()})
	case c.GetObjectivesCompleted() > pc.GetObjectivesCompleted():
		add("contract_objective", fmt.Sprintf("Objective done (%d/%d) on %s.", c.GetObjectivesCompleted(), c.GetObjectivesTotal(), c.GetTitle()),
			map[string]any{"title": c.GetTitle(), "completed": c.GetObjectivesCompleted(), "total": c.GetObjectivesTotal()})
	}

	if pc, c := prev.GetActor().GetState().GetCrimeStat(), f.GetActor().GetState().GetCrimeStat(); pc != c {
		text := fmt.Sprintf("CrimeStat %d!", c)
		if c == 0 {
			text = "CrimeStat cleared."
		}
		add("crimestat", text, map[string]any{"from": pc, "to": c})
	}

	// Location: report once it settles, and not mid-quantum (it passes through system space).
	if n := names(f); len(n) > 0 && !slices.Equal(n, d.loc) && q.GetState() != traveling {
		if !d.pendingSet || !slices.Equal(n, d.pending) {
			d.pending, d.pendingAt, d.pendingSet = n, now, true
		} else if now.Sub(d.pendingAt) >= locationSettle {
			d.loc, d.pendingSet = n, false
			r := slices.Clone(n)
			slices.Reverse(r)
			add("location", "Now at "+strings.Join(r[:min(2, len(r))], ", ")+".", map[string]any{"location": r})
		}
	} else {
		d.pendingSet = false
	}
	return out
}

func alerting(s pb.VehicleAnnunciator_AnnunciatorState) bool {
	return s >= pb.VehicleAnnunciator_ANNUNCIATOR_STATE_MINOR_FLASHING
}

func names(f *pb.TelemetryStreamResponse) []string {
	var out []string
	for _, n := range f.GetActor().GetState().GetLocation().GetHierarchy() {
		out = append(out, n.GetDisplayName())
	}
	return out
}
