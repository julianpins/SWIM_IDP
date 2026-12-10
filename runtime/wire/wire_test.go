package wire

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/julianpins/SWIM_IDP/protocol"
)

func id(length int) protocol.NodeID { return protocol.NodeID(strings.Repeat("x", length)) }

var messages = []protocol.Message{
	{Kind: protocol.Ping, Probe: 1},
	{Kind: protocol.PingReq, Probe: 1 << 40, Target: "10.0.0.7:7946#3"},
	{Kind: protocol.Ack, Probe: 7, Target: "c", Updates: []protocol.Update{
		{Member: "a", State: protocol.Alive, Incarnation: 0},
		{Member: "b", State: protocol.Suspect, Incarnation: 1<<64 - 1},
		{Member: "c", State: protocol.Dead, Incarnation: 300},
		{Member: id(MaxIDLength), State: protocol.Left, Incarnation: 2},
	}},
	{Kind: protocol.JoinReq},
	{Kind: protocol.JoinAck, Updates: []protocol.Update{{Member: "a"}, {Member: "j"}}},
}

func TestRoundTrip(t *testing.T) {
	for _, m := range messages {
		packet, err := Encode(nil, "sender", m)
		if err != nil {
			t.Fatalf("%+v: %v", m, err)
		}
		from, got, err := Decode(packet)
		if err != nil || from != "sender" || !reflect.DeepEqual(got, m) {
			t.Errorf("round trip of %+v: got %q %+v, %v", m, from, got, err)
		}
	}
}

func TestEncodeAppends(t *testing.T) {
	packet, err := Encode([]byte("prefix"), "a", messages[0])
	if err != nil || !bytes.HasPrefix(packet, []byte("prefix")) {
		t.Fatalf("got %q, %v", packet, err)
	}
	if _, _, err := Decode(packet[len("prefix"):]); err != nil {
		t.Error(err)
	}
}

func TestEncodeRejectsInvalid(t *testing.T) {
	cases := map[string]struct {
		from protocol.NodeID
		m    protocol.Message
	}{
		"empty sender":     {"", protocol.Message{}},
		"sender too long":  {id(MaxIDLength + 1), protocol.Message{}},
		"unknown kind":     {"a", protocol.Message{Kind: protocol.JoinAck + 1}},
		"target too long":  {"a", protocol.Message{Target: id(MaxIDLength + 1)}},
		"empty member":     {"a", protocol.Message{Updates: []protocol.Update{{}}}},
		"unknown state":    {"a", protocol.Message{Updates: []protocol.Update{{Member: "b", State: protocol.Left + 1}}}},
		"too many updates": {"a", protocol.Message{Updates: make([]protocol.Update, MaxUpdates+1)}},
		"member too long":  {"a", protocol.Message{Updates: []protocol.Update{{Member: id(MaxIDLength + 1)}}}},
	}
	for name, c := range cases {
		if packet, err := Encode([]byte{9}, c.from, c.m); err == nil || !bytes.Equal(packet, []byte{9}) {
			t.Errorf("%s: got %v, %v; want an error and dst unchanged", name, packet, err)
		}
	}
}

func valid(t *testing.T) []byte {
	t.Helper()
	packet, err := Encode(nil, "sender", messages[2])
	if err != nil {
		t.Fatal(err)
	}
	return packet
}

func TestDecodeRejectsEveryTruncation(t *testing.T) {
	packet := valid(t)
	for n := range len(packet) {
		if _, _, err := Decode(packet[:n]); !errors.Is(err, ErrMalformed) {
			t.Fatalf("prefix of %d bytes: got %v, want ErrMalformed", n, err)
		}
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	header := func(kind byte) []byte { return []byte{Version, 1, 'a', kind, 0, 0} } // from "a", probe 0, no target
	cases := map[string][]byte{
		"trailing byte":       append(valid(t), 0),
		"unknown version":     append([]byte{Version + 1}, valid(t)[1:]...),
		"empty sender":        {Version, 0, 0, 0, 0, 0},
		"unknown kind":        append(header(byte(protocol.JoinAck)+1), 0),
		"unknown state":       append(header(0), 1, 1, 'b', byte(protocol.Left)+1, 0),
		"empty member":        append(header(0), 1, 0, 0, 0),
		"count above buffer":  append(header(0), 5, 1, 'b', 0, 0),
		"too many updates":    append(header(0), 0x81, 0x80, 0x04), // MaxUpdates + 1
		"non-shortest varint": {Version, 1, 'a', 0, 0x80, 0x00, 0, 0},
		"varint overflow":     {Version, 1, 'a', 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01, 0, 0},
		"string too long":     append([]byte{Version, 0x80, 0x02}, make([]byte, 256)...),
	}
	for name, packet := range cases {
		if _, _, err := Decode(packet); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: got %v, want ErrMalformed", name, err)
		}
	}
}

// the runtime config must keep a full message within a datagram; MaxUpdateSize bounds the update part.
func TestMaxUpdateSizeIsAnUpperBound(t *testing.T) {
	empty, err := Encode(nil, "a", protocol.Message{})
	if err != nil {
		t.Fatal(err)
	}
	full, err := Encode(nil, "a", protocol.Message{Updates: []protocol.Update{
		{Member: id(MaxIDLength), State: protocol.Left, Incarnation: 1<<64 - 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if size := len(full) - len(empty); size > MaxUpdateSize {
		t.Errorf("one update took %d bytes, MaxUpdateSize is %d", size, MaxUpdateSize)
	}
}

// Decode never panics, and accepts only packets that re-encode to the same bytes.
func FuzzDecode(f *testing.F) {
	for _, m := range messages {
		packet, err := Encode(nil, "sender", m)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(packet)
	}
	f.Fuzz(func(t *testing.T, packet []byte) {
		from, m, err := Decode(packet)
		if err != nil {
			return
		}
		again, err := Encode(nil, from, m)
		if err != nil || !bytes.Equal(again, packet) {
			t.Fatalf("decoded %q %+v re-encodes to %x, %v; input %x", from, m, again, err, packet)
		}
	})
}
