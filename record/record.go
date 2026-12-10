// Package record writes membership changes as JSON lines, one format for the simulator and the real runtime,
// so one analysis pipeline reads both.
package record

import (
	"bufio"
	"encoding/json"
	"io"

	"github.com/julianpins/SWIM_IDP/protocol"
)

// one view change. TimeNs is virtual time since the run started in the simulator, Unix time in the runtime.
type Change struct {
	Kind        string `json:"kind"` // "change"; other kinds (faults) may follow
	TimeNs      int64  `json:"time_ns"`
	Node        string `json:"node"`
	Member      string `json:"member"`
	Known       bool   `json:"known"`
	From        string `json:"from,omitempty"` // empty when the member was unknown
	To          string `json:"to"`
	Incarnation uint64 `json:"incarnation"`
}

func FromChange(timeNs int64, node protocol.NodeID, c protocol.Change) Change {
	r := Change{Kind: "change", TimeNs: timeNs, Node: string(node), Member: string(c.Member), Known: c.Known,
		To: c.To.String(), Incarnation: c.Incarnation}
	if c.Known {
		r.From = c.From.String()
	}
	return r
}

// writes one record per line and flushes each, so a killed process loses nothing it reported.
type Writer struct {
	out *bufio.Writer
	enc *json.Encoder
}

func NewWriter(w io.Writer) *Writer {
	out := bufio.NewWriter(w)
	return &Writer{out: out, enc: json.NewEncoder(out)}
}

func (w *Writer) Write(c Change) error {
	if err := w.enc.Encode(c); err != nil {
		return err
	}
	return w.out.Flush()
}
