package telemetry

import (
	"testing"

	"sc-telemetry-bridge/internal/pb"
)

func withContract(c *pb.ActorContract) *pb.TelemetryStreamResponse {
	return &pb.TelemetryStreamResponse{Actor: &pb.ActorFrame{State: &pb.ActorState{TrackedContract: c}}}
}

func TestKeepContract(t *testing.T) {
	var last *pb.ActorContract
	last = keepContract(withContract(&pb.ActorContract{Revision: 1, Details: &pb.ContractDetails{Title: "Delivery"}}), last)

	f := withContract(&pb.ActorContract{Revision: 1})
	last = keepContract(f, last)
	if got := f.GetActor().GetState().GetTrackedContract().GetDetails().GetTitle(); got != "Delivery" {
		t.Errorf("same revision: title %q", got)
	}

	f = withContract(&pb.ActorContract{Revision: 2})
	last = keepContract(f, last)
	if f.GetActor().GetState().GetTrackedContract().GetDetails() != nil || last != nil {
		t.Error("new revision without details kept the old ones")
	}

	if keepContract(withContract(nil), &pb.ActorContract{Revision: 3}) != nil {
		t.Error("untracked contract kept")
	}
}
