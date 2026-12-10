package protocol

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func joiner(t *testing.T) *Node {
	t.Helper()
	n, err := New("j", validConfig(), rand.New(rand.NewPCG(1, 0)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestJoinHandshake(t *testing.T) {
	j := joiner(t)
	out := j.Join([]NodeID{"self", "a"})
	if req := sends(out, JoinReq); len(req) != 1 || req[0].To != "self" {
		t.Fatalf("want one JoinReq to self, got %+v", out)
	}

	contact := probeNode(t, 1)
	contact.Start()
	reply := contact.Receive("j", Message{Kind: JoinReq})
	if got := changes(reply); len(got) != 1 || got[0] != (Change{Member: "j", To: Alive}) {
		t.Errorf("contact changes = %+v, want j new and Alive", got)
	}
	acks := sends(reply, JoinAck)
	if len(acks) != 1 || len(acks[0].Msg.Updates) != 5 {
		t.Fatalf("want one JoinAck with the 5-member view, got %+v", reply)
	}

	out = j.Receive("self", acks[0].Msg)
	if got := len(changes(out)); got != 4 {
		t.Errorf("joiner learned %d members, want 4", got)
	}
	if _, id := pingIn(t, out); id == 0 {
		t.Error("joiner did not start probing")
	}
	if p := sends(out, Ping)[0].Msg.Updates; !slices.Equal(p, []Update{{Member: "j", State: Alive}}) {
		t.Errorf("first Ping carries %+v, want only j's introduction, no gossiped view", p)
	}
	if len(j.gossip) != 0 {
		t.Errorf("joiner gossips the view: %+v", j.gossip)
	}
}

func TestJoinRetriesNextContact(t *testing.T) {
	j := joiner(t)
	first := timers(j.Join([]NodeID{"a", "b"}), JoinTimeout)[0]
	retry := j.Fire(first)
	if req := sends(retry, JoinReq); len(req) != 1 || req[0].To != "b" {
		t.Fatalf("want a JoinReq to b, got %+v", retry)
	}
	if out := j.Fire(first); out != nil {
		t.Errorf("stale JoinTimeout produced %+v", out)
	}
}

// a node still joining has only a partial view, so it does not answer.
func TestJoiningNodeIgnoresJoinReq(t *testing.T) {
	j := joiner(t)
	j.Join([]NodeID{"a"})
	if out := j.Receive("k", Message{Kind: JoinReq}); len(sends(out, JoinAck)) != 0 {
		t.Fatalf("joining node answered a JoinReq: %+v", out)
	}
}

// the joiner's Pings carry its Alive until the target acked; the Alive is not gossiped otherwise.
func TestJoinerIntroducesItselfUntilAcked(t *testing.T) {
	j := joiner(t)
	j.Join([]NodeID{"a"})
	view := []Update{{Member: "a"}, {Member: "b"}, {Member: "c"}, {Member: "d"}}
	out := j.Receive("a", Message{Kind: JoinAck, Updates: view})
	self := Update{Member: "j", State: Alive}
	for range 20 { // no Acks: every Ping introduces j
		if !slices.Contains(sends(out, Ping)[0].Msg.Updates, self) {
			t.Fatalf("unacked Ping without j's Alive: %+v", out)
		}
		out = j.Fire(Timer{Kind: PeriodEnd})
	}
	for range 4 {
		target, id := pingIn(t, out)
		j.Receive(target, Message{Kind: Ack, Probe: id})
		out = j.Fire(Timer{Kind: PeriodEnd})
	}
	if len(j.unintroduced) != 0 || slices.Contains(sends(out, Ping)[0].Msg.Updates, self) {
		t.Errorf("still introducing after every member acked: %v", j.unintroduced)
	}
}

// a member learned later is introduced to as well; the initial group is not.
func TestLaterMemberIntroducedTo(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	self := Update{Member: "self", State: Alive}
	reply := func(to NodeID) []Update {
		return sends(n.Receive(to, Message{Kind: Ping, Probe: 1}), Ack)[0].Msg.Updates
	}
	if slices.Contains(reply("a"), self) {
		t.Error("Ack to initial member a introduces self")
	}
	n.update(Update{Member: "d", State: Alive})
	if !slices.Contains(reply("d"), self) {
		t.Error("Ack to later member d does not introduce self")
	}
}

func TestNewMemberJoinsProbeOrder(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	n.update(Update{Member: "d", State: Alive})
	n.update(Update{Member: "e", State: Dead})
	if !slices.Contains(n.probeOrder, "d") || slices.Contains(n.probeOrder, "e") {
		t.Errorf("probe order %v: want d, not Dead e", n.probeOrder)
	}
}

func TestDeadAboutSelfRejoins(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	out := n.Receive("a", Message{Kind: Ping, Probe: 1, Updates: []Update{{Member: "self", State: Dead}}})
	if len(out) != 1 || out[0].Kind != Rejoin {
		t.Fatalf("got %+v, want only Rejoin", out)
	}
	if n.Receive("a", Message{Kind: Ping, Probe: 2}) != nil || n.Fire(Timer{Kind: PeriodEnd}) != nil {
		t.Error("stopped node still produces outputs")
	}
}

func TestReplyToDeadMemberCarriesDead(t *testing.T) {
	n := probeNode(t, 1)
	n.Start()
	n.update(Update{Member: "a", State: Dead})
	ack := sends(n.Receive("a", Message{Kind: Ping, Probe: 7}), Ack)
	if len(ack) != 1 || !slices.Contains(ack[0].Msg.Updates, Update{Member: "a", State: Dead}) {
		t.Fatalf("Ack to Dead a = %+v, want Dead(a) attached", ack)
	}
	if ack := sends(n.Receive("b", Message{Kind: Ping, Probe: 8}), Ack); slices.Contains(ack[0].Msg.Updates, Update{Member: "b", State: Dead}) {
		t.Error("Ack to live b carries Dead(b)")
	}
}

// a joiner's view is overheard gossip: its JoinReqs carry no Dead notice about the contact.
func TestJoiningNodeSendsNoNotices(t *testing.T) {
	j := joiner(t)
	j.Join([]NodeID{"a", "b"})
	j.Receive("c", Message{Kind: Ping, Probe: 1, Updates: []Update{{Member: "b", State: Dead}}})
	req := sends(j.Fire(Timer{Kind: JoinTimeout, Probe: 1}), JoinReq)
	if len(req) != 1 || req[0].To != "b" || slices.Contains(req[0].Msg.Updates, Update{Member: "b", State: Dead}) {
		t.Errorf("JoinReq %+v, want one to b without Dead(b)", req)
	}
}
