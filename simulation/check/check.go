package check

import (
	"fmt"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/simulation"
)

type viewer interface {
	View(id protocol.NodeID) []protocol.Member
	HasLeft(id protocol.NodeID) bool
}

type observed struct{ observer, member protocol.NodeID }

type suspicion struct {
	member      protocol.NodeID
	incarnation uint64
}

// verifies the safety invariants after every step.
type Checker struct {
	suspicionTimeout time.Duration
	views            map[observed]protocol.Member // every node's view according to Changed outputs
	firstSuspected   map[suspicion]time.Duration  // earliest Suspect of member at incarnation, at any node
}

// starts from the current views.
func New(v viewer, nodes []protocol.NodeID, suspicionTimeout time.Duration) *Checker {
	c := &Checker{
		suspicionTimeout: suspicionTimeout,
		views:            make(map[observed]protocol.Member),
		firstSuspected:   make(map[suspicion]time.Duration),
	}
	for _, id := range nodes {
		for _, m := range v.View(id) {
			if m.ID != id {
				c.views[observed{id, m.ID}] = m
			}
		}
	}
	return c
}

// checks the entry of the step just taken.
func (c *Checker) After(v viewer, entry simulation.Entry) error {
	e := entry.Event
	if e.Node == "" {
		return nil
	}
	for _, change := range entry.Changes {
		if err := c.change(v, e.Node, e.At, change); err != nil {
			return fmt.Errorf("%v at %s: %w", e.At, e.Node, err)
		}
	}
	if err := c.compareView(v, e.Node); err != nil {
		return fmt.Errorf("%v at %s: %w", e.At, e.Node, err)
	}
	return nil
}

func (c *Checker) change(v viewer, observer protocol.NodeID, now time.Duration, ch protocol.Change) error {
	key := observed{observer, ch.Member}
	previous, known := c.views[key]
	if ch.Known != known {
		return fmt.Errorf("change about %s says Known=%v, but earlier changes say %v", ch.Member, ch.Known, known)
	}
	if known && ch.From != previous.State {
		return fmt.Errorf("change about %s from %s, but the view had %s", ch.Member, ch.From, previous.State)
	}
	if known && !allowed(previous, ch.To, ch.Incarnation) {
		return fmt.Errorf("illegal transition of %s: %s/%d -> %s/%d",
			ch.Member, previous.State, previous.Incarnation, ch.To, ch.Incarnation)
	}
	own, ok := ownIncarnation(v, ch.Member)
	if !ok {
		return fmt.Errorf("change about %s, which is not a node", ch.Member)
	}
	if ch.Incarnation > own {
		return fmt.Errorf("%s at incarnation %d, but its own incarnation is %d", ch.Member, ch.Incarnation, own)
	}
	if ch.To == protocol.Left && !v.HasLeft(ch.Member) {
		return fmt.Errorf("%s Left, but it never left", ch.Member)
	}
	switch ch.To {
	case protocol.Suspect:
		s := suspicion{ch.Member, ch.Incarnation}
		if _, seen := c.firstSuspected[s]; !seen {
			c.firstSuspected[s] = now
		}
	case protocol.Dead:
		first, seen := c.firstSuspected[suspicion{ch.Member, ch.Incarnation}]
		if !seen {
			return fmt.Errorf("%s Dead at incarnation %d without a suspicion", ch.Member, ch.Incarnation)
		}
		if now-first < c.suspicionTimeout {
			return fmt.Errorf("%s Dead %v after its first suspicion, before the suspicion timeout %v",
				ch.Member, now-first, c.suspicionTimeout)
		}
	}
	c.views[key] = protocol.Member{ID: ch.Member, State: ch.To, Incarnation: ch.Incarnation}
	return nil
}

// the specification's precedence table.
func allowed(previous protocol.Member, to protocol.State, incarnation uint64) bool {
	switch {
	case previous.State == protocol.Left:
		return false
	case previous.State == protocol.Dead:
		return to == protocol.Left
	case to == protocol.Dead || to == protocol.Left:
		return true // at any incarnation
	case to == protocol.Alive:
		return incarnation > previous.Incarnation
	case previous.State == protocol.Alive: // Alive -> Suspect
		return incarnation >= previous.Incarnation
	default: // Suspect -> Suspect
		return incarnation > previous.Incarnation
	}
}

func ownIncarnation(v viewer, id protocol.NodeID) (uint64, bool) {
	for _, m := range v.View(id) {
		if m.ID == id {
			return m.Incarnation, true
		}
	}
	return 0, false
}

// S5: the view matches the Changed outputs (no silent changes).
func (c *Checker) compareView(v viewer, id protocol.NodeID) error {
	for _, m := range v.View(id) {
		if m.ID == id {
			continue
		}
		if want, ok := c.views[observed{id, m.ID}]; !ok || want != m {
			return fmt.Errorf("view has %s %s/%d, but its changes say %+v (known %v)",
				m.ID, m.State, m.Incarnation, want, ok)
		}
	}
	return nil
}
