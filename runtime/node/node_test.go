package node

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/runtime/wire"
)

func protocolConfig(period time.Duration) protocol.Config {
	return protocol.Config{
		ProtocolPeriod:       period,
		ProbeTimeout:         period / 4,
		SuspicionTimeout:     3 * period,
		IndirectProbeCount:   2,
		RetransmitMultiplier: 3,
		MaxUpdatesPerMessage: 8,
	}
}

// in-memory network for the step tests: sends are queued until pump delivers them.
type queue struct {
	address string
	sent    []sent
}

type sent struct {
	to     string
	packet []byte
}

func (q *queue) Send(address string, packet []byte) error {
	q.sent = append(q.sent, sent{address, slices.Clone(packet)}) // the node reuses its buffer
	return nil
}

func (q *queue) Packets() <-chan Packet { return nil }

type cluster struct {
	nodes  map[string]*Node
	queues map[string]*queue
	events []Event
	now    time.Time
}

func newCluster() *cluster {
	return &cluster{nodes: map[string]*Node{}, queues: map[string]*queue{}, now: time.Unix(1000, 0)}
}

func (c *cluster) add(t *testing.T, cfg Config) *Node {
	t.Helper()
	q := &queue{address: cfg.Address}
	cfg.OnEvent = func(e Event) { c.events = append(c.events, e) }
	n, err := New(cfg, q)
	if err != nil {
		t.Fatal(err)
	}
	c.nodes[cfg.Address], c.queues[cfg.Address] = n, q
	return n
}

// advances time in steps, firing due timers and delivering every queued packet within the step.
func (c *cluster) run(duration, step time.Duration) {
	for end := c.now.Add(duration); c.now.Before(end); c.now = c.now.Add(step) {
		for _, address := range slices.Sorted(maps.Keys(c.nodes)) {
			c.nodes[address].expire(c.now)
		}
		c.pump()
	}
}

func (c *cluster) pump() {
	for delivered := true; delivered; {
		delivered = false
		for _, address := range slices.Sorted(maps.Keys(c.queues)) {
			q := c.queues[address]
			pending := q.sent
			q.sent = nil
			for _, s := range pending {
				delivered = true
				if to, ok := c.nodes[s.to]; ok && !to.stopped {
					to.receive(c.now, Packet{Data: s.packet, From: address})
				}
			}
		}
	}
}

func state(n *Node, id protocol.NodeID) (protocol.State, bool) {
	for _, m := range n.proto.Members() {
		if m.ID == id {
			return m.State, true
		}
	}
	return 0, false
}

