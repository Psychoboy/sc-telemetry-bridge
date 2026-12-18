package server

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"sc-telemetry-bridge/internal/demo"
	"sc-telemetry-bridge/internal/pb"
	"sc-telemetry-bridge/internal/telemetry"
)

func testFrame() *pb.TelemetryStreamResponse {
	return &pb.TelemetryStreamResponse{
		Game: &pb.GameFrame{State: pb.GameState_GAME_STATE_IN_GAME},
		Actor: &pb.ActorFrame{
			Vitals: &pb.ActorVitals{Health: &pb.Gauge{Current: 80, Max: 100}, Oxygen: &pb.Gauge{Current: 0.5, Max: 1}},
			State: &pb.ActorState{
				PlayerName: "Pilot", UecBalance: 15017061, Locomotion: pb.ActorLocomotionState_ACTOR_LOCOMOTION_STATE_ON_FOOT,
				Location: &pb.ActorLocation{
					Hierarchy:    []*pb.LocationName{{DisplayName: "Nyx System"}, {DisplayName: "Nyx"}, {DisplayName: "Levski"}},
					Jurisdiction: &pb.LocationName{DisplayName: "Ungoverned"},
				},
			},
		},
		Vehicle: &pb.VehicleFrame{State: &pb.VehicleState{
			Name: "Cutlass", MasterMode: &pb.VehicleMasterModeState{Mode: pb.VehicleMasterMode_VEHICLE_MASTER_MODE_SCM},
			QuantumTravel: &pb.VehicleQuantumTravel{RemainingDistanceM: proto.Float64(12_345_678_901)},
		}},
	}
}

func TestTemplates(t *testing.T) {
	f := testFrame()
	cases := map[string]string{
		"{actor.state.player_name} has {actor.state.uec_balance|num} aUEC":                     "Pilot has 15,017,061 aUEC",
		"{actor.state.location.hierarchy.*.display_name|reverse|join: / }":                     "Levski / Nyx / Nyx System",
		"{actor.state.location.hierarchy.-1.display_name}":                                     "Levski",
		"HP {actor.vitals.health|pct} O2 {actor.vitals.oxygen|pct}":                            "HP 80% O2 50%",
		"{actor.state.locomotion|pretty} / {vehicle.state.master_mode.mode|pretty}":            "On foot / SCM",
		"{actor.state.crime_stat}|{actor.state.tracked_contract.details.title|or:no contract}": "0|no contract",
		"{vehicle.state.quantum_travel.remaining_distance_m|dist}":                             "12,345,679 km",
		"{actor.state.location.hierarchy|count} levels":                                        "3 levels",
		"{vehicle.state.lights_enabled|onoff}":                                                 "off",
	}
	for in, want := range cases {
		tp, err := parseTemplate(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got := tp.exec(f); got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"{actor.nope}", "{actor.state.player_name|nope}", "{actor.state.location.hierarchy.x}", "{}"} {
		if _, err := parseTemplate(bad); err == nil {
			t.Errorf("%s parsed, want error", bad)
		}
	}
}

func TestBuiltinTexts(t *testing.T) {
	f := testFrame()
	cases := map[string]string{
		"summary":      "Pilot is flying the Cutlass near Levski, Nyx.",
		"jurisdiction": "Ungoverned",
		"health":       "Health 80%, oxygen 50%.",
		"wallet":       "15,017,061 aUEC",
		"crimestat":    "No CrimeStat in Ungoverned.",
		"contract":     "Not tracking a contract.",
		"shipstatus":   "Cutlass: SCM mode, lights off.",
		"perf":         "Performance stats are turned off in the game.",
	}
	for name, want := range cases {
		if got := texts[name](f); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	f.Vehicle = nil
	if got := textSummary(f); got != "Pilot is on foot at Levski, Nyx." {
		t.Errorf("on foot summary = %q", got)
	}
}

func TestValueAndCustomText(t *testing.T) {
	tc, _, h := setup(t, demo.Passphrase)
	waitFor(t, tc, telemetry.StateConnected)
	if code, body := get(h, "/api/value/actor/state/player_name", local, ""); code != 200 || body != "DemoPilot" {
		t.Errorf("value = %d %q", code, body)
	}
	if code, body := get(h, "/api/value/actor/state/location/hierarchy/*/id", local, ""); code != 200 || body != "Stanton\nHurston\nLorville" {
		t.Errorf("list value = %d %q", code, body)
	}
	if code, body := get(h, "/api/value/turret/light_amplification?default=none", local, ""); code != 200 || body != "none" {
		t.Errorf("default = %d %q", code, body)
	}
	if code, body := get(h, "/api/value/actor/bogus", local, ""); code != 404 || !strings.Contains(body, "unknown field") {
		t.Errorf("unknown = %d %q", code, body)
	}
	if code, body := get(h, "/api/text?t=Hi+{actor.state.player_name}", local, ""); code != 200 || body != "Hi DemoPilot" {
		t.Errorf("ad hoc = %d %q", code, body)
	}
	if code, _ := patch(h, `{"texts":{"cash":"{actor.state.uec_balance|nope}"}}`, local); code != 400 {
		t.Errorf("bad template saved: %d", code)
	}
	if code, _ := patch(h, `{"texts":{"cash":"{actor.state.uec_balance|num} aUEC","location":"In {actor.state.location.hierarchy.-1.display_name}"}}`, local); code != 200 {
		t.Fatalf("save texts: %d", code)
	}
	if _, body := get(h, "/api/text/cash", local, ""); body != "125,000 aUEC" {
		t.Errorf("custom = %q", body)
	}
	if _, body := get(h, "/api/text/location", local, ""); body != "In Lorville" {
		t.Errorf("override = %q", body)
	}
	if _, body := get(h, "/api/texts", local, ""); !strings.Contains(body, `{"name":"cash","custom":true,"template":"{actor.state.uec_balance|num} aUEC","text":"125,000 aUEC"}`) {
		t.Errorf("list = %s", body)
	}
}
