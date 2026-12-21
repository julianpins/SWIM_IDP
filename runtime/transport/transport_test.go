package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/runtime/node"
	"github.com/julianpins/SWIM_IDP/runtime/wire"
)

func testConfig() Config {
	return Config{Bind: "127.0.0.1:0", QueueSize: 64, MaxStreamSize: 1 << 20, MaxStreams: 4, Timeout: time.Second,
		ResolveTTL: time.Minute}
}

func listen(t *testing.T, cfg Config) *Transport {
	t.Helper()
	tr, err := Listen(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return tr
}

func receive(t *testing.T, tr *Transport) node.Packet {
	t.Helper()
	select {
	case p := <-tr.Packets():
		return p
	case <-time.After(2 * time.Second):
		t.Fatal("no packet received")
		return node.Packet{}
	}
}

func TestConfigValidate(t *testing.T) {
	invalid := map[string]func(*Config){
		"queue":       func(c *Config) { c.QueueSize = 0 },
		"streams":     func(c *Config) { c.MaxStreams = 0 },
		"timeout":     func(c *Config) { c.Timeout = 0 },
		"stream size": func(c *Config) { c.MaxStreamSize = wire.MaxDatagramSize },
		"resolve TTL": func(c *Config) { c.ResolveTTL = 0 },
	}
	for name, mutate := range invalid {
		c := testConfig()
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	bad := testConfig()
	bad.Bind = "nonsense"
	if _, err := Listen(context.Background(), bad); err == nil {
		t.Error("bad Bind accepted")
	}
}

// up to MaxDatagramSize over UDP, larger over TCP; both arrive intact.
func TestSendDatagramAndStream(t *testing.T) {
	a, b := listen(t, testConfig()), listen(t, testConfig())
	for _, size := range []int{1, wire.MaxDatagramSize, wire.MaxDatagramSize + 1, 100_000} {
		packet := bytes.Repeat([]byte{byte(size)}, size)
		if err := a.Send(b.Address(), packet); err != nil {
			t.Fatalf("%d bytes: %v", size, err)
		}
		if got := receive(t, b); !bytes.Equal(got.Data, packet) {
			t.Fatalf("%d bytes: received %d different bytes", size, len(got.Data))
		}
	}
	if s := b.Stats(); s.StreamPackets != 2 || s.StreamErrors != 0 {
		t.Errorf("stats %+v, want 2 stream packets", s)
	}
}

func TestSendDoesNotKeepPacket(t *testing.T) {
	a, b := listen(t, testConfig()), listen(t, testConfig())
	packet := bytes.Repeat([]byte{7}, 5000)
	if err := a.Send(b.Address(), packet); err != nil {
		t.Fatal(err)
	}
	clear(packet) // the caller reuses its buffer right away
	if got := receive(t, b); got.Data[0] != 7 {
		t.Error("stream send read the caller's buffer after Send returned")
	}
}

func TestSendRejectsTooLarge(t *testing.T) {
	a := listen(t, testConfig())
	if err := a.Send(a.Address(), make([]byte, testConfig().MaxStreamSize+1)); err == nil {
		t.Error("packet above MaxStreamSize accepted")
	}
}

func TestFullQueueDrops(t *testing.T) {
	cfg := testConfig()
	cfg.QueueSize = 1
	a, b := listen(t, testConfig()), listen(t, cfg)
	for range 20 {
		a.Send(b.Address(), []byte{1})
	}
	deadline := time.Now().Add(2 * time.Second)
	for b.Stats().QueueFull == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if b.Stats().QueueFull == 0 {
		t.Error("no drop with a full queue")
	}
}

func TestOversizedFrameRejected(t *testing.T) {
	b := listen(t, testConfig())
	conn, err := net.Dial("tcp", b.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write(binary.BigEndian.AppendUint32(nil, uint32(testConfig().MaxStreamSize+1)))
	deadline := time.Now().Add(2 * time.Second)
	for b.Stats().StreamErrors == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if b.Stats().StreamErrors != 1 || len(b.Packets()) != 0 {
		t.Errorf("stats %+v, %d packets; want the frame rejected", b.Stats(), len(b.Packets()))
	}
}

func TestCloseClosesPacketsAndRefusesSends(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	tr, err := Listen(ctx, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, open := <-tr.Packets():
		if open {
			t.Fatal("packet after close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Packets not closed after the context ended")
	}
	if err := tr.Send("127.0.0.1:9", []byte{1}); err == nil {
		t.Error("send after close accepted")
	}
	if err := tr.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

// three nodes on real UDP: b and c join through a; a leaves, b and c see it as Left.
func TestNodesOverUDP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	period := 50 * time.Millisecond
	protocolConfig := protocol.Config{ProtocolPeriod: period, ProbeTimeout: period / 4, SuspicionTimeout: 3 * period,
		IndirectProbeCount: 2, RetransmitMultiplier: 3, MaxUpdatesPerMessage: 8}

	var nodes []*node.Node
	var contact string
	results := make(chan error, 3)
	for i := range 3 {
		tr := listen(t, testConfig())
		cfg := node.Config{Address: tr.Address(), Generation: uint64(i + 1), Protocol: protocolConfig, Seed: uint64(i)}
		if contact != "" {
			cfg.Contacts = []string{contact}
		}
		contact = tr.Address()
		n, err := node.New(cfg, tr)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, n)
		go func() { results <- n.Run(ctx) }()
	}
	idOf := func(n *node.Node) protocol.NodeID {
		id, _, err := n.Members(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	sees := func(observer *node.Node, id protocol.NodeID, state protocol.State) bool {
		_, members, err := observer.Members(ctx)
		return err == nil && slices.ContainsFunc(members, func(m protocol.Member) bool { return m.ID == id && m.State == state })
	}
	waitFor := func(what string, done func() bool) {
		for !done() {
			if ctx.Err() != nil {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(period)
		}
	}
	ids := []protocol.NodeID{idOf(nodes[0]), idOf(nodes[1]), idOf(nodes[2])}
	waitFor("everyone to know everyone", func() bool {
		for i, observer := range nodes {
			for j, id := range ids {
				if i != j && !sees(observer, id, protocol.Alive) {
					return false
				}
			}
		}
		return true
	})
	if err := nodes[0].Leave(ctx); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	waitFor("the leave to spread", func() bool {
		return sees(nodes[1], ids[0], protocol.Left) && sees(nodes[2], ids[0], protocol.Left)
	})
	cancel()
	for range 3 {
		<-results
	}
}

// a DNS name is looked up in the background: sends fail like lost packets until the first result, then succeed.
func TestSendToDNSName(t *testing.T) {
	a, b := listen(t, testConfig()), listen(t, testConfig())
	_, port, err := net.SplitHostPort(b.Address())
	if err != nil {
		t.Fatal(err)
	}
	name := net.JoinHostPort("localhost", port)
	if err := a.Send(name, []byte{1}); err == nil {
		t.Fatal("first send to an unresolved name succeeded without waiting for DNS")
	}
	deadline := time.Now().Add(2 * time.Second)
	for a.Send(name, []byte{2}) != nil {
		if time.Now().After(deadline) {
			t.Fatalf("localhost never resolved: %+v", a.Stats())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := receive(t, b); !bytes.Equal(got.Data, []byte{2}) {
		t.Errorf("received %v, want [2]", got.Data)
	}
	if s := a.Stats(); s.Unresolved == 0 || s.ResolveErrors != 0 {
		t.Errorf("stats %+v, want unresolved sends and no lookup errors", s)
	}
}
