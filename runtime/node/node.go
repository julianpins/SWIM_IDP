// Package node runs one SWIM member on a real network: it feeds the protocol received packets and expired timers
// and carries out its outputs with real time. One goroutine (Run) owns the protocol state.
package node

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/runtime/wire"
)

type Packet struct {
	Data []byte
	From string // source address, informational: the sender ID travels in Data
}

// UDP in deployments, in memory in tests. Send must not keep packet after it returns; a transport sends
// packets larger than wire.MaxDatagramSize over a stream connection.
type Transport interface {
	Send(address string, packet []byte) error
	Packets() <-chan Packet
}

// a change in this node's view, timestamped with wall-clock time.
type Event struct {
	At     time.Time
	Node   protocol.NodeID
	Change protocol.Change
}

type Config struct {
	Address    string // advertised host:port, part of the ID
	Generation uint64 // process start time in ms; 0 for a member of the initial group
	// addresses of the initial group, this node included; all start at generation 0, Alive.
	InitialGroup []string
	// addresses to join through when not in the initial group; none and no initial group: a new group.
	Contacts []string
	Protocol protocol.Config
	Seed     uint64
	OnEvent  func(Event) // called on the event loop for every view change; must not block
}

func (c Config) Validate() error {
	if err := checkAddress(c.Address); err != nil {
		return fmt.Errorf("node: Address: %w", err)
	}
	for _, a := range slices.Concat(c.InitialGroup, c.Contacts) {
		if err := checkAddress(a); err != nil {
			return fmt.Errorf("node: member or contact: %w", err)
		}
	}
	if len(c.InitialGroup) > 0 && (c.Generation != 0 || !slices.Contains(c.InitialGroup, c.Address)) {
		return errors.New("node: InitialGroup needs Generation 0 and must contain Address")
	}
	return c.Protocol.Validate()
}

// counters for packets the node could not use; experiments report them.
type Stats struct {
	Malformed  uint64 // undecodable packets
	Rejected   uint64 // packets claiming our own ID, or a sender ID that is not host:port#generation
	SendErrors uint64
	Oversize   uint64 // messages above wire.MaxDatagramSize, sent over a stream connection
}

type Node struct {
	cfg        Config
	transport  Transport
	rng        *rand.Rand
	proto      *protocol.Node
	id         protocol.NodeID
	generation uint64
	timers     timerHeap
	seq        uint64
	stopped    bool
	stats      Stats
	buf        []byte // encoding buffer, reused for every send

	running  bool
	requests chan func()
	done     chan struct{}
}

func New(cfg Config, transport Transport) (*Node, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if transport == nil {
		return nil, errors.New("node: transport is nil")
	}
	n := &Node{cfg: cfg, transport: transport, rng: rand.New(rand.NewPCG(cfg.Seed, 0)), generation: cfg.Generation,
		requests: make(chan func()), done: make(chan struct{})}
	var members []protocol.NodeID
	for _, a := range cfg.InitialGroup {
		members = append(members, ID(a, 0))
	}
	if err := n.newProcess(members); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *Node) newProcess(members []protocol.NodeID) error {
	n.id = ID(n.cfg.Address, n.generation)
	proto, err := protocol.New(n.id, n.cfg.Protocol, n.rng, members)
	if err != nil {
		return err
	}
	n.proto = proto
	n.timers = nil // the old process's timers die with it
	return nil
}

// contact addresses other than our own; after a rejoin the initial group serves as contacts.
func (n *Node) contacts() []protocol.NodeID {
	addresses := n.cfg.Contacts
	if len(addresses) == 0 {
		addresses = n.cfg.InitialGroup
	}
	var ids []protocol.NodeID
	for _, a := range addresses {
		if a != n.cfg.Address {
			ids = append(ids, protocol.NodeID(a))
		}
	}
	return ids
}

func (n *Node) start(now time.Time) {
	contacts := n.contacts()
	if len(n.cfg.InitialGroup) > 0 || len(contacts) == 0 {
		n.apply(now, n.proto.Start())
		return
	}
	n.apply(now, n.proto.Join(contacts))
}

func (n *Node) receive(now time.Time, p Packet) {
	from, msg, err := wire.Decode(p.Data)
	if err != nil {
		n.stats.Malformed++
		return
	}
	if !isProcessID(from) || from == n.id {
		n.stats.Rejected++
		return
	}
	n.apply(now, n.proto.Receive(from, msg))
}

