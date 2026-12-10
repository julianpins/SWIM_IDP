package protocol

import (
	"slices"
	"testing"
)

func stopped(out []Output) bool {
	return slices.ContainsFunc(out, func(o Output) bool { return o.Kind == Stopped })
}

// the leaver keeps probing, every message carries its Left, and it stops once the Left used up its retransmissions.
func TestLeaveAnnouncesThenStops(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	if out := n.Leave(); stopped(out) {
		t.Fatal("stopped before announcing")
	}
	left := Update{Member: "self", State: Left}
	for i := range n.retransmitLimit() {
		out := n.Fire(Timer{Kind: PeriodEnd})
		if !slices.Contains(sends(out, Ping)[0].Msg.Updates, left) {
			t.Fatalf("Ping %d without Left: %+v", i, out)
		}
		if last := i == n.retransmitLimit()-1; stopped(out) != last {
			t.Fatalf("Ping %d: stopped %v, want %v", i, stopped(out), last)
		}
	}
	if out := n.Fire(Timer{Kind: PeriodEnd}); out != nil {
		t.Errorf("stopped node produced %+v", out)
	}
}

func TestLeaveWithoutPeersStopsAtOnce(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	for _, id := range []NodeID{"a", "b", "c"} {
		n.update(Update{Member: id, State: Dead})
	}
	if !stopped(n.Leave()) {
		t.Error("leave without peers did not stop")
	}
	if !stopped(joiner(t).Leave()) {
		t.Error("leave before joining did not stop")
	}
}

// a leaving node neither refutes nor rejoins: either would replace or abandon its Left.
func TestLeavingNodeIgnoresSuspectAndDeadAboutSelf(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	n.Leave()
	out := n.Receive("a", Message{Kind: Ping, Probe: 1, Updates: []Update{{Member: "self", State: Suspect}, {Member: "self", State: Dead}}})
	if n.members["self"].Incarnation != 0 || slices.ContainsFunc(out, func(o Output) bool { return o.Kind == Rejoin }) {
		t.Fatalf("leaving node refuted or rejoined: %+v", out)
	}
	if ack := sends(out, Ack); len(ack) != 1 || !slices.Contains(ack[0].Msg.Updates, Update{Member: "self", State: Left}) {
		t.Errorf("Ack %+v, want Left(self)", ack)
	}
}

// a member that left is no longer probed or used as an intermediary, and gets no notices.
func TestLeftMemberLeavesProbeOrder(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	n.update(Update{Member: "a", State: Left})
	for range 10 {
		if target, _ := pingIn(t, n.Fire(Timer{Kind: PeriodEnd})); target == "a" {
			t.Fatal("probed a member that left")
		}
	}
	if slices.Contains(n.pickIntermediaries("b", 3), "a") {
		t.Error("member that left picked as intermediary")
	}
	ack := sends(n.Receive("a", Message{Kind: Ping, Probe: 1}), Ack)[0].Msg.Updates
	if slices.ContainsFunc(ack, func(u Update) bool { return u.Member == "a" && u.State != Left }) {
		t.Errorf("Ack to a member that left carries %+v", ack)
	}
}
