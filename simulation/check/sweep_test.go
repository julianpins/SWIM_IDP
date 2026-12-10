package check

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
	"github.com/julianpins/SWIM_IDP/simulation"
)

var (
	sweepSeeds = flag.Uint64("sweep-seeds", 100, "number of seeds for TestSweep (long run: e.g. 10000)")
	sweepSeed  = flag.Uint64("sweep-seed", 0, "run only this seed of TestSweep (0: all)")
)

// fault plans use their own stream, far from the simulator's streams (0, 1, 2+node index).
const streamSweepFaults = 1 << 32

// phase 1, [0, sweepStable): random faults. Phase 2, from sweepStable: healed, loss 0, no faults.
const (
	sweepStable        = 20 * time.Second
	sweepMaxCrashes    = 2
	sweepMaxLeaves     = 1
	sweepMaxPartitions = 2
	sweepMaxPartition  = 3 * time.Second // below SuspicionTimeout: baseline SWIM does not heal longer partitions
	sweepMaxLossBursts = 2
	sweepMaxDupBursts  = 2
	sweepBaseLoss      = 0.05
)

// 5 nodes named like cmd/swimsim; 2·LatencyMax < ProbeTimeout and n <= MaxUpdatesPerMessage, as Bound assumes.
func sweepConfig() simulation.Config {
	config := simulation.Config{
		Protocol: protocol.Config{
			ProtocolPeriod:       time.Second,
			ProbeTimeout:         300 * time.Millisecond,
			SuspicionTimeout:     3 * time.Second,
			IndirectProbeCount:   3,
			RetransmitMultiplier: 3,
			MaxUpdatesPerMessage: 8,
		},
		Network:       simulation.NetworkConfig{LatencyMin: 10 * time.Millisecond, LatencyMax: 100 * time.Millisecond, LossProbability: sweepBaseLoss},
		QueueCapacity: 4096,
	}
	for i := range 5 {
		config.Nodes = append(config.Nodes, protocol.NodeID(fmt.Sprintf("n%d", i+1)))
	}
	return config
}

type timedFault struct {
	at    time.Duration
	fault simulation.Fault
}

// crashes (half of them restarted), leaves, partitions into two groups, loss and duplication bursts in phase 1;
// heal, loss 0 and duplication 0 when phase 2 starts.
func faultPlan(seed uint64, nodes []protocol.NodeID) []timedFault {
	random := rand.New(rand.NewPCG(seed, streamSweepFaults))
	start := func() time.Duration { return time.Duration(random.Int64N(int64(sweepStable))) }
	until := func(from time.Duration, maxSeconds int64) time.Duration {
		return min(from+time.Duration(1+random.Int64N(maxSeconds))*time.Second, sweepStable)
	}
	var plan []timedFault

	order := append([]protocol.NodeID(nil), nodes...)
	random.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	for _, id := range order[:random.IntN(sweepMaxCrashes+1)] {
		at := start()
		plan = append(plan, timedFault{at, simulation.Fault{Kind: simulation.Crash, Node: id}})
		if random.IntN(2) == 0 {
			plan = append(plan, timedFault{until(at, 5), simulation.Fault{Kind: simulation.Restart, Node: id}})
		}
	}
	for _, id := range order[len(order)-random.IntN(sweepMaxLeaves+1):] { // never a crashed node
		plan = append(plan, timedFault{start(), simulation.Fault{Kind: simulation.Leave, Node: id}})
	}
	for range random.IntN(sweepMaxPartitions + 1) {
		from := start()
		cut := 1 + random.IntN(len(nodes)-1)
		var groups [2][]protocol.NodeID
		for i, j := range random.Perm(len(nodes)) {
			groups[min(i/cut, 1)] = append(groups[min(i/cut, 1)], nodes[j])
		}
		plan = append(plan,
			timedFault{from, simulation.Fault{Kind: simulation.Partition, Groups: groups[:]}},
			timedFault{from + time.Duration(random.Int64N(int64(sweepMaxPartition))), simulation.Fault{Kind: simulation.HealPartition}})
	}
	for range random.IntN(sweepMaxLossBursts + 1) {
		from := start()
		loss := 0.1 + 0.4*random.Float64()
		plan = append(plan,
			timedFault{from, simulation.Fault{Kind: simulation.SetLoss, Loss: loss}},
			timedFault{until(from, 5), simulation.Fault{Kind: simulation.SetLoss, Loss: sweepBaseLoss}})
	}
	for range random.IntN(sweepMaxDupBursts + 1) {
		from := start()
		duplicate := 0.1 + 0.4*random.Float64()
		plan = append(plan,
			timedFault{from, simulation.Fault{Kind: simulation.SetDuplicate, Duplicate: duplicate}},
			timedFault{until(from, 5), simulation.Fault{Kind: simulation.SetDuplicate, Duplicate: 0}})
	}
	return append(plan,
		timedFault{sweepStable, simulation.Fault{Kind: simulation.HealPartition}},
		timedFault{sweepStable, simulation.Fault{Kind: simulation.SetLoss, Loss: 0}},
		timedFault{sweepStable, simulation.Fault{Kind: simulation.SetDuplicate, Duplicate: 0}})
}