func TestIDAndAddress(t *testing.T) {
	id := ID("10.0.0.5:7946", 42)
	if id != "10.0.0.5:7946#42" {
		t.Fatalf("ID = %q", id)
	}
	for _, ok := range []protocol.NodeID{id, "10.0.0.5:7946", "vs3.cluster:80#1", "[::1]:7946#0"} {
		if _, err := Address(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []protocol.NodeID{"", "n1", "10.0.0.5", ":7946#1", "h:99999#1", "h:1#x", "h:1#-1"} {
		if _, err := Address(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestConfigValidate(t *testing.T) {
	valid := Config{Address: "a:1", Protocol: protocolConfig(time.Second)}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	invalid := map[string]func(*Config){
		"bad address":         func(c *Config) { c.Address = "a" },
		"bad contact":         func(c *Config) { c.Contacts = []string{"b"} },
		"group without self":  func(c *Config) { c.InitialGroup = []string{"b:1"} },
		"group at generation": func(c *Config) { c.InitialGroup, c.Generation = []string{"a:1"}, 5 },
		"bad protocol config": func(c *Config) { c.Protocol.ProtocolPeriod = 0 },
	}
	for name, mutate := range invalid {
		c := valid
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestTimersFireInDeadlineOrderFIFOOnTies(t *testing.T) {
	var h timerHeap
	base := time.Unix(0, 0)
	for i, d := range []time.Duration{3, 1, 2, 1, 1} {
		h.push(timer{deadline: base.Add(d), seq: uint64(i), timer: protocol.Timer{Probe: uint64(i)}})
	}
	if _, ok := h.popDue(base); ok {
		t.Fatal("timer fired before its deadline")
	}
	var order []uint64
	for {
		t, ok := h.popDue(base.Add(3))
		if !ok {
			break
		}
		order = append(order, t.timer.Probe)
	}
	if want := []uint64{1, 3, 4, 2, 0}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
}

func TestInitialGroupStartsComplete(t *testing.T) {
	c := newCluster()
	group := []string{"a:1", "b:1", "c:1"}
	for _, a := range group {
		c.add(t, Config{Address: a, InitialGroup: group, Protocol: protocolConfig(time.Second)}).start(c.now)
	}
	c.run(10*time.Second, 50*time.Millisecond)
	for _, a := range group {
		for _, other := range group {
			if s, ok := state(c.nodes[a], ID(other, 0)); !ok || s != protocol.Alive {
				t.Errorf("%s sees %s as %v (known %v)", a, other, s, ok)
			}
		}
	}
}

func TestJoinThroughContactAddress(t *testing.T) {
	c := newCluster()
	a := c.add(t, Config{Address: "a:1", Generation: 7, Protocol: protocolConfig(time.Second)})
	b := c.add(t, Config{Address: "b:1", Generation: 9, Contacts: []string{"a:1", "b:1"}, Protocol: protocolConfig(time.Second)})
	a.start(c.now)
	b.start(c.now)
	if q := c.queues["b:1"]; len(q.sent) != 1 || q.sent[0].to != "a:1" {
		t.Fatalf("b sent %+v, want one JoinReq to a:1", q.sent)
	}
	c.run(5*time.Second, 50*time.Millisecond)
	if s, ok := state(a, "b:1#9"); !ok || s != protocol.Alive {
		t.Errorf("a sees b as %v (known %v)", s, ok)
	}
	if s, ok := state(b, "a:1#7"); !ok || s != protocol.Alive {
		t.Errorf("b sees a as %v (known %v)", s, ok)
	}
	if !slices.ContainsFunc(c.events, func(e Event) bool { return e.Node == "a:1#7" && e.Change.Member == "b:1#9" }) {
		t.Error("no event for a learning b")
	}
}

func TestDropsMalformedSelfAndAddresslessSenders(t *testing.T) {
	c := newCluster()
	a := c.add(t, Config{Address: "a:1", Protocol: protocolConfig(time.Second)})
	a.start(c.now)
	packet := func(from protocol.NodeID) []byte {
		p, err := wire.Encode(nil, from, protocol.Message{Kind: protocol.Ping, Probe: 1})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a.receive(c.now, Packet{Data: []byte{1, 2, 3}})
	a.receive(c.now, Packet{Data: packet(a.id)})
	a.receive(c.now, Packet{Data: packet("no-address")})
	a.receive(c.now, Packet{Data: packet("b:1")}) // an address, not a process: only contacts look like this
	if a.stats != (Stats{Malformed: 1, Rejected: 3}) {
		t.Errorf("stats %+v", a.stats)
	}
	if len(c.queues["a:1"].sent) != 0 {
		t.Error("answered a dropped packet")
	}
}

func TestDeadAboutSelfRejoinsWithNextGeneration(t *testing.T) {
	c := newCluster()
	group := []string{"a:1", "b:1"}
	c.add(t, Config{Address: "a:1", InitialGroup: group, Protocol: protocolConfig(time.Second)}).start(c.now)
	b := c.add(t, Config{Address: "b:1", InitialGroup: group, Protocol: protocolConfig(time.Second)})
	b.start(c.now)
	c.queues["b:1"].sent = nil
	dead, err := wire.Encode(nil, "a:1#0", protocol.Message{Kind: protocol.Ping, Probe: 1,
		Updates: []protocol.Update{{Member: "b:1#0", State: protocol.Dead}}})
	if err != nil {
		t.Fatal(err)
	}
	b.receive(c.now, Packet{Data: dead})
	if b.id != "b:1#1" {
		t.Fatalf("ID after Dead about self = %q, want b:1#1", b.id)
	}
	if q := c.queues["b:1"]; len(q.sent) != 1 || q.sent[0].to != "a:1" {
		t.Fatalf("b sent %+v, want one JoinReq to the contact a:1", q.sent)
	}
	c.run(5*time.Second, 50*time.Millisecond)
	if s, ok := state(c.nodes["a:1"], "b:1#1"); !ok || s != protocol.Alive {
		t.Errorf("a sees the rejoined b as %v (known %v)", s, ok)
	}
}

func TestLeaveStopsAndIsSeenAsLeft(t *testing.T) {
	c := newCluster()
	group := []string{"a:1", "b:1", "c:1"}
	for _, a := range group {
		c.add(t, Config{Address: a, InitialGroup: group, Protocol: protocolConfig(time.Second)}).start(c.now)
	}
	a := c.nodes["a:1"]
	a.apply(c.now, a.proto.Leave())
	c.run(10*time.Second, 50*time.Millisecond)
	if !a.stopped {
		t.Fatal("leaver did not stop")
	}
	for _, other := range []string{"b:1", "c:1"} {
		if s, _ := state(c.nodes[other], "a:1#0"); s != protocol.Left {
			t.Errorf("%s sees a as %v, want Left", other, s)
		}
	}
}

// channel network for Run: real goroutines and real time.
type memNet struct {
	mu      sync.Mutex
	inboxes map[string]chan Packet
}

type memTransport struct {
	net     *memNet
	address string
}

func (m *memNet) transport(address string) *memTransport {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inboxes[address] = make(chan Packet, 256)
	return &memTransport{m, address}
}

func (t *memTransport) Send(address string, packet []byte) error {
	t.net.mu.Lock()
	inbox, ok := t.net.inboxes[address]
	t.net.mu.Unlock()
	if !ok {
		return errors.New("unreachable")
	}
	select {
	case inbox <- Packet{Data: slices.Clone(packet), From: t.address}:
	default: // full: dropped, like UDP
	}
	return nil
}

func (t *memTransport) Packets() <-chan Packet {
	t.net.mu.Lock()
	defer t.net.mu.Unlock()
	return t.net.inboxes[t.address]
}

func TestRunJoinLeaveAndCancel(t *testing.T) {
	network := &memNet{inboxes: map[string]chan Packet{}}
	period := 20 * time.Millisecond
	a, err := New(Config{Address: "a:1", Generation: 1, Protocol: protocolConfig(period)}, network.transport("a:1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(Config{Address: "b:1", Generation: 1, Contacts: []string{"a:1"}, Protocol: protocolConfig(period)},
		network.transport("b:1"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bCtx, cancelB := context.WithCancel(ctx)
	results := make(chan error, 2)
	go func() { results <- a.Run(ctx) }()
	go func() { results <- b.Run(bCtx) }()

	for {
		_, members, err := b.Members(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(members, protocol.Member{ID: "a:1#1"}) {
			break
		}
		time.Sleep(period)
	}
	if err := a.Leave(ctx); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if err := <-results; err != nil {
		t.Errorf("leaver's Run = %v, want nil", err)
	}
	cancelB()
	if err := <-results; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled Run = %v, want context.Canceled", err)
	}
	if _, _, err := b.Members(ctx); err == nil {
		t.Error("Members after Run ended: no error")
	}
}

type closedTransport struct{ packets chan Packet }

func (c closedTransport) Send(string, []byte) error { return nil }
func (c closedTransport) Packets() <-chan Packet    { return c.packets }

// a transport closes its packets when the shared ctx ends; Run reports the cancellation, not the closed transport.
func TestRunReportsCancellationWhenTransportClosesWithIt(t *testing.T) {
	for range 20 {
		packets := make(chan Packet)
		close(packets)
		n, err := New(Config{Address: "a:1", Protocol: protocolConfig(time.Second)}, closedTransport{packets})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := n.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Run = %v, want context.Canceled", err)
		}
	}
}
