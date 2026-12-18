// Package demo is a fake Star Citizen telemetry service for trying the bridge without the game.
package demo

import (
	"context"
	"math"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"sc-telemetry-bridge/internal/pb"
)

const Passphrase = "demo"

var actions = []*pb.TriggerableAction{
	{ActionName: "v_toggle_landing_system", Category: "spaceship_general"},
	{ActionName: "v_invoke_ping", Category: "spaceship_radar", Holdable: true},
	{ActionName: "v_ifcs_reset_gmeter_max", Category: "spaceship_movement"},
	{ActionName: "v_master_mode_set_scm", Category: "spaceship_general"},
	{ActionName: "v_master_mode_set_nav", Category: "spaceship_movement"},
	{ActionName: "v_lights", Category: "lights_controller"},
	{ActionName: "v_self_destruct", Category: "spaceship_general"},
	{ActionName: "toggleEquipHelmet", Category: "player"},
	{ActionName: "emote_wave", Category: "player_emotes"},
}

type game struct {
	pb.UnimplementedGameTelemetryServiceServer
	start time.Time

	mu       sync.Mutex
	gearDown bool
	mode     pb.VehicleMasterMode
	last     map[string]time.Time
}

// Start serves the fake game on a free local port until ctx ends and returns its address.
func Start(ctx context.Context) (string, error) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	gs := grpc.NewServer(grpc.UnaryInterceptor(unaryAuth), grpc.StreamInterceptor(streamAuth))
	pb.RegisterGameTelemetryServiceServer(gs, &game{
		start:    time.Now(),
		gearDown: true,
		mode:     pb.VehicleMasterMode_VEHICLE_MASTER_MODE_NAVIGATION,
		last:     map[string]time.Time{},
	})
	go gs.Serve(lis)
	go func() { <-ctx.Done(); gs.Stop() }()
	return lis.Addr().String(), nil
}

func authorized(ctx context.Context) error {
	md, _ := metadata.FromIncomingContext(ctx)
	if a := md.Get("authorization"); len(a) != 1 || a[0] != "Bearer "+Passphrase {
		return status.Error(codes.Unauthenticated, "wrong passphrase")
	}
	return nil
}

func unaryAuth(ctx context.Context, req any, _ *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
	if err := authorized(ctx); err != nil {
		return nil, err
	}
	return h(ctx, req)
}

func streamAuth(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, h grpc.StreamHandler) error {
	if err := authorized(ss.Context()); err != nil {
		return err
	}
	return h(srv, ss)
}

func (g *game) ListTriggerableActions(context.Context, *pb.ListTriggerableActionsRequest) (*pb.ListTriggerableActionsResponse, error) {
	return &pb.ListTriggerableActionsResponse{Actions: actions}, nil
}

