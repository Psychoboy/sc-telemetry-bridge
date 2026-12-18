package server

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"sc-telemetry-bridge/internal/pb"
)

const notInGame = "Not in the 'verse right now."

var texts = map[string]func(*pb.TelemetryStreamResponse) string{
	"summary":      textSummary,
	"location":     textLocation,
	"jurisdiction": textJurisdiction,
	"player":       textPlayer,
	"health":       textHealth,
	"wallet":       textWallet,
	"crimestat":    textCrimeStat,
	"contract":     textContract,
	"ship":         textShip,
	"shipstatus":   textShipStatus,
	"flight":       textFlight,
	"qt":           textQuantum,
	"weapons":      textWeapons,
	"game":         textGame,
	"perf":         textPerf,
}

func inGame(f *pb.TelemetryStreamResponse) bool {
	return f.GetGame().GetState() == pb.GameState_GAME_STATE_IN_GAME
}

func pct(r float64) string { return fmt.Sprintf("%d%%", int(math.Round(r*100))) }

func gaugePct(g *pb.Gauge) string {
	if g.GetMax() == 0 {
		return ""
	}
	return pct(float64(g.GetCurrent() / g.GetMax()))
}

func locationNames(f *pb.TelemetryStreamResponse) []string {
	var names []string
	for _, n := range f.GetActor().GetState().GetLocation().GetHierarchy() {
		names = append(names, n.GetDisplayName())
	}
	slices.Reverse(names)
	return names
}

func textLocation(f *pb.TelemetryStreamResponse) string {
	if !inGame(f) {
		return notInGame
	}
	names := locationNames(f)
	if len(names) == 0 {
		return "Location unknown."
	}
	out := strings.Join(names, ", ")
	if f.GetActor().GetState().GetLocation().GetArmisticeZone() {
		out += " (armistice zone)"
	}
	return out
}

func textJurisdiction(f *pb.TelemetryStreamResponse) string {
	if !inGame(f) {
		return notInGame
	}
	if j := f.GetActor().GetState().GetLocation().GetJurisdiction().GetDisplayName(); j != "" {
		return j
	}
	return "Not in any jurisdiction."
}

func textPlayer(f *pb.TelemetryStreamResponse) string {
	if n := f.GetActor().GetState().GetPlayerName(); n != "" {
		return n
	}
	return "Unknown pilot."
}

func textHealth(f *pb.TelemetryStreamResponse) string {
	v := f.GetActor().GetVitals()
	if v == nil {
		return notInGame
	}
	var parts []string
	for _, g := range []struct {
		name string
		g    *pb.Gauge
	}{{"Health", v.GetHealth()}, {"oxygen", v.GetOxygen()}, {"hunger", v.GetHunger()}, {"thirst", v.GetThirst()}} {
		if p := gaugePct(g.g); p != "" {
			parts = append(parts, g.name+" "+p)
		}
	}
	if t := v.GetBodyTemperature(); t != nil {
		parts = append(parts, fmt.Sprintf("body %.1f°C", t.GetCurrent()))
	}
	out := strings.Join(parts, ", ")
	switch v.GetIntoxicationLevel() {
	case 1:
		out += " (a bit tipsy)"
	case 2:
		out += " (intoxicated)"
	case 3:
		out += " (overdosed!)"
	}
	return out + "."
}

func textWallet(f *pb.TelemetryStreamResponse) string {
	if f.GetActor().GetState() == nil {
		return notInGame
	}
	return thousands(f.GetActor().GetState().GetUecBalance()) + " aUEC"
}

func textCrimeStat(f *pb.TelemetryStreamResponse) string {
	if !inGame(f) {
		return notInGame
	}
	st := f.GetActor().GetState()
	where := ""
	if j := st.GetLocation().GetJurisdiction().GetDisplayName(); j != "" {
		where = " in " + j
	}
	if st.GetCrimeStat() == 0 {
		return "No CrimeStat" + where + "."
	}
	return fmt.Sprintf("CrimeStat %d%s!", st.GetCrimeStat(), where)
}

