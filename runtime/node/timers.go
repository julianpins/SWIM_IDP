package node

import (
	"container/heap"
	"time"

	"github.com/julianpins/SWIM_IDP/protocol"
)

type timer struct {
	deadline time.Time
	seq      uint64 // FIFO among equal deadlines, as in the simulator
	timer    protocol.Timer
}

// pending protocol timers ordered by deadline, then seq. The protocol ignores stale timers, so none is cancelled.
type timerHeap []timer

func (h timerHeap) Len() int { return len(h) }
func (h timerHeap) Less(i, j int) bool {
	if !h[i].deadline.Equal(h[j].deadline) {
		return h[i].deadline.Before(h[j].deadline)
	}
	return h[i].seq < h[j].seq
}
func (h timerHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *timerHeap) Push(x any)   { *h = append(*h, x.(timer)) }
func (h *timerHeap) Pop() any {
	old := *h
	t := old[len(old)-1]
	*h = old[:len(old)-1]
	return t
}

func (h *timerHeap) push(t timer) { heap.Push(h, t) }

// removes and returns the earliest timer if it is due at now.
func (h *timerHeap) popDue(now time.Time) (timer, bool) {
	if len(*h) == 0 || (*h)[0].deadline.After(now) {
		return timer{}, false
	}
	return heap.Pop(h).(timer), true
}

func (h timerHeap) next() (time.Time, bool) {
	if len(h) == 0 {
		return time.Time{}, false
	}
	return h[0].deadline, true
}