func (g *game) TriggerGameAction(_ context.Context, req *pb.TriggerGameActionRequest) (*pb.TriggerGameActionResponse, error) {
	var action *pb.TriggerableAction
	for _, a := range actions {
		if a.ActionName == req.ActionName {
			action = a
		}
	}
	switch {
	case action == nil:
		return result(pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_UNKNOWN_ACTION), nil
	case req.GetHoldMs() > 0 && !action.Holdable:
		return result(pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_HOLD_NOT_ALLOWED), nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Since(g.last[req.ActionName]) < time.Second {
		return result(pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_RATE_LIMITED), nil
	}
	g.last[req.ActionName] = time.Now()
	switch req.ActionName {
	case "v_toggle_landing_system":
		g.gearDown = !g.gearDown
	case "v_master_mode_set_scm":
		g.mode = pb.VehicleMasterMode_VEHICLE_MASTER_MODE_SCM
	case "v_master_mode_set_nav":
		g.mode = pb.VehicleMasterMode_VEHICLE_MASTER_MODE_NAVIGATION
	}
	return result(pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_OK), nil
}

func result(s pb.TriggerGameActionStatus) *pb.TriggerGameActionResponse {
	return &pb.TriggerGameActionResponse{Status: s}
}

func (g *game) TelemetryStream(_ *pb.TelemetryStreamRequest, stream grpc.ServerStreamingServer[pb.TelemetryStreamResponse]) error {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	prev := -1
	for seq := uint64(1); ; seq++ {
		f, phase := g.frame(seq)
		if prev >= 0 && prev < 50 && phase >= 50 {
			f.Events = &pb.EventsFrame{Events: []*pb.GameEvent{{Type: pb.GameEvent_GAME_EVENT_TYPE_ACTOR_LEAVE_SEAT}}}
		}
		if prev >= 0 && prev < 58 && phase >= 58 {
			f.Events = &pb.EventsFrame{Events: []*pb.GameEvent{{Type: pb.GameEvent_GAME_EVENT_TYPE_ACTOR_ENTER_SEAT}}}
		}
		prev = phase
		if err := stream.Send(f); err != nil {
			return err
		}
		select {
		case <-stream.Context().Done():
			return nil
		case <-tick.C:
		}
	}
}

func loc(names ...string) *pb.ActorLocation {
	l := &pb.ActorLocation{ArmisticeZone: true}
	for _, n := range names {
		l.Hierarchy = append(l.Hierarchy, &pb.LocationName{Id: n, DisplayName: n})
	}
	return l
}

// frame plays a 60 second loop: parked at Lorville, quantum travel to ArcCorp, parked at Area18,
// a walk outside the ship (50-58s), back in.
func (g *game) frame(seq uint64) (*pb.TelemetryStreamResponse, int) {
	t := math.Mod(time.Since(g.start).Seconds(), 60)
	phase := int(t)

	qt := &pb.VehicleQuantumTravel{State: pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_IDLE}
	location := loc("Stanton", "Hurston", "Lorville")
	arcCorp := &pb.LocationName{Id: "ArcCorp", DisplayName: "ArcCorp"}
	switch {
	case phase >= 20 && phase < 25:
		qt = &pb.VehicleQuantumTravel{State: pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_ALIGNING, Destination: arcCorp, SpoolRatio: float32(phase-20) / 5}
		location = loc("Stanton", "Hurston")
	case phase >= 25 && phase < 45:
		qt = &pb.VehicleQuantumTravel{State: pb.QuantumTravelState_QUANTUM_TRAVEL_STATE_TRAVELING, Destination: arcCorp, EtaSeconds: proto.Float32(float32(45 - t))}
		location = loc("Stanton")
	case phase >= 45:
		location = loc("Stanton", "ArcCorp", "Area18")
	}

	g.mu.Lock()
	gear := pb.VehicleComponentDeploymentState_VEHICLE_COMPONENT_DEPLOYMENT_STATE_RETRACTED
	if g.gearDown {
		gear = pb.VehicleComponentDeploymentState_VEHICLE_COMPONENT_DEPLOYMENT_STATE_DEPLOYED
	}
	mode := g.mode
	g.mu.Unlock()

	f := &pb.TelemetryStreamResponse{
		Header: &pb.FrameHeader{Sequence: seq, GameTimeUnixMs: time.Now().UnixMilli()},
		Game:   &pb.GameFrame{State: pb.GameState_GAME_STATE_IN_GAME, GameMode: "SC_Default"},
		Actor: &pb.ActorFrame{
			Vitals: &pb.ActorVitals{Health: &pb.Gauge{Current: 100, Max: 100}, Oxygen: &pb.Gauge{Current: 100, Max: 100}},
			State: &pb.ActorState{
				Locomotion: pb.ActorLocomotionState_ACTOR_LOCOMOTION_STATE_SEATED,
				CrewRole:   pb.ActorCrewRole_ACTOR_CREW_ROLE_PILOT,
				UecBalance: 125000,
				Location:   location,
				PlayerName: "DemoPilot",
			},
		},
		Vehicle: &pb.VehicleFrame{State: &pb.VehicleState{
			Name:          "RSI Aurora Mk I MR",
			ClassName:     "RSI_Aurora_MR",
			Manufacturer:  "Roberts Space Industries",
			Type:          pb.VehicleType_VEHICLE_TYPE_SPACESHIP,
			Flight:        &pb.VehicleFlight{State: &pb.VehicleFlightState{IsLanded: phase < 20 || phase >= 45, Gear: &gear}},
			Shields:       &pb.VehicleShields{Level: 1},
			MasterMode:    &pb.VehicleMasterModeState{Mode: mode},
			QuantumTravel: qt,
		}},
	}
	if phase >= 50 && phase < 58 {
		f.Vehicle = nil
		f.Actor.State.Locomotion = pb.ActorLocomotionState_ACTOR_LOCOMOTION_STATE_ON_FOOT
		f.Actor.State.CrewRole = pb.ActorCrewRole_ACTOR_CREW_ROLE_UNSPECIFIED
	}
	return f, phase
}
