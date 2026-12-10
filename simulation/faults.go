package simulation

import "github.com/julianpins/SWIM_IDP/protocol"

type FaultKind uint8

const (
	Crash FaultKind = iota
	Restart
	Partition
	HealPartition
	SetLoss      // sets the network's loss probability to Loss, e.g. for loss bursts
	SetDuplicate // sets the network's duplication probability to Duplicate
	Leave        // the node announces a voluntary leave and stops once announced
)

type Fault struct {
	Kind      FaultKind
	Node      protocol.NodeID
	Groups    [][]protocol.NodeID
	Loss      float64
	Duplicate float64
}