func textContract(f *pb.TelemetryStreamResponse) string {
	c := f.GetActor().GetState().GetTrackedContract()
	d := c.GetDetails()
	if c == nil || d == nil {
		return "Not tracking a contract."
	}
	out := d.GetTitle()
	if o := d.GetCurrentObjective().GetText(); o != "" {
		out += ": " + o
	}
	var extra []string
	if d.GetObjectivesTotal() > 0 {
		extra = append(extra, fmt.Sprintf("%d/%d done", d.GetObjectivesCompleted(), d.GetObjectivesTotal()))
	}
	if d.EndsAtUnixMs != nil {
		if left := time.Until(time.UnixMilli(d.GetEndsAtUnixMs())); left > 0 {
			extra = append(extra, duration(float32(left.Seconds()))+" left")
		}
	}
	if len(extra) > 0 {
		out += " (" + strings.Join(extra, ", ") + ")"
	}
	return out
}

func textShip(f *pb.TelemetryStreamResponse) string {
	v := f.GetVehicle().GetState()
	if v == nil {
		return "Not flying anything right now."
	}
	return v.GetName()
}

func deployment(s pb.VehicleComponentDeploymentState) string {
	switch s {
	case pb.VehicleComponentDeploymentState_VEHICLE_COMPONENT_DEPLOYMENT_STATE_DEPLOYED:
		return "down"
	case pb.VehicleComponentDeploymentState_VEHICLE_COMPONENT_DEPLOYMENT_STATE_RETRACTED:
		return "up"
	case pb.VehicleComponentDeploymentState_VEHICLE_COMPONENT_DEPLOYMENT_STATE_DEPLOYING:
		return "deploying"
	case pb.VehicleComponentDeploymentState_VEHICLE_COMPONENT_DEPLOYMENT_STATE_RETRACTING:
		return "retracting"
	}
	return ""
}

