package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"
)

var errUnresolved = errors.New("transport: address not resolved yet")

// a DNS name's last resolution; one entry per name ever sent to, so bounded by the members seen.
type resolution struct {
	addr     netip.AddrPort
	resolved bool
	expires  time.Time
	pending  bool // a lookup is running
}

// the address for a DNS name without blocking: lookups run in the background and the last result is used
// until a newer one arrives. Before the first result, sends fail like lost packets.
func (t *Transport) resolve(address string) (netip.AddrPort, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r, ok := t.names[address]
	if !ok {
		r = &resolution{}
		t.names[address] = r
	}
	if !r.pending && !time.Now().Before(r.expires) && !t.closed {
		r.pending = true
		t.wg.Add(1)
		go t.lookup(address, r)
	}
	if !r.resolved {
		return netip.AddrPort{}, errUnresolved
	}
	return r.addr, nil
}

func (t *Transport) lookup(address string, r *resolution) {
	defer t.wg.Done()
	addr, err := t.lookupOnce(address)
	t.mu.Lock()
	defer t.mu.Unlock()
	r.pending = false
	if err != nil {
		t.resolveErrors.Add(1)
		r.expires = time.Now().Add(t.cfg.Timeout) // retry soon; keep the last good address meanwhile
		return
	}
	r.addr, r.resolved, r.expires = addr, true, time.Now().Add(t.cfg.ResolveTTL)
}

func (t *Transport) lookupOnce(address string) (netip.AddrPort, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return netip.AddrPort{}, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return netip.AddrPort{}, err
	}
	ctx, cancel := context.WithTimeout(t.ctx, t.cfg.Timeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.AddrPort{}, err
	}
	if len(ips) == 0 {
		return netip.AddrPort{}, errors.New("transport: no addresses for " + host)
	}
	return netip.AddrPortFrom(ips[0].Unmap(), uint16(port)), nil
}
