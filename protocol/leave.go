package protocol

import "slices"

// announces a voluntary leave: the node keeps running until its Left update used up its retransmissions,
// then stops with a Stopped output. A node that has not started or has no other members stops at once.
func (n *Node) Leave() []Output {
	if n.stopped || n.leaving {
		return nil
	}
	n.leaving = true
	n.enqueue(Update{Member: n.id, State: Left, Incarnation: n.members[n.id].Incarnation})
	return n.finishLeave(nil)
}

func (n *Node) finishLeave(out []Output) []Output {
	if !n.leaving || n.stopped {
		return out
	}
	announcing := slices.ContainsFunc(n.gossip, func(b broadcast) bool { return b.update.Member == n.id })
	if announcing && n.started && n.hasActivePeer() {
		return out
	}
	n.stopped = true
	return append(out, Output{Kind: Stopped})
}

func (n *Node) hasActivePeer() bool {
	for id, m := range n.members {
		if id != n.id && m.State.active() {
			return true
		}
	}
	return false
}
