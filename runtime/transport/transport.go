// Package transport sends and receives encoded messages: datagrams over UDP, larger messages over TCP on the
// same port, one message per connection behind a 4-byte big-endian length.
package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/julianpins/SWIM_IDP/runtime/node"
	"github.com/julianpins/SWIM_IDP/runtime/wire"
)

type Config struct {
	Bind          string        // host:port to listen on, UDP and TCP; port 0 picks a free port
	QueueSize     int           // received packets waiting for the node; more are dropped
	MaxStreamSize int           // largest message over TCP, in bytes
	MaxStreams    int           // concurrent outgoing TCP sends; more are refused
	Timeout       time.Duration // for one TCP send or receive, or one DNS lookup
	ResolveTTL    time.Duration // how long a DNS name's address is used before it is looked up again
}

func (c Config) Validate() error {
	if c.QueueSize <= 0 || c.MaxStreams <= 0 || c.Timeout <= 0 || c.ResolveTTL <= 0 {
		return errors.New("transport: QueueSize, MaxStreams, Timeout and ResolveTTL must be positive")
	}
	if c.MaxStreamSize <= wire.MaxDatagramSize {
		return fmt.Errorf("transport: MaxStreamSize must exceed %d", wire.MaxDatagramSize)
	}
	return nil
}

type Stats struct {
	QueueFull     uint64 // received packets dropped because the node did not keep up
	StreamsFull   uint64 // large sends refused because MaxStreams were in flight
	StreamErrors  uint64 // failed TCP sends or receives
	StreamPackets uint64 // packets received over TCP
	ResolveErrors uint64 // failed DNS lookups
	Unresolved    uint64 // sends dropped because a DNS name had no address yet
	ListenErrors  uint64 // receive or accept errors other than closing
}

type Transport struct {
	cfg      Config
	udp      *net.UDPConn
	tcp      *net.TCPListener
	packets  chan node.Packet
	streams  chan struct{} // semaphore for outgoing TCP sends
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	incoming map[net.Conn]bool
	names    map[string]*resolution
	closed   bool

	queueFull, streamsFull, streamErrors, streamPackets, resolveErrors, unresolved, listenErrors atomic.Uint64
}

// listens until ctx ends or Close is called; then Packets is closed.
func Listen(ctx context.Context, cfg Config) (*Transport, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	bind, err := net.ResolveUDPAddr("udp", cfg.Bind)
	if err != nil {
		return nil, fmt.Errorf("transport: Bind: %w", err)
	}
	udp, tcp, err := listenBoth(bind)
	if err != nil {
		return nil, err
	}
	t := &Transport{cfg: cfg, udp: udp, tcp: tcp, packets: make(chan node.Packet, cfg.QueueSize),
		streams: make(chan struct{}, cfg.MaxStreams), incoming: make(map[net.Conn]bool), names: make(map[string]*resolution)}
	t.ctx, t.cancel = context.WithCancel(ctx)
	t.wg.Add(2)
	go t.readUDP()
	go t.acceptTCP()
	go func() {
		<-t.ctx.Done()
		t.Close()
	}()
	return t, nil
}

// UDP and TCP on the same port. With port 0 the port UDP got may be taken for TCP: then try another, a few times.
func listenBoth(bind *net.UDPAddr) (*net.UDPConn, *net.TCPListener, error) {
	attempts := 1
	if bind.Port == 0 {
		attempts = 10
	}
	var err error
	for range attempts {
		var udp *net.UDPConn
		udp, err = net.ListenUDP("udp", bind)
		if err != nil {
			return nil, nil, err
		}
		local := udp.LocalAddr().(*net.UDPAddr)
		var tcp *net.TCPListener
		tcp, err = net.ListenTCP("tcp", &net.TCPAddr{IP: local.IP, Port: local.Port, Zone: local.Zone})
		if err == nil {
			return udp, tcp, nil
		}
		udp.Close()
	}
	return nil, nil, err
}

// the bound address, with the port chosen when Bind asked for 0.
func (t *Transport) Address() string { return t.udp.LocalAddr().String() }

func (t *Transport) Packets() <-chan node.Packet { return t.packets }

