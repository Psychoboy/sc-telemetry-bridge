package events

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"sc-telemetry-bridge/internal/pb"
)

type fb struct{ f *pb.TelemetryStreamResponse }

func frame() fb {
	return fb{&pb.TelemetryStreamResponse{
		Game:  &pb.GameFrame{State: pb.GameState_GAME_STATE_IN_GAME},
		Actor: &pb.ActorFrame{State: &pb.ActorState{PlayerName: "Pilot"}},
	}}
}

func (b fb) at(names ...string) fb {
	l := &pb.ActorLocation{}
	for _, n := range names {
		l.Hierarchy = append(l.Hierarchy, &pb.LocationName{DisplayName: n})
	}
	b.f.Actor.State.Location = l
	return b
}

func (b fb) ship(name string, qt pb.QuantumTravelState) fb {
	b.f.Vehicle = &pb.VehicleFrame{State: &pb.VehicleState{Name: name, QuantumTravel: &pb.VehicleQuantumTravel{
		State: qt, Destination: &pb.LocationName{DisplayName: "ArcCorp"}, EtaSeconds: proto.Float32(20),
	}}}
	return b
}

func (b fb) event(t pb.GameEvent_GameEventType) fb {
	b.f.Events = &pb.EventsFrame{Events: []*pb.GameEvent{{Type: t}}}
	return b
}

func (b fb) crime(n uint32) fb { b.f.Actor.State.CrimeStat = n; return b }

func (b fb) state(s pb.GameState) fb { b.f.Game.State = s; return b }

func TestDetector(t *testing.T) {
	const (
		idle   = pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_IDLE
		travel = pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_TRAVELING
	)
	var d Detector
	t0 := time.Unix(1000, 0)
	steps := []struct {
		after time.Duration
		f     fb
		want  []string
	}{
		{0, frame().at("Stanton", "Hurston", "Lorville"), nil},
		{1, frame().at("Stanton", "Hurston", "Lorville").ship("Aurora", idle), []string{"vehicle_enter:Boarded the Aurora."}},
		{2, frame().at("Stanton", "Hurston").ship("Aurora", travel), []string{"qt_start:Quantum jump to ArcCorp, ETA 20s!"}},
		{10 * time.Second, frame().at("Stanton").ship("Aurora", travel), nil},
		{11 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").ship("Aurora", idle), []string{"qt_arrive:Quantum travel to ArcCorp complete."}},
		{12 * time.Second, frame().at("Stanton", "ArcCorp").ship("Aurora", idle), nil},
		{13 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").ship("Aurora", idle), nil},
		{15 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").ship("Aurora", idle), nil},
		{16 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").ship("Aurora", idle), []string{"location:Now at Area18, ArcCorp."}},
		{17 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").event(pb.GameEvent_GAME_EVENT_TYPE_ACTOR_LEAVE_SEAT), []string{"seat_leave:Pilot left their seat.", "vehicle_exit:Left the Aurora."}},
		{18 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").crime(2), []string{"crimestat:CrimeStat 2!"}},
		{19 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").crime(2).event(pb.GameEvent_GAME_EVENT_TYPE_ACTOR_DOWNED), []string{"downed:Pilot is down!"}},
		{20 * time.Second, frame().at("Stanton", "ArcCorp", "Area18").crime(0), []string{"crimestat:CrimeStat cleared."}},
		{21 * time.Second, frame().state(pb.GameState_GAME_STATE_FRONT_END), []string{"game_state:Back at the main menu."}},
		{22 * time.Second, frame().at("Stanton", "Hurston", "Lorville"), []string{"game_state:Pilot entered the 'verse."}},
	}
	for i, s := range steps {
		var got []string
		for _, e := range d.Feed(s.f.f, t0.Add(s.after)) {
			got = append(got, e.Type+":"+e.Text)
		}
		if !slices.Equal(got, s.want) {
			t.Errorf("step %d: got %q, want %q", i, got, s.want)
		}
	}

	d.Reset()
	if got := d.Feed(frame().at("Stanton").ship("Aurora", travel).f, t0); len(got) != 0 {
		t.Errorf("first frame after reset: %v", got)
	}
}

func TestHub(t *testing.T) {
	h := NewHub()
	h.Publish(Event{Type: "a"})
	backlog, ch, cancel := h.Subscribe(0)
	defer cancel()
	if len(backlog) != 1 || backlog[0].ID != 1 {
		t.Fatalf("backlog %v", backlog)
	}
	h.Publish(Event{Type: "b"})
	if e := <-ch; e.ID != 2 || e.Type != "b" {
		t.Errorf("live %v", e)
	}
	if r := h.Recent(1); len(r) != 1 || r[0].Type != "b" {
		t.Errorf("recent after 1: %v", r)
	}
	for range 40 {
		h.Publish(Event{Type: "flood"})
	}
	n := 0
	for range ch {
		n++
	}
	if n != 32 {
		t.Errorf("slow subscriber got %d before being dropped, want 32", n)
	}
}
