package protocol

import "slices"

func (n *Node) join(contacts []NodeID) []Output {
	assert(!n.started && n.contacts == nil, "Join: already started or joining")
	assert(len(n.members) == 1, "Join: view must hold only self")
	n.contacts = slices.DeleteFunc(slices.Clone(contacts), func(id NodeID) bool { return id == n.id })
	assert(len(n.contacts) > 0, "Join: no contacts")
	return n.requestJoin()
}

// next contact in turn, retried after one protocol period.
func (n *Node) requestJoin() []Output {
	contact := n.contacts[n.joinAttempt%uint64(len(n.contacts))]
	n.joinAttempt++
	return []Output{
		{Kind: Send, To: contact, Msg: Message{Kind: JoinReq}},
		{Kind: SetTimer, After: n.cfg.ProtocolPeriod, Timer: Timer{Kind: JoinTimeout, Probe: n.joinAttempt}},
	}
}

func (n *Node) onJoinTimeout(t Timer) []Output {
	if n.started || t.Probe != n.joinAttempt {
		return nil
	}
	return n.requestJoin()
}

// announces the joiner and sends it the full view; a node still joining has no view to give.
func (n *Node) onJoinReq(from NodeID) []Output {
	if !n.started {
		return nil
	}
	out := n.update(Update{Member: from, State: Alive})
	view := make([]Update, 0, len(n.members))
	for _, m := range n.Members() {
		view = append(view, Update{Member: m.ID, State: m.State, Incarnation: m.Incarnation})
	}
	return append(out, Output{Kind: Send, To: from, Msg: Message{Kind: JoinAck, Updates: view}})
}

// learns the view without gossiping it (it is no news to the group) and introduces itself to every member.
func (n *Node) onJoinAck(view []Update) []Output {
	if n.started || n.contacts == nil {
		return nil
	}
	var out []Output
	for _, u := range view {
		if u.Member != n.id {
			learned, _ := n.learn(u)
			out = append(out, learned...)
		}
	}
	for id, m := range n.members {
		if id != n.id && m.State.active() {
			n.unintroduced[id] = true
		}
	}
	return append(out, n.startProbing()...)
}