// fires every timer due at now, in deadline order.
func (n *Node) expire(now time.Time) {
	for !n.stopped {
		t, ok := n.timers.popDue(now)
		if !ok {
			return
		}
		n.apply(now, n.proto.Fire(t.timer))
	}
}

func (n *Node) apply(now time.Time, out []protocol.Output) {
	for _, o := range out {
		switch o.Kind {
		case protocol.Send:
			n.send(o.To, o.Msg)
		case protocol.SetTimer:
			n.seq++
			n.timers.push(timer{deadline: now.Add(o.After), seq: n.seq, timer: o.Timer})
		case protocol.Changed:
			if n.cfg.OnEvent != nil {
				n.cfg.OnEvent(Event{At: now, Node: n.id, Change: o.Change})
			}
		case protocol.Rejoin:
			n.rejoin(now)
		case protocol.Stopped:
			n.stopped = true
		}
	}
}

func (n *Node) send(to protocol.NodeID, msg protocol.Message) {
	address, err := Address(to)
	if err != nil {
		n.stats.SendErrors++
		return
	}
	n.buf, err = wire.Encode(n.buf[:0], n.id, msg)
	if err != nil {
		n.stats.SendErrors++
		return
	}
	if len(n.buf) > wire.MaxDatagramSize {
		n.stats.Oversize++
	}
	if err := n.transport.Send(address, n.buf); err != nil {
		n.stats.SendErrors++ // like a lost packet: the protocol tolerates it
	}
}

// this ID was declared Dead: continue as a new process at the same address with the next generation.
func (n *Node) rejoin(now time.Time) {
	n.generation++
	if err := n.newProcess(nil); err != nil {
		panic(fmt.Sprintf("node: rejoin with a configuration that was valid at start: %v", err))
	}
	if contacts := n.contacts(); len(contacts) > 0 {
		n.apply(now, n.proto.Join(contacts))
		return
	}
	n.apply(now, n.proto.Start())
}

// runs the event loop until ctx ends (ctx.Err()) or the node left (nil). Call once.
func (n *Node) Run(ctx context.Context) error {
	if n.running {
		return errors.New("node: Run called twice")
	}
	n.running = true
	defer close(n.done)

	n.start(time.Now())
	wake := time.NewTimer(time.Hour)
	defer wake.Stop()
	for !n.stopped {
		if deadline, ok := n.timers.next(); ok {
			wake.Reset(time.Until(deadline))
		}
		select {
		case p, ok := <-n.transport.Packets():
			if !ok {
				if ctx.Err() != nil {
					return ctx.Err() // the transport closed because ctx ended
				}
				return errors.New("node: transport closed")
			}
			n.receive(time.Now(), p)
		case <-wake.C:
			n.expire(time.Now())
		case request := <-n.requests:
			request()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// runs f on the event loop.
func (n *Node) do(ctx context.Context, f func()) error {
	select {
	case n.requests <- f:
		return nil
	case <-n.done:
		return errors.New("node: not running")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// announces a voluntary leave and waits until the node has stopped.
func (n *Node) Leave(ctx context.Context) error {
	if err := n.do(ctx, func() { n.apply(time.Now(), n.proto.Leave()) }); err != nil {
		return err
	}
	select {
	case <-n.done:
		if !n.stopped {
			return errors.New("node: Run ended before the leave was announced")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// the current ID and a copy of the view.
func (n *Node) Members(ctx context.Context) (protocol.NodeID, []protocol.Member, error) {
	var id protocol.NodeID
	var members []protocol.Member
	finished := make(chan struct{})
	if err := n.do(ctx, func() { id, members = n.id, n.proto.Members(); close(finished) }); err != nil {
		return "", nil, err
	}
	select {
	case <-finished:
		return id, members, nil
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}
}

// also after Run ended, for a final report.
func (n *Node) Stats(ctx context.Context) (Stats, error) {
	var stats Stats
	finished := make(chan struct{})
	if err := n.do(ctx, func() { stats = n.stats; close(finished) }); err != nil {
		select {
		case <-n.done:
			return n.stats, nil // Run returned: nothing writes stats any more
		default:
			return Stats{}, err
		}
	}
	select {
	case <-finished:
		return stats, nil
	case <-ctx.Done():
		return Stats{}, ctx.Err()
	}
}
