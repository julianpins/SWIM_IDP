package record

import (
	"bytes"
	"testing"

	"github.com/julianpins/SWIM_IDP/protocol"
)

func TestWriteChanges(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	changes := []Change{
		FromChange(1500, "a", protocol.Change{Member: "b", Known: true, From: protocol.Alive, To: protocol.Suspect}),
		FromChange(2000, "a", protocol.Change{Member: "c", To: protocol.Alive, Incarnation: 3}),
	}
	for _, c := range changes {
		if err := w.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	want := `{"kind":"change","time_ns":1500,"node":"a","member":"b","known":true,"from":"Alive","to":"Suspect","incarnation":0}
{"kind":"change","time_ns":2000,"node":"a","member":"c","known":false,"to":"Alive","incarnation":3}
`
	if buf.String() != want {
		t.Errorf("got\n%s\nwant\n%s", buf.String(), want)
	}
}
