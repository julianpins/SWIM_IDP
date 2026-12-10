package check

import (
	"fmt"
	"math"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/simulation"
)

// read-only access to the cluster; *simulation.Simulator implements it.
type cluster interface {
	viewer
	Nodes() []protocol.NodeID
	Crashed(id protocol.NodeID) bool
}

// Bound is B: how long after the stable phase starts L1-L3 must hold. A falsely declared node rejoins within B.
//
//	(2n-1)·T + T + SuspicionTimeout  a member is probed, suspected and declared Dead (round-robin bound, Section 4.3)
//	+ (2n-1)·T                       a falsely declared node probes a node holding its Dead and gets the notice
//	+ (n-1)·T                        rejoin: one join attempt per contact
//	+ (2n-1)·T                       the joiner probes every member, which introduces it
//	+ ⌈λ·ln n⌉·T + T                 the last updates use up their retransmissions; latency slack
//
// Assumes, from the stable phase on: no faults, loss 0, 2·LatencyMax < ProbeTimeout and n <= MaxUpdatesPerMessage.
func Bound(config protocol.Config, n int) time.Duration {
	period := config.ProtocolPeriod
	round := time.Duration(2*n-1) * period
	detect := round + period + config.SuspicionTimeout
	rejoin := round + time.Duration(n-1)*period + round
	gossip := time.Duration(math.Ceil(float64(config.RetransmitMultiplier)*math.Log(float64(n)))) * period
	return detect + rejoin + gossip + period
}

// L1: every live node sees every crashed or stopped node it knows as Dead or Left.
func Complete(c cluster) error {
	for _, observer := range liveNodes(c) {
		for _, m := range c.View(observer) {
			if c.Crashed(m.ID) && m.State != protocol.Dead && m.State != protocol.Left {
				return fmt.Errorf("L1: %s sees stopped %s as %s", observer, m.ID, m.State)
			}
		}
	}
	return nil
}

// L2: every live node knows every live node as Alive, at any incarnation.
// A pair where neither side sees the other as Alive never exchanges a message: a known baseline limitation, returned as ignored.
func Agreed(c cluster) (ignored, err error) {
	live := liveNodes(c)
	for _, observer := range live {
		for _, id := range live {
			if id == observer {
				continue
			}
			state, known := stateOf(c, observer, id)
			if known && state == protocol.Alive {
				continue
			}
			failure := fmt.Errorf("L2: %s sees live %s as %s", observer, id, describe(state, known))
			if back, backKnown := stateOf(c, id, observer); backKnown && back == protocol.Alive {
				return ignored, failure
			}
			if ignored == nil {
				ignored = failure
			}
		}
	}
	return ignored, nil
}

func stateOf(v viewer, observer, id protocol.NodeID) (protocol.State, bool) {
	for _, m := range v.View(observer) {
		if m.ID == id {
			return m.State, true
		}
	}
	return 0, false
}

func describe(state protocol.State, known bool) string {
	if !known {
		return "unknown"
	}
	return state.String()
}

// L3: no message sent at or after from carries updates.
func Quiet(trace simulation.Trace, from time.Duration) error {
	for _, entry := range trace {
		e := entry.Event
		if e.Kind == simulation.Deliver && e.Sent >= from && len(e.Msg.Updates) > 0 {
			return fmt.Errorf("L3: %s sent %d updates to %s at %v", e.From, len(e.Msg.Updates), e.Node, e.Sent)
		}
	}
	return nil
}

func liveNodes(c cluster) []protocol.NodeID {
	var live []protocol.NodeID
	for _, id := range c.Nodes() {
		if !c.Crashed(id) {
			live = append(live, id)
		}
	}
	return live
}
