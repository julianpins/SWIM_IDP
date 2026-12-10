package simulation

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
)

func testNetwork(t *testing.T, config NetworkConfig, seed uint64) *network {
	t.Helper()
	n, err := newNetwork(config, rand.New(rand.NewPCG(seed, 0)))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

var testConfig = NetworkConfig{
	LatencyMin:           5 * time.Millisecond,
	LatencyMax:           50 * time.Millisecond,
	LossProbability:      0.1,
	DuplicateProbability: 0.1,
}

func TestNewNetworkRejectsInvalidConfig(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 0))
	invalid := map[string]NetworkConfig{
		"negative min":   {LatencyMin: -1, LatencyMax: 0},
		"max below min":  {LatencyMin: 10, LatencyMax: 5},
		"negative loss":  {LossProbability: -0.1},
		"loss above one": {LossProbability: 1.1},
		"negative dup":   {DuplicateProbability: -0.1},
		"dup above one":  {DuplicateProbability: 1.1},
	}
	for name, config := range invalid {
		if _, err := newNetwork(config, random); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := newNetwork(testConfig, nil); err == nil {
		t.Error("nil random: accepted")
	}
}

func TestRouteDelayWithinBounds(t *testing.T) {
	n := testNetwork(t, NetworkConfig{LatencyMin: 5, LatencyMax: 50}, 1)
	for i := 0; i < 10_000; i++ {
		delays := n.route("a", "b")
		if len(delays) != 1 {
			t.Fatalf("%d copies with loss and duplication 0, want 1", len(delays))
		}
		if delays[0] < 5 || delays[0] > 50 {
			t.Fatalf("delay %v outside [5, 50]", delays[0])
		}
	}
}

func TestRouteFixedLatency(t *testing.T) {
	n := testNetwork(t, NetworkConfig{LatencyMin: 7, LatencyMax: 7}, 1)
	for i := 0; i < 100; i++ {
		if delays := n.route("a", "b"); delays[0] != 7 {
			t.Fatalf("delay %v, want 7", delays[0])
		}
	}
}

func TestRouteLossAlways(t *testing.T) {
	n := testNetwork(t, NetworkConfig{LossProbability: 1}, 1)
	for i := 0; i < 1000; i++ {
		if delays := n.route("a", "b"); len(delays) != 0 {
			t.Fatal("message delivered with LossProbability 1")
		}
	}
}

func TestRouteDuplicateAlways(t *testing.T) {
	n := testNetwork(t, NetworkConfig{LatencyMin: 5, LatencyMax: 50, DuplicateProbability: 1}, 1)
	for i := 0; i < 1000; i++ {
		if delays := n.route("a", "b"); len(delays) != 2 {
			t.Fatalf("%d copies with DuplicateProbability 1, want 2", len(delays))
		}
	}
}

func TestRouteDeterministic(t *testing.T) {
	first := testNetwork(t, testConfig, 42)
	second := testNetwork(t, testConfig, 42)
	for i := 0; i < 1000; i++ {
		if d1, d2 := first.route("a", "b"), second.route("a", "b"); !slices.Equal(d1, d2) {
			t.Fatalf("draw %d differs: %v vs %v", i, d1, d2)
		}
	}
}

func TestPartitionBlocksCrossGroupLinks(t *testing.T) {
	n := testNetwork(t, testConfig, 1)
	n.partition([][]protocol.NodeID{{"a", "b"}, {"c"}})

	blocked := []link{{"a", "c"}, {"c", "a"}, {"b", "c"}, {"c", "b"}}
	for _, l := range blocked {
		if n.reachable(l.from, l.to) {
			t.Errorf("%s -> %s reachable across partition", l.from, l.to)
		}
	}
	open := []link{{"a", "b"}, {"b", "a"}, {"a", "d"}, {"d", "c"}}
	for _, l := range open {
		if !n.reachable(l.from, l.to) {
			t.Errorf("%s -> %s blocked, want reachable", l.from, l.to)
		}
	}
}

func TestPartitionReplacesPrevious(t *testing.T) {
	n := testNetwork(t, testConfig, 1)
	n.partition([][]protocol.NodeID{{"a"}, {"b"}})
	n.partition([][]protocol.NodeID{{"a", "b"}, {"c"}})
	if !n.reachable("a", "b") {
		t.Error("a -> b still blocked by previous partition")
	}
}

func TestHealUnblocksAll(t *testing.T) {
	n := testNetwork(t, testConfig, 1)
	n.partition([][]protocol.NodeID{{"a"}, {"b"}})
	n.heal()
	if !n.reachable("a", "b") || !n.reachable("b", "a") {
		t.Error("link still blocked after heal")
	}
}

// A partition must not shift later random draws: after healing, delays and
// losses match a run that never had a partition.
func TestPartitionDoesNotShiftDraws(t *testing.T) {
	plain := testNetwork(t, testConfig, 7)
	parted := testNetwork(t, testConfig, 7)

	parted.partition([][]protocol.NodeID{{"a"}, {"b"}})
	for i := 0; i < 100; i++ {
		plain.route("a", "b")
		if delays := parted.route("a", "b"); len(delays) != 0 {
			t.Fatal("message crossed partition")
		}
	}
	parted.heal()

	for i := 0; i < 1000; i++ {
		if d1, d2 := plain.route("a", "b"), parted.route("a", "b"); !slices.Equal(d1, d2) {
			t.Fatalf("draw %d after heal differs: %v vs %v", i, d1, d2)
		}
	}
}

func TestRouteAssertsOnSelfSend(t *testing.T) {
	n := testNetwork(t, testConfig, 1)
	defer func() {
		if recover() == nil {
			t.Error("route to self did not panic")
		}
	}()
	n.route("a", "a")
}