func (t *Transport) Stats() Stats {
	return Stats{QueueFull: t.queueFull.Load(), StreamsFull: t.streamsFull.Load(),
		StreamErrors: t.streamErrors.Load(), StreamPackets: t.streamPackets.Load(),
		ResolveErrors: t.resolveErrors.Load(), Unresolved: t.unresolved.Load(), ListenErrors: t.listenErrors.Load()}
}

// sends packet to address without blocking on the network; packet is not kept.
func (t *Transport) Send(address string, packet []byte) error {
	if t.ctx.Err() != nil {
		return errors.New("transport: closed")
	}
	if len(packet) > t.cfg.MaxStreamSize {
		return fmt.Errorf("transport: %d bytes, at most %d", len(packet), t.cfg.MaxStreamSize)
	}
	if len(packet) <= wire.MaxDatagramSize {
		return t.sendUDP(address, packet)
	}
	select {
	case t.streams <- struct{}{}:
	default:
		t.streamsFull.Add(1)
		return errors.New("transport: too many streams in flight")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		<-t.streams
		return errors.New("transport: closed")
	}
	t.wg.Add(1)
	go t.sendTCP(address, append([]byte(nil), packet...))
	return nil
}

func (t *Transport) sendUDP(address string, packet []byte) error {
	if addrPort, err := netip.ParseAddrPort(address); err == nil {
		_, err := t.udp.WriteToUDPAddrPort(packet, addrPort)
		return err
	}
	addrPort, err := t.resolve(address) // a DNS name
	if err != nil {
		t.unresolved.Add(1)
		return err
	}
	_, err = t.udp.WriteToUDPAddrPort(packet, addrPort)
	return err
}

func (t *Transport) sendTCP(address string, packet []byte) {
	defer t.wg.Done()
	defer func() { <-t.streams }()
	ctx, cancel := context.WithTimeout(t.ctx, t.cfg.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		t.streamErrors.Add(1)
		return
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetWriteDeadline(deadline)
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(packet)), uint32(len(packet)))
	if _, err := conn.Write(append(frame, packet...)); err != nil {
		t.streamErrors.Add(1)
	}
}

func (t *Transport) readUDP() {
	defer t.wg.Done()
	buf := make([]byte, 64<<10) // any datagram; the decoder rejects what is not a message
	for {
		n, from, err := t.udp.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			t.pauseAfter(err)
			continue
		}
		t.deliver(node.Packet{Data: append([]byte(nil), buf[:n]...), From: from.String()})
	}
}

func (t *Transport) acceptTCP() {
	defer t.wg.Done()
	for {
		conn, err := t.tcp.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			t.pauseAfter(err) // e.g. too many open files: retry instead of losing every later stream
			continue
		}
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			conn.Close()
			return
		}
		t.incoming[conn] = true
		t.wg.Add(1)
		t.mu.Unlock()
		go t.readTCP(conn)
	}
}

func (t *Transport) readTCP(conn net.Conn) {
	defer t.wg.Done()
	defer func() {
		t.mu.Lock()
		delete(t.incoming, conn)
		t.mu.Unlock()
		conn.Close()
	}()
	conn.SetReadDeadline(time.Now().Add(t.cfg.Timeout))
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.streamErrors.Add(1)
		return
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > uint32(t.cfg.MaxStreamSize) {
		t.streamErrors.Add(1)
		return
	}
	packet := make([]byte, size)
	if _, err := io.ReadFull(conn, packet); err != nil {
		t.streamErrors.Add(1)
		return
	}
	t.streamPackets.Add(1)
	t.deliver(node.Packet{Data: packet, From: conn.RemoteAddr().String()})
}

// counts a receive or accept error and waits briefly, so a persistent error does not spin.
func (t *Transport) pauseAfter(error) {
	t.listenErrors.Add(1)
	select {
	case <-time.After(50 * time.Millisecond):
	case <-t.ctx.Done():
	}
}

// never blocks: a full queue drops the packet, like a full socket buffer.
func (t *Transport) deliver(p node.Packet) {
	select {
	case t.packets <- p:
	default:
		t.queueFull.Add(1)
	}
}

// stops listening, waits for every goroutine and closes Packets. Safe to call more than once.
func (t *Transport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	t.cancel()
	err := errors.Join(t.udp.Close(), t.tcp.Close())
	for conn := range t.incoming {
		conn.Close()
	}
	t.mu.Unlock()
	t.wg.Wait()
	close(t.packets)
	return err
}
