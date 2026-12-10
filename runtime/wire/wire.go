// Package wire encodes protocol messages for the network.
//
// Format version 1, all integers unsigned varints in their shortest form:
//
//	version   byte (1)
//	from      string: sender ID, 1..MaxIDLength bytes
//	kind      byte (protocol.MessageKind)
//	probe     uvarint
//	target    string: 0..MaxIDLength bytes
//	count     uvarint: 0..MaxUpdates
//	count × { member string (1..MaxIDLength), state byte (protocol.State), incarnation uvarint }
//
// A string is its length as a uvarint followed by its bytes. Every packet has exactly one encoding, so a decoded
// packet re-encodes to the same bytes.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/julianpins/SWIM_IDP/protocol"
)

const (
	Version     = 1
	MaxIDLength = 255
	// a full view travels in one JoinAck, over TCP when it exceeds a datagram.
	MaxUpdates = 1 << 16
	// fits a common 1500-byte MTU after IP and UDP headers.
	MaxDatagramSize = 1400
	// upper bound of one encoded update: ID length prefix (2 bytes for 255), ID, state, incarnation.
	MaxUpdateSize = 2 + MaxIDLength + 1 + binary.MaxVarintLen64
)

var ErrMalformed = errors.New("wire: malformed packet")

// appends the encoding of m sent by from to dst.
func Encode(dst []byte, from protocol.NodeID, m protocol.Message) ([]byte, error) {
	if err := checkID(from, false); err != nil {
		return dst, fmt.Errorf("wire: sender: %w", err)
	}
	if m.Kind > protocol.JoinAck {
		return dst, fmt.Errorf("wire: unknown message kind %d", m.Kind)
	}
	if err := checkID(m.Target, true); err != nil {
		return dst, fmt.Errorf("wire: target: %w", err)
	}
	if len(m.Updates) > MaxUpdates {
		return dst, fmt.Errorf("wire: %d updates, at most %d", len(m.Updates), MaxUpdates)
	}
	for _, u := range m.Updates {
		if err := checkID(u.Member, false); err != nil {
			return dst, fmt.Errorf("wire: update member: %w", err)
		}
		if u.State > protocol.Left {
			return dst, fmt.Errorf("wire: unknown state %d", u.State)
		}
	}

	dst = append(dst, Version)
	dst = appendString(dst, string(from))
	dst = append(dst, byte(m.Kind))
	dst = binary.AppendUvarint(dst, m.Probe)
	dst = appendString(dst, string(m.Target))
	dst = binary.AppendUvarint(dst, uint64(len(m.Updates)))
	for _, u := range m.Updates {
		dst = appendString(dst, string(u.Member))
		dst = append(dst, byte(u.State))
		dst = binary.AppendUvarint(dst, u.Incarnation)
	}
	return dst, nil
}

func checkID(id protocol.NodeID, emptyAllowed bool) error {
	if len(id) == 0 && !emptyAllowed {
		return errors.New("empty ID")
	}
	if len(id) > MaxIDLength {
		return fmt.Errorf("ID of %d bytes, at most %d", len(id), MaxIDLength)
	}
	return nil
}

func appendString(dst []byte, s string) []byte {
	return append(binary.AppendUvarint(dst, uint64(len(s))), s...)
}

// decodes one packet; any deviation from the format, including trailing bytes, is ErrMalformed.
func Decode(packet []byte) (from protocol.NodeID, m protocol.Message, err error) {
	r := reader{buf: packet}
	if r.byte() != Version {
		return "", protocol.Message{}, fmt.Errorf("%w: unknown version", ErrMalformed)
	}
	from = protocol.NodeID(r.string(1))
	m.Kind = protocol.MessageKind(r.byte())
	m.Probe = r.uvarint()
	m.Target = protocol.NodeID(r.string(0))
	count := r.uvarint()
	if count > MaxUpdates {
		r.fail()
	}
	for i := uint64(0); i < count && !r.failed; i++ {
		u := protocol.Update{Member: protocol.NodeID(r.string(1))}
		u.State = protocol.State(r.byte())
		u.Incarnation = r.uvarint()
		if u.State > protocol.Left {
			r.fail()
		}
		m.Updates = append(m.Updates, u)
	}
	if m.Kind > protocol.JoinAck || len(r.buf) != 0 {
		r.fail()
	}
	if r.failed {
		return "", protocol.Message{}, ErrMalformed
	}
	return from, m, nil
}

// consumes buf; after the first error every read returns a zero value.
type reader struct {
	buf    []byte
	failed bool
}

func (r *reader) fail() {
	r.failed = true
	r.buf = nil
}

func (r *reader) byte() byte {
	if r.failed || len(r.buf) < 1 {
		r.fail()
		return 0
	}
	b := r.buf[0]
	r.buf = r.buf[1:]
	return b
}

// shortest form only: a longer encoding of the same value would break the one-encoding property.
func (r *reader) uvarint() uint64 {
	if r.failed {
		return 0
	}
	v, n := binary.Uvarint(r.buf)
	if n <= 0 || n != len(binary.AppendUvarint(nil, v)) {
		r.fail()
		return 0
	}
	r.buf = r.buf[n:]
	return v
}

func (r *reader) string(minLength int) string {
	length := r.uvarint()
	if r.failed || length < uint64(minLength) || length > MaxIDLength || length > uint64(len(r.buf)) {
		r.fail()
		return ""
	}
	s := string(r.buf[:length])
	r.buf = r.buf[length:]
	return s
}
