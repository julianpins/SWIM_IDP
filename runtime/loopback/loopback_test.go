// Package loopback runs real nodes on 127.0.0.1 and checks them with the simulator's liveness checks.
package loopback_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/runtime/node"
	"github.com/julianpins/SWIM_IDP/runtime/transport"
	"github.com/julianpins/SWIM_IDP/simulation/check"
)

type member struct {
	node      *node.Node
	transport *transport.Transport
	ctx       context.Context
	cancel    context.CancelFunc
	result    chan error
	id        protocol.NodeID
	view      []protocol.Member
	crashed   bool // crashed or left
	left      bool
}

// implements the checker's cluster interface from snapshots taken by refresh.
type cluster struct {
	members []*member
	stopped map[protocol.NodeID]bool // earlier IDs of members that rejoined
}

func (c *cluster) refresh(ctx context.Context, t *testing.T) {
	for _, m := range c.members {
		if m.crashed {
			continue
		}
		id, view, err := m.node.Members(ctx)
		if err != nil {
			t.Fatalf("%s: %v", m.id, err)
		}
		if id != m.id {
			c.stopped[m.id] = true // rejoined under a new ID
		}
		m.id, m.view = id, view
	}
}

func (c *cluster) find(id protocol.NodeID) *member {
	for _, m := range c.members {
		if m.id == id {
			return m
		}
	}
	return nil
}

func (c *cluster) View(id protocol.NodeID) []protocol.Member {
	if m := c.find(id); m != nil && !m.crashed {
		return m.view
	}
	return nil
}

func (c *cluster) HasLeft(id protocol.NodeID) bool {
	m := c.find(id)
	return m != nil && m.left
}

func (c *cluster) Nodes() []protocol.NodeID {
	var ids []protocol.NodeID
	for _, m := range c.members {
		ids = append(ids, m.id)
	}
	for id := range c.stopped {
		ids = append(ids, id)
	}
	return ids
}

func (c *cluster) Crashed(id protocol.NodeID) bool {
	if c.stopped[id] {
		return true
	}
	m := c.find(id)
	return m != nil && m.crashed
}

// six nodes on real sockets: one crashes and one leaves; by B every live node agrees (L1, L2).
func TestCrashAndLeaveOnLoopback(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test on real sockets")
	}
	const n = 6
	period := 100 * time.Millisecond
	cfg := protocol.Config{ProtocolPeriod: period, ProbeTimeout: period / 4, SuspicionTimeout: 3 * period,
		IndirectProbeCount: 2, RetransmitMultiplier: 3, MaxUpdatesPerMessage: 8}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c := &cluster{stopped: map[protocol.NodeID]bool{}}
	var group []string
	for range n {
		memberCtx, cancelMember := context.WithCancel(ctx)
		tr, err := transport.Listen(memberCtx, transport.Config{Bind: "127.0.0.1:0", QueueSize: 256,
			MaxStreamSize: 1 << 20, MaxStreams: 4, Timeout: time.Second, ResolveTTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		group = append(group, tr.Address())
		c.members = append(c.members, &member{transport: tr, ctx: memberCtx, cancel: cancelMember, result: make(chan error, 1)})
	}
	for i, m := range c.members {
		var err error
		m.node, err = node.New(node.Config{Address: group[i], InitialGroup: group, Protocol: cfg, Seed: uint64(i + 1)}, m.transport)
		if err != nil {
			t.Fatal(err)
		}
		m.id = node.ID(group[i], 0)
	}
	for _, m := range c.members {
		go func() { m.result <- m.node.Run(m.ctx) }()
	}
	defer func() {
		for _, m := range c.members {
			m.cancel()
		}
	}()

	time.Sleep(10 * period)
	crashed, leaver := c.members[n-1], c.members[n-2]
	crashed.cancel() // ends Run and closes the transport: nothing more is sent or answered
	crashed.crashed = true
	<-crashed.result
	if err := leaver.node.Leave(ctx); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	leaver.crashed, leaver.left = true, true

	time.Sleep(check.Bound(cfg, n))
	c.refresh(ctx, t)
	if err := check.Complete(c); err != nil {
		t.Error(err)
	}
	if ignored, err := check.Agreed(c); err != nil || ignored != nil {
		t.Errorf("L2: %v (mutually ignoring: %v)", err, ignored)
	}
	for _, m := range c.members[:n-2] {
		for _, want := range []struct {
			id    protocol.NodeID
			state protocol.State
		}{{crashed.id, protocol.Dead}, {leaver.id, protocol.Left}} {
			if !slices.Contains(m.view, protocol.Member{ID: want.id, State: want.state}) {
				t.Errorf("%s does not see %s as %s: %v", m.id, want.id, want.state, m.view)
			}
		}
	}
}
