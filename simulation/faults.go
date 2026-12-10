package simulation

import "github.com/julianpins/SWIM_IDP/protocol"

type FaultKind uint8

const (
	Crash FaultKind = iota
	Restart
	Partition
	HealPartition
	SetLoss // sets the network's loss probability to Loss, e.g. for loss bursts
)

type Fault struct {
	Kind   FaultKind
	Node   protocol.NodeID
	Groups [][]protocol.NodeID
	Loss   float64
}
