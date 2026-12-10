package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type NodeID string

type Rand interface {
	IntN(n int) int
}

type Config struct {
	ProtocolPeriod       time.Duration
	ProbeTimeout         time.Duration
	SuspicionTimeout     time.Duration
	IndirectProbeCount   int
	RetransmitMultiplier int
	MaxUpdatesPerMessage int
}

type OutputKind uint8

const (
	Send OutputKind = iota
	SetTimer
	Changed
	Rejoin  // this ID was declared Dead and the node stopped; rejoin under a new ID
	Stopped // the node announced its leave and stopped
)

// environment effect.
type Output struct {
	Kind   OutputKind
	To     NodeID
	Msg    Message
	After  time.Duration
	Timer  Timer
	Change Change
}

type Node struct {
	id         NodeID
	cfg        Config
	rng        Rand
	members    map[NodeID]*Member
	probeOrder []NodeID
	next       int
	probe      probe
	probeID    uint64
	relays     map[uint64]relay
	gossip     []broadcast

	started      bool
	stopped      bool
	leaving      bool
	contacts     []NodeID
	joinAttempt  uint64
	unintroduced map[NodeID]bool // members learned after the initial view that have not acked our probe yet
}

func (c Config) Validate() error {
	if c.ProtocolPeriod <= 0 {
		return errors.New("protocol: ProtocolPeriod must be positive")
	}
	if c.ProbeTimeout <= 0 || c.ProbeTimeout >= c.ProtocolPeriod {
		return errors.New("protocol: need 0 < ProbeTimeout < ProtocolPeriod")
	}
	if c.SuspicionTimeout <= 0 {
		return errors.New("protocol: SuspicionTimeout must be positive")
	}
	if c.IndirectProbeCount < 0 {
		return errors.New("protocol: IndirectProbeCount must not be negative")
	}
	if c.RetransmitMultiplier <= 0 {
		return errors.New("protocol: RetransmitMultiplier must be positive")
	}
	if c.MaxUpdatesPerMessage <= 0 {
		return errors.New("protocol: MaxUpdatesPerMessage must be positive")
	}
	return nil
}

// members is the initial view (all Alive, incarnation 0); may include id.
func New(id NodeID, cfg Config, rng Rand, members []NodeID) (*Node, error) {
	if id == "" {
		return nil, errors.New("protocol: empty node ID")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if rng == nil {
		return nil, errors.New("protocol: rng is nil")
	}
	n := &Node{id: id, cfg: cfg, rng: rng, members: map[NodeID]*Member{id: {ID: id}}, relays: map[uint64]relay{},
		unintroduced: map[NodeID]bool{}}
	for _, m := range members {
		if m == "" {
			return nil, errors.New("protocol: empty member ID")
		}
		if _, dup := n.members[m]; dup && m != id {
			return nil, fmt.Errorf("protocol: duplicate member %q", m)
		}
		n.members[m] = &Member{ID: m}
	}
	return n, nil
}

func (n *Node) Members() []Member {
	out := make([]Member, 0, len(n.members))
	for _, m := range n.members {
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Member) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return out
}

// start probing with initial view.
func (n *Node) Start() []Output { return n.piggyback(n.startProbing()) }

// joins through contacts, tried in order until one answers; the node's view must not hold other members.
func (n *Node) Join(contacts []NodeID) []Output { return n.piggyback(n.join(contacts)) }

func (n *Node) Receive(from NodeID, m Message) []Output {
	assert(from != "" && from != n.id, "Receive: invalid sender")
	if n.stopped {
		return nil
	}
	var out []Output
	if m.Kind != JoinAck { // a JoinAck carries a view, not updates
		out = n.receiveUpdates(m.Updates)
	}
	if n.stopped {
		return out
	}
	switch m.Kind {
	case Ping:
		out = append(out, n.onPing(from, m)...)
	case Ack:
		out = append(out, n.onAck(from, m)...)
	case PingReq:
		out = append(out, n.onPingReq(from, m)...)
	case JoinReq:
		out = append(out, n.onJoinReq(from)...)
	case JoinAck:
		out = append(out, n.onJoinAck(m.Updates)...)
	default:
		assert(false, "Receive: unknown message kind")
	}
	return n.piggyback(out)
}

func (n *Node) Fire(t Timer) []Output {
	if n.stopped {
		return nil
	}
	var out []Output
	switch t.Kind {
	case PeriodEnd:
		out = n.onPeriodEnd()
	case ProbeTimeout:
		out = n.onProbeTimeout(t)
	case RelayTimeout:
		out = n.onRelayTimeout(t)
	case SuspicionTimeout:
		out = n.onSuspicionTimeout(t)
	case JoinTimeout:
		out = n.onJoinTimeout(t)
	default:
		assert(false, "Fire: unknown timer kind")
	}
	return n.piggyback(out)
}
