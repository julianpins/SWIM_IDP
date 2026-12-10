package simulation

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
)

type Config struct {
	Protocol      protocol.Config
	Network       NetworkConfig
	Nodes         []protocol.NodeID
	QueueCapacity int
}

// random streams derived from the seed.
const (
	streamNetwork   = 0
	streamSimulator = 1
	streamNodes     = 2
)

type simNode struct {
	id      protocol.NodeID
	node    *protocol.Node
	crashed bool // crashed, or stopped after Rejoin or Leave
	joiner  bool // boots with Join instead of Start
	left    bool // Leave was called
}

type Simulator struct {
	config   Config
	seed     uint64
	sched    *scheduler
	net      *network
	nodes    []simNode
	index    map[protocol.NodeID]int
	restarts map[protocol.NodeID]int // per base ID
	trace    Trace
}

// every node starts with the full member list at a random offset in [0, ProtocolPeriod).
func New(config Config, seed uint64) (*Simulator, error) {
	sched, err := newScheduler(config.QueueCapacity)
	if err != nil {
		return nil, err
	}
	net, err := newNetwork(config.Network, rand.New(rand.NewPCG(seed, streamNetwork)))
	if err != nil {
		return nil, err
	}
	s := &Simulator{config: config, seed: seed, sched: sched, net: net,
		index: make(map[protocol.NodeID]int), restarts: make(map[protocol.NodeID]int)}

	offsets := rand.New(rand.NewPCG(seed, streamSimulator))
	for i, id := range config.Nodes {
		random := rand.New(rand.NewPCG(seed, streamNodes+uint64(i)))
		node, err := protocol.New(id, config.Protocol, random, config.Nodes)
		if err != nil {
			return nil, err
		}
		s.nodes = append(s.nodes, simNode{id: id, node: node})
		s.index[id] = i

		offset := time.Duration(offsets.Int64N(int64(config.Protocol.ProtocolPeriod)))
		if err := sched.push(Event{At: offset, Kind: Boot, Node: id}); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// adds a fault at virtual time at.
func (s *Simulator) Schedule(at time.Duration, f Fault) error {
	return s.sched.push(Event{At: at, Kind: Inject, Fault: f})
}

// executes the next event; false when the queue is empty.
func (s *Simulator) Step() (bool, error) {
	e, ok := s.sched.pop()
	if !ok {
		return false, nil
	}
	s.trace = append(s.trace, Entry{Event: e})
	if e.Kind == Inject {
		return true, s.applyFault(e.Fault)
	}

	i := s.index[e.Node]
	n := &s.nodes[i]
	if n.crashed {
		return true, nil
	}

	var out []protocol.Output
	switch e.Kind {
	case Deliver:
		if !s.net.reachable(e.From, e.Node) {
			return true, nil // link cut while in flight
		}
		out = n.node.Receive(e.From, e.Msg)
	case Expire:
		out = n.node.Fire(e.Timer)
	case Boot:
		if n.joiner {
			out = n.node.Join(s.contacts())
		} else {
			out = n.node.Start()
		}
	}
	return true, s.apply(i, out)
}

// executes all events up to and including until, then sets now = until.
func (s *Simulator) Run(until time.Duration) error {
	for {
		e, ok := s.sched.peek()
		if !ok || e.At > until {
			break
		}
		if _, err := s.Step(); err != nil {
			return err
		}
	}
	s.sched.advance(until)
	return nil
}

func (s *Simulator) Now() time.Duration { return s.sched.now }

func (s *Simulator) Trace() Trace { return s.trace }

// node IDs in configuration order.
func (s *Simulator) Nodes() []protocol.NodeID {
	ids := make([]protocol.NodeID, len(s.nodes))
	for i, n := range s.nodes {
		ids[i] = n.id
	}
	return ids
}

// a copy of the node's view; nil for an unknown ID.
func (s *Simulator) View(id protocol.NodeID) []protocol.Member {
	i, ok := s.index[id]
	if !ok {
		return nil
	}
	return s.nodes[i].node.Members()
}

// whether the node has crashed or stopped; false for an unknown ID.
func (s *Simulator) Crashed(id protocol.NodeID) bool {
	i, ok := s.index[id]
	return ok && s.nodes[i].crashed
}

// whether Leave was called on the node; false for an unknown ID.
func (s *Simulator) HasLeft(id protocol.NodeID) bool {
	i, ok := s.index[id]
	return ok && s.nodes[i].left
}

// turns a node's outputs into events, in order; changes go to the current trace entry.
func (s *Simulator) apply(i int, out []protocol.Output) error {
	from := s.nodes[i].id
	entry := &s.trace[len(s.trace)-1]
	for _, o := range out {
		var e Event
		switch o.Kind {
		case protocol.Changed:
			entry.Changes = append(entry.Changes, o.Change)
			continue
		case protocol.Send:
			to := o.To
			if o.Msg.Kind == protocol.JoinReq { // contacts are addresses: whatever process runs there answers
				j, _ := s.current(to)
				to = s.nodes[j].id
			}
			for _, delay := range s.net.route(from, to) {
				e := Event{At: s.sched.now + delay, Kind: Deliver, Node: to, From: from, Msg: o.Msg, Sent: s.sched.now}
				if err := s.sched.push(e); err != nil {
					return err
				}
			}
			continue
		case protocol.SetTimer:
			e = Event{At: s.sched.now + o.After, Kind: Expire, Node: from, Timer: o.Timer}
		case protocol.Stopped:
			s.nodes[i].crashed = true
			continue
		case protocol.Rejoin:
			s.nodes[i].crashed = true
			if err := s.spawn(from); err != nil {
				return err
			}
			continue
		}
		if err := s.sched.push(e); err != nil {
			return err
		}
	}
	return nil
}

// starts a new process for id's base ID as <base>#<k>.
func (s *Simulator) spawn(id protocol.NodeID) error {
	base, _, _ := strings.Cut(string(id), "#")
	s.restarts[protocol.NodeID(base)]++
	newID := protocol.NodeID(fmt.Sprintf("%s#%d", base, s.restarts[protocol.NodeID(base)]))
	random := rand.New(rand.NewPCG(s.seed, streamNodes+uint64(len(s.nodes))))
	node, err := protocol.New(newID, s.config.Protocol, random, nil)
	if err != nil {
		return err
	}
	s.index[newID] = len(s.nodes)
	s.nodes = append(s.nodes, simNode{id: newID, node: node, joiner: true})
	return s.sched.push(Event{At: s.sched.now, Kind: Boot, Node: newID})
}

// contacts are addresses: each configured node resolves to its latest process.
func (s *Simulator) contacts() []protocol.NodeID {
	ids := make([]protocol.NodeID, len(s.config.Nodes))
	for i, id := range s.config.Nodes {
		j, _ := s.current(id)
		ids[i] = s.nodes[j].id
	}
	return ids
}

// the latest process of id's base ID: faults address processes, which may have rejoined under a new ID.
func (s *Simulator) current(id protocol.NodeID) (int, bool) {
	base, _, _ := strings.Cut(string(id), "#")
	if k := s.restarts[protocol.NodeID(base)]; k > 0 {
		base = fmt.Sprintf("%s#%d", base, k)
	}
	i, ok := s.index[protocol.NodeID(base)]
	return i, ok
}

func (s *Simulator) applyFault(f Fault) error {
	switch f.Kind {
	case Crash:
		i, ok := s.current(f.Node)
		if !ok {
			return fmt.Errorf("crash: unknown node %q", f.Node)
		}
		s.nodes[i].crashed = true
	case Restart:
		i, ok := s.current(f.Node)
		if !ok {
			return fmt.Errorf("restart: unknown node %q", f.Node)
		}
		s.nodes[i].crashed = true
		return s.spawn(f.Node)
	case Leave:
		i, ok := s.current(f.Node)
		if !ok {
			return fmt.Errorf("leave: unknown node %q", f.Node)
		}
		if s.nodes[i].crashed {
			return nil // a crashed node cannot announce anything
		}
		s.nodes[i].left = true
		return s.apply(i, s.nodes[i].node.Leave())
	case Partition:
		s.net.partition(f.Groups)
	case HealPartition:
		s.net.heal()
	case SetLoss:
		if f.Loss < 0 || f.Loss > 1 {
			return fmt.Errorf("set loss: probability must be in [0, 1], got %v", f.Loss)
		}
		s.net.config.LossProbability = f.Loss
	case SetDuplicate:
		if f.Duplicate < 0 || f.Duplicate > 1 {
			return fmt.Errorf("set duplicate: probability must be in [0, 1], got %v", f.Duplicate)
		}
		s.net.config.DuplicateProbability = f.Duplicate
	default:
		return fmt.Errorf("fault kind %d not implemented", f.Kind)
	}
	return nil
}