func textShipStatus(f *pb.TelemetryStreamResponse) string {
	v := f.GetVehicle().GetState()
	if v == nil {
		return "Not flying anything right now."
	}
	var parts []string
	if m := v.GetMasterMode(); m != nil {
		parts = append(parts, map[pb.VehicleMasterMode]string{
			pb.VehicleMasterMode_VEHICLE_MASTER_MODE_NAVIGATION: "NAV mode",
			pb.VehicleMasterMode_VEHICLE_MASTER_MODE_SCM:        "SCM mode",
			pb.VehicleMasterMode_VEHICLE_MASTER_MODE_STEALTH:    "stealth mode",
		}[m.GetMode()])
	}
	st := v.GetFlight().GetState()
	if st.GetIsLanded() {
		parts = append(parts, "landed")
	}
	if g := deployment(st.GetGear()); g != "" {
		parts = append(parts, "gear "+g)
	}
	parts = append(parts, "lights "+map[bool]string{true: "on", false: "off"}[v.GetLightsEnabled()])
	if v.Health != nil {
		parts = append(parts, "hull "+pct(float64(v.GetHealth())))
	}
	if v.GetShields() != nil {
		parts = append(parts, "shields "+pct(float64(v.GetShields().GetLevel())))
	}
	if in := v.GetFlight().GetInstruments(); in != nil {
		parts = append(parts, "hydrogen "+pct(float64(in.GetHydrogenFuel())))
		if in.QuantumFuel != nil {
			parts = append(parts, "quantum fuel "+pct(float64(in.GetQuantumFuel())))
		}
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return v.GetName() + ": " + strings.Join(parts, ", ") + "."
}

func textFlight(f *pb.TelemetryStreamResponse) string {
	v := f.GetVehicle().GetState()
	if v == nil {
		return "Not flying anything right now."
	}
	if v.GetFlight().GetState().GetIsLanded() {
		return "Landed in the " + v.GetName() + "."
	}
	in := v.GetFlight().GetInstruments()
	out := fmt.Sprintf("%s m/s", thousands(int64(math.Round(float64(in.GetSpeed())))))
	if in.Altitude != nil {
		out += ", " + distance(float64(in.GetAltitude())) + " altitude"
	}
	out += fmt.Sprintf(", heading %d°", int(math.Round(float64(in.GetHeading())))%360)
	if g := in.GetGMeter(); g != nil {
		out += fmt.Sprintf(", %.1f G (peak %.1f)", g.GetCurrent(), g.GetMax())
	}
	if in.GetBoost().GetEngaged() {
		out += ", boosting"
	}
	return out + "."
}

func textQuantum(f *pb.TelemetryStreamResponse) string {
	qt := f.GetVehicle().GetState().GetQuantumTravel()
	switch qt.GetState() {
	case pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_TRAVELING:
		out := "Quantum traveling"
		if d := qt.GetDestination().GetDisplayName(); d != "" {
			out += " to " + d
		}
		if qt.RemainingDistanceM != nil {
			out += ", " + distance(qt.GetRemainingDistanceM()) + " to go"
		}
		if qt.EtaSeconds != nil {
			out += fmt.Sprintf(", arriving in %s", duration(qt.GetEtaSeconds()))
		}
		return out + "."
	case pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_ALIGNING:
		if d := qt.GetDestination().GetDisplayName(); d != "" {
			return "Spooling quantum drive for " + d + "."
		}
		return "Spooling quantum drive."
	default:
		return "Not in quantum travel."
	}
}

func textWeapons(f *pb.TelemetryStreamResponse) string {
	w := f.GetWeapons()
	if w == nil {
		return "No weapons in hand right now."
	}
	ready := 0
	for _, x := range w.GetWeapons() {
		if x.GetReadyToFire() {
			ready++
		}
	}
	out := fmt.Sprintf("%d of %d weapons ready", ready, len(w.GetWeapons()))
	if n := w.GetPresetName(); n != "" {
		out = n + ": " + out
	}
	for _, c := range w.GetCountermeasures() {
		switch c.GetType() {
		case pb.Countermeasures_COUNTERMEASURE_TYPE_DECOY:
			out += fmt.Sprintf(", %d flares", c.GetAmount())
		case pb.Countermeasures_COUNTERMEASURE_TYPE_NOISE:
			out += fmt.Sprintf(", %d chaff", c.GetAmount())
		}
	}
	return out + "."
}

func textGame(f *pb.TelemetryStreamResponse) string {
	g := f.GetGame()
	var out string
	switch g.GetState() {
	case pb.GameState_GAME_STATE_IN_GAME:
		out = "In the 'verse"
	case pb.GameState_GAME_STATE_LOADING:
		out = "Loading"
	default:
		return "At the main menu."
	}
	if s := g.GetDebug().GetShardName(); s != "" {
		out += " on " + s
	}
	if m := g.GetGameMode(); m != "" && m != "SC_Default" {
		out += " (" + m + ")"
	}
	if g.GetMenuOpen() {
		out += ", in the menu"
	}
	return out + "."
}

func textPerf(f *pb.TelemetryStreamResponse) string {
	d := f.GetGame().GetDebug()
	if d == nil {
		return "Performance stats are turned off in the game."
	}
	out := fmt.Sprintf("%d fps", int(math.Round(float64(d.GetFps()))))
	if n := d.GetNetwork(); n != nil {
		out += fmt.Sprintf(", %d ms ping", int(math.Round(float64(n.GetPingMs()))))
	}
	if s := d.GetServer(); s != nil {
		out += fmt.Sprintf(", server %d fps", int(math.Round(float64(s.GetFps()))))
	}
	return out + "."
}

func textSummary(f *pb.TelemetryStreamResponse) string {
	if !inGame(f) {
		return textGame(f)
	}
	who := cmp.Or(f.GetActor().GetState().GetPlayerName(), "The pilot")
	where := ""
	if n := locationNames(f); len(n) > 0 {
		where = strings.Join(n[:min(2, len(n))], ", ")
	}
	v := f.GetVehicle().GetState()
	qt := v.GetQuantumTravel()
	switch {
	case qt.GetState() == pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_TRAVELING:
		out := who + " is quantum traveling"
		if d := qt.GetDestination().GetDisplayName(); d != "" {
			out += " to " + d
		}
		return out + " in the " + v.GetName() + "."
	case v != nil && v.GetFlight().GetState().GetIsLanded():
		return who + " is sitting in the " + v.GetName() + suffix(" at ", where) + "."
	case v != nil:
		return who + " is flying the " + v.GetName() + suffix(" near ", where) + "."
	}
	how := "on foot"
	switch f.GetActor().GetState().GetLocomotion() {
	case pb.ActorLocomotionState_ACTOR_LOCOMOTION_STATE_EVA:
		how = "floating in space"
	case pb.ActorLocomotionState_ACTOR_LOCOMOTION_STATE_SEATED:
		how = "sitting down"
	}
	return who + " is " + how + suffix(" at ", where) + "."
}

func suffix(sep, s string) string {
	if s == "" {
		return ""
	}
	return sep + s
}

func duration(sec float32) string {
	s := int(math.Round(float64(sec)))
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	default:
		return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
	}
}
