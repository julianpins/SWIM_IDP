package protocol

// applies u and disseminates it if it changed the view.
func (n *Node) update(u Update) []Output {
	out, changed := n.learn(u)
	if changed {
		n.enqueue(u)
	}
	return out
}

// applies u; reports every change and starts a suspicion timer on a new Suspect.
func (n *Node) learn(u Update) ([]Output, bool) {
	_, known := n.members[u.Member]
	previous, changed := n.applyUpdate(u)
	if !changed {
		return nil, false
	}
	if !known && u.State.active() && n.started {
		n.insertProbeTarget(u.Member)
		n.unintroduced[u.Member] = true
	}
	if !u.State.active() {
		delete(n.unintroduced, u.Member)
	}
	out := []Output{{Kind: Changed, Change: Change{Member: u.Member, Known: known,
		From: previous, To: u.State, Incarnation: u.Incarnation}}}
	if u.State != Suspect {
		return out, true
	}
	return append(out, Output{Kind: SetTimer, After: n.cfg.SuspicionTimeout,
		Timer: Timer{Kind: SuspicionTimeout, Member: u.Member, Incarnation: u.Incarnation}}), true
}

// unacked probe (direct and indirect) suspects the target, then the next period starts.
func (n *Node) onPeriodEnd() []Output {
	var out []Output
	if n.probe.id != 0 && !n.probe.acked {
		target := n.members[n.probe.target]
		out = n.update(Update{Member: target.ID, State: Suspect, Incarnation: target.Incarnation})
	}
	return append(out, n.probeNext()...)
}

// still Suspect at the same incarnation: declare Dead. otherwise stale.
func (n *Node) onSuspicionTimeout(t Timer) []Output {
	m := n.members[t.Member]
	if m == nil || m.State != Suspect || m.Incarnation != t.Incarnation {
		return nil
	}
	return n.update(Update{Member: m.ID, State: Dead, Incarnation: m.Incarnation})
}