// safety after every step; L1 and L2 at the first event after sweepStable + B; L3 in the period after that.
// Mutually ignoring pairs (see Agreed) are returned as known, not err.
func runSeed(config simulation.Config, seed uint64, plan []timedFault) (trace simulation.Trace, known, err error) {
	sim, err := simulation.New(config, seed)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range plan {
		if err := sim.Schedule(f.at, f.fault); err != nil {
			return nil, nil, err
		}
	}
	deadline := sweepStable + Bound(config.Protocol, len(config.Nodes))
	end := deadline + config.Protocol.ProtocolPeriod
	checker := New(sim, sim.Nodes(), config.Protocol.SuspicionTimeout)
	livenessChecked := false
	for sim.Now() <= end {
		ok, err := sim.Step()
		trace := sim.Trace()
		if err != nil || !ok {
			return trace, known, err
		}
		if err := checker.After(sim, trace[len(trace)-1]); err != nil {
			return trace, known, err
		}
		if livenessChecked || sim.Now() <= deadline {
			continue
		}
		livenessChecked = true
		if err := Complete(sim); err != nil {
			return trace, known, fmt.Errorf("%v: %w", sim.Now(), err)
		}
		ignored, err := Agreed(sim)
		if err != nil {
			return trace, known, fmt.Errorf("%v: %w", sim.Now(), err)
		}
		if ignored != nil {
			known = fmt.Errorf("%v: %w", sim.Now(), ignored)
		}
	}
	return sim.Trace(), known, Quiet(sim.Trace(), deadline)
}

func describePlan(plan []timedFault) string {
	parts := make([]string, len(plan))
	for i, f := range plan {
		parts[i] = fmt.Sprintf("%v %s %s %v %v %v", f.at, f.fault.Kind, f.fault.Node, f.fault.Groups, f.fault.Loss, f.fault.Duplicate)
	}
	return strings.Join(parts, "\n")
}

func TestSweep(t *testing.T) {
	config := sweepConfig()
	first, last := uint64(1), *sweepSeeds
	if *sweepSeed != 0 {
		first, last = *sweepSeed, *sweepSeed
	}
	for seed := first; seed <= last; seed++ {
		plan := faultPlan(seed, config.Nodes)
		trace, known, err := runSeed(config, seed, plan)
		if known != nil {
			t.Logf("seed %d: known limitation: %v", seed, known)
		}
		if err != nil {
			var changes strings.Builder
			_ = trace.Format(&changes, true) // strings.Builder never fails
			t.Fatalf("seed %d: %v\n\nfaults:\n%s\n\nchanges:\n%s\nrerun: go test ./simulation/check -run TestSweep -sweep-seed %d -v",
				seed, err, describePlan(plan), changes.String(), seed)
		}
	}
}
