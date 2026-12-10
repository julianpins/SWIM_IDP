package check

import (
	"strings"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/simulation"
)

const checkTimeout = 5 * time.Second

// views of a and b, each starting with both Alive at incarnation 0.
type fakeViews map[protocol.NodeID][]protocol.Member

func (f fakeViews) View(id protocol.NodeID) []protocol.Member { return f[id] }
func (f fakeViews) HasLeft(id protocol.NodeID) bool           { return false }

// b called Leave.
type leftViews struct{ fakeViews }

func (leftViews) HasLeft(id protocol.NodeID) bool { return id == "b" }

func newFakeViews() fakeViews {
	both := func() []protocol.Member { return []protocol.Member{{ID: "a"}, {ID: "b"}} }
	return fakeViews{"a": both(), "b": both()}
}

// sets id's entry for member in its view.
func (f fakeViews) set(id protocol.NodeID, m protocol.Member) {
	for i := range f[id] {
		if f[id][i].ID == m.ID {
			f[id][i] = m
		}
	}
}

type step struct {
	at     time.Duration
	change protocol.Change // a's view of b
}

func TestCheckerChanges(t *testing.T) {
	alive := func(inc uint64) protocol.Change {
		return protocol.Change{Member: "b", Known: true, To: protocol.Alive, Incarnation: inc}
	}
	change := func(from, to protocol.State, inc uint64) protocol.Change {
		return protocol.Change{Member: "b", Known: true, From: from, To: to, Incarnation: inc}
	}
	cases := []struct {
		name  string
		ownB  uint64 // b's own incarnation
		steps []step
		want  string // error substring; empty: no violation
	}{
		{"suspect then dead after timeout", 0, []step{
			{time.Second, change(protocol.Alive, protocol.Suspect, 0)},
			{time.Second + checkTimeout, change(protocol.Suspect, protocol.Dead, 0)}}, ""},
		{"refutation", 1, []step{
			{time.Second, change(protocol.Alive, protocol.Suspect, 0)},
			{2 * time.Second, change(protocol.Suspect, protocol.Alive, 1)}}, ""},
		{"dead without suspicion", 0, []step{
			{time.Second, change(protocol.Alive, protocol.Dead, 0)}}, "without a suspicion"},
		{"dead before timeout", 0, []step{
			{time.Second, change(protocol.Alive, protocol.Suspect, 0)},
			{2 * time.Second, change(protocol.Suspect, protocol.Dead, 0)}}, "before the suspicion timeout"},
		{"dead is final", 1, []step{
			{time.Second, change(protocol.Alive, protocol.Suspect, 0)},
			{time.Second + checkTimeout, change(protocol.Suspect, protocol.Dead, 0)},
			{10 * time.Second, change(protocol.Dead, protocol.Alive, 1)}}, "illegal transition"},
		{"alive needs higher incarnation", 0, []step{
			{time.Second, change(protocol.Alive, protocol.Suspect, 0)},
			{2 * time.Second, change(protocol.Suspect, protocol.Alive, 0)}}, "illegal transition"},
		{"incarnation above the member's own", 0, []step{
			{time.Second, alive(1)}}, "own incarnation is 0"},
		{"wrong from state", 0, []step{
			{time.Second, change(protocol.Suspect, protocol.Dead, 0)}}, "but the view had Alive"},
		{"left without leaving", 0, []step{
			{time.Second, change(protocol.Alive, protocol.Left, 0)}}, "never left"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			views := newFakeViews()
			views.set("b", protocol.Member{ID: "b", Incarnation: tc.ownB})
			c := New(views, []protocol.NodeID{"a", "b"}, checkTimeout)
			var err error
			for _, s := range tc.steps {
				views.set("a", protocol.Member{ID: "b", State: s.change.To, Incarnation: s.change.Incarnation})
				entry := simulation.Entry{Event: simulation.Event{At: s.at, Kind: simulation.Expire, Node: "a"}, Changes: []protocol.Change{s.change}}
				if err = c.After(views, entry); err != nil {
					break
				}
			}
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected violation: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want violation containing %q", err, tc.want)
			}
		})
	}
}

func TestCheckerSilentChange(t *testing.T) {
	views := newFakeViews()
	c := New(views, []protocol.NodeID{"a", "b"}, checkTimeout)
	views.set("a", protocol.Member{ID: "b", State: protocol.Suspect})
	err := c.After(views, simulation.Entry{Event: simulation.Event{At: time.Second, Kind: simulation.Expire, Node: "a"}})
	if err == nil || !strings.Contains(err.Error(), "but its changes say") {
		t.Fatalf("got %v, want silent change detected", err)
	}
}

// Left needs no suspicion and overrides Dead; nothing overrides Left.
func TestCheckerLeft(t *testing.T) {
	change := func(from, to protocol.State) protocol.Change {
		return protocol.Change{Member: "b", Known: true, From: from, To: to}
	}
	steps := []struct {
		change protocol.Change
		want   string
	}{
		{change(protocol.Alive, protocol.Suspect), ""},
		{change(protocol.Suspect, protocol.Dead), ""},
		{change(protocol.Dead, protocol.Left), ""},
		{change(protocol.Left, protocol.Dead), "illegal transition"},
	}
	views := leftViews{newFakeViews()}
	c := New(views, []protocol.NodeID{"a", "b"}, checkTimeout)
	for i, s := range steps {
		views.set("a", protocol.Member{ID: "b", State: s.change.To})
		entry := simulation.Entry{Event: simulation.Event{At: time.Duration(i) * checkTimeout, Kind: simulation.Expire, Node: "a"},
			Changes: []protocol.Change{s.change}}
		err := c.After(views, entry)
		if (s.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), s.want)) {
			t.Fatalf("step %d %s -> %s: got %v, want %q", i, s.change.From, s.change.To, err, s.want)
		}
	}
}
