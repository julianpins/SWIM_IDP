package protocol

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// updates waiting for dissemination.
type broadcast struct {
	update        Update
	transmissions int
}

// queues new updates for dissemination.
func (n *Node) enqueue(u Update) {
	for i := range n.gossip {
		if n.gossip[i].update.Member == u.Member {
			n.gossip[i] = broadcast{update: u}
			return
		}
	}
	n.gossip = append(n.gossip, broadcast{update: u})
}

// attaches up to MaxUpdatesPerMessage least-transmitted updates to every Send (JoinAck carries the view instead),
// plus the notices for the receiver.
func (n *Node) piggyback(out []Output) []Output {
	for i := range out {
		if out[i].Kind != Send {
			continue
		}
		if out[i].Msg.Kind != JoinAck && len(n.gossip) > 0 {
			n.attach(&out[i].Msg)
		}
		n.notice(&out[i].Msg, out[i].To)
	}
	return n.finishLeave(out)
}

func (n *Node) attach(msg *Message) {
	slices.SortFunc(n.gossip, func(a, b broadcast) int {
		if c := cmp.Compare(a.transmissions, b.transmissions); c != 0 {
			return c
		}
		return strings.Compare(string(a.update.Member), string(b.update.Member))
	})
	k := min(n.cfg.MaxUpdatesPerMessage, len(n.gossip))
	updates := make([]Update, k) // own copy: messages never alias the buffer
	for j := range k {
		updates[j] = n.gossip[j].update
		n.gossip[j].transmissions++
	}
	msg.Updates = updates
	limit := n.retransmitLimit()
	n.gossip = slices.DeleteFunc(n.gossip, func(b broadcast) bool { return b.transmissions >= limit })
}

// deviations, see the specification. A message to a member we hold as Suspect or Dead tells it so, so it refutes
// or rejoins; a message to a member that has not acked our probe yet introduces us. Adds at most two updates.
// A node still joining sends no notices: its view is gossip it overheard, not a membership it has joined.
func (n *Node) notice(msg *Message, to NodeID) {
	if !n.started {
		return
	}
	m, known := n.members[to]
	if known && (m.State == Suspect || m.State == Dead) {
		addUpdate(msg, Update{Member: to, State: m.State, Incarnation: m.Incarnation})
	}
	if n.unintroduced[to] && !n.leaving {
		addUpdate(msg, Update{Member: n.id, State: Alive, Incarnation: n.members[n.id].Incarnation})
	}
}

func addUpdate(msg *Message, u Update) {
	if !slices.Contains(msg.Updates, u) {
		msg.Updates = append(msg.Updates, u)
	}
}

// ⌈λ·ln(n)⌉ with n = active members including self; at least 1.
func (n *Node) retransmitLimit() int {
	live := 0
	for _, m := range n.members {
		if m.State.active() {
			live++
		}
	}
	limit := int(math.Ceil(float64(n.cfg.RetransmitMultiplier) * math.Log(float64(live))))
	return max(limit, 1)
}

// applies piggybacked updates before message itself is handled.
func (n *Node) receiveUpdates(updates []Update) []Output {
	var out []Output
	for _, u := range updates {
		if u.Member == n.id && u.State == Dead && !n.leaving {
			n.stopped = true
			return append(out, Output{Kind: Rejoin})
		}
		if u.Member == n.id {
			n.refute(u)
			continue
		}
		out = append(out, n.update(u)...)
	}
	return out
}

// Suspect about self at the current incarnation
func (n *Node) refute(u Update) {
	self := n.members[n.id]
	if n.leaving || u.State != Suspect || u.Incarnation < self.Incarnation {
		return // a leaving node's own update is its Left
	}
	self.Incarnation = u.Incarnation + 1
	n.enqueue(Update{Member: n.id, State: Alive, Incarnation: self.Incarnation})
}
