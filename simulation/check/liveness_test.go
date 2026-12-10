package check

import (
	"strings"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/simulation"
)

// a and b live, c crashed; every view starts all Alive.
type fakeCluster struct {
	fakeViews
	crashed map[protocol.NodeID]bool
}

func (f fakeCluster) Nodes() []protocol.NodeID        { return []protocol.NodeID{"a", "b", "c"} }
func (f fakeCluster) Crashed(id protocol.NodeID) bool { return f.crashed[id] }

func newFakeCluster() fakeCluster {
	all := func() []protocol.Member { return []protocol.Member{{ID: "a"}, {ID: "b"}, {ID: "c"}} }
	return fakeCluster{fakeViews{"a": all(), "b": all(), "c": all()}, map[protocol.NodeID]bool{"c": true}}
}

func TestComplete(t *testing.T) {
	f := newFakeCluster()
	f.set("a", protocol.Member{ID: "c", State: protocol.Dead})
	if err := Complete(f); err == nil || !strings.Contains(err.Error(), "b sees crashed c as Alive") {
		t.Fatalf("got %v, want b's view of c flagged", err)
	}
	f.set("b", protocol.Member{ID: "c", State: protocol.Dead})
	if err := Complete(f); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestAgreed(t *testing.T) {
	f := newFakeCluster()
	f.set("b", protocol.Member{ID: "c", State: protocol.Suspect}) // crashed members are L1's concern
	f.set("b", protocol.Member{ID: "a", Incarnation: 2})          // incarnations may differ
	if ignored, err := Agreed(f); ignored != nil || err != nil {
		t.Fatalf("unexpected: %v, %v", ignored, err)
	}
	f.set("a", protocol.Member{ID: "b", State: protocol.Dead})
	if _, err := Agreed(f); err == nil || !strings.Contains(err.Error(), "a sees live b as Dead") {
		t.Fatalf("got %v, want a's view of b flagged", err)
	}
	f.set("b", protocol.Member{ID: "a", State: protocol.Dead}) // now mutual: neither probes the other
	if ignored, err := Agreed(f); err != nil || ignored == nil {
		t.Fatalf("got ignored %v, err %v, want only ignored", ignored, err)
	}
}

func TestQuiet(t *testing.T) {
	deliver := func(sent time.Duration, updates int) simulation.Entry {
		return simulation.Entry{Event: simulation.Event{Kind: simulation.Deliver, Node: "b", From: "a", Sent: sent,
			Msg: protocol.Message{Updates: make([]protocol.Update, updates)}}}
	}
	trace := simulation.Trace{deliver(time.Second, 2), deliver(3*time.Second, 0)}
	if err := Quiet(trace, 2*time.Second); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if err := Quiet(append(trace, deliver(4*time.Second, 1)), 2*time.Second); err == nil {
		t.Fatal("update sent after the deadline, but Quiet passed")
	}
}
