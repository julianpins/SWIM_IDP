// swimnode runs one SWIM member on a real network.
//
//	swimnode -bind 10.0.0.1:7946 -initial-group 10.0.0.1:7946,10.0.0.2:7946 -generation 0 -records changes.jsonl
//	swimnode -bind 10.0.0.3:7946 -join 10.0.0.1:7946
//
// Members of the initial group start at generation 0, which must be given explicitly: a restarted process must
// not reuse it, or its old ID would answer again and the crash would go unnoticed. Restart with -join instead.
//
// SIGINT or SIGTERM leaves the group gracefully; a second signal exits at once. Flag defaults are for exploration,
// not experiments: experiment parameters belong in evaluation/configs/.
package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/julianpins/SWIM_IDP/record"
	"github.com/julianpins/SWIM_IDP/runtime/node"
	"github.com/julianpins/SWIM_IDP/runtime/transport"
)

// Flag defaults; the protocol ones match swimsim.
const (
	defaultBind                 = "127.0.0.1:7946"
	defaultPeriod               = time.Second
	defaultProbeTimeout         = 700 * time.Millisecond
	defaultSuspicionTimeout     = 5 * time.Second
	defaultIndirectProbeCount   = 3
	defaultRetransmitMultiplier = 3
	defaultMaxUpdatesPerMessage = 8

	defaultQueue         = 1024
	defaultMaxStreams    = 16
	defaultMaxStreamSize = 16 << 20
	defaultStreamTimeout = 2 * time.Second
	defaultResolveTTL    = 30 * time.Second
	defaultLeaveTimeout  = 5 * time.Second
)

type options struct {
	node         node.Config
	transport    transport.Config
	records      string
	leaveTimeout time.Duration
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "swimnode:", err)
		os.Exit(1)
	}
}

func parse(args []string, now time.Time) (options, error) {
	fs := flag.NewFlagSet("swimnode", flag.ContinueOnError)
	var o options
	fs.StringVar(&o.transport.Bind, "bind", defaultBind, "host:port to listen on (UDP and TCP)")
	advertise := fs.String("advertise", "", "host:port other members reach this node at (default: -bind)")
	generation := fs.Uint64("generation", 0, "generation in the node ID (default: start time in ms)")
	initialGroup := fs.String("initial-group", "", "comma-separated addresses of the initial group, this node included; needs -generation 0")
	join := fs.String("join", "", "comma-separated contact addresses to join through")
	fs.Uint64Var(&o.node.Seed, "seed", 0, "random seed (default: random, logged)")
	fs.StringVar(&o.records, "records", "", "write membership changes as JSON lines to this file (- for stdout)")
	fs.DurationVar(&o.leaveTimeout, "leave-timeout", defaultLeaveTimeout, "how long a graceful leave may take")

	fs.DurationVar(&o.node.Protocol.ProtocolPeriod, "period", defaultPeriod, "protocol period")
	fs.DurationVar(&o.node.Protocol.ProbeTimeout, "probe-timeout", defaultProbeTimeout, "direct probe timeout")
	fs.DurationVar(&o.node.Protocol.SuspicionTimeout, "suspicion", defaultSuspicionTimeout, "suspicion timeout")
	fs.IntVar(&o.node.Protocol.IndirectProbeCount, "indirect", defaultIndirectProbeCount, "indirect probe count k")
	fs.IntVar(&o.node.Protocol.RetransmitMultiplier, "lambda", defaultRetransmitMultiplier, "retransmit multiplier λ")
	fs.IntVar(&o.node.Protocol.MaxUpdatesPerMessage, "max-updates", defaultMaxUpdatesPerMessage, "updates per message")

	fs.IntVar(&o.transport.QueueSize, "queue", defaultQueue, "received packets waiting for the node")
	fs.IntVar(&o.transport.MaxStreams, "max-streams", defaultMaxStreams, "concurrent outgoing TCP sends")
	fs.IntVar(&o.transport.MaxStreamSize, "max-stream-size", defaultMaxStreamSize, "largest message over TCP, bytes")
	fs.DurationVar(&o.transport.Timeout, "stream-timeout", defaultStreamTimeout, "timeout of one TCP send or receive, or one DNS lookup")
	fs.DurationVar(&o.transport.ResolveTTL, "resolve-ttl", defaultResolveTTL, "how long a resolved DNS name is used")
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		return options{}, fmt.Errorf("unexpected arguments %q", fs.Args())
	}

	o.node.Address = *advertise
	if o.node.Address == "" {
		host, _, err := net.SplitHostPort(o.transport.Bind)
		if err != nil {
			return options{}, fmt.Errorf("-bind: %w", err)
		}
		if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
			return options{}, errors.New("-bind listens on all interfaces: set -advertise")
		}
		o.node.Address = o.transport.Bind
	}
	o.node.InitialGroup = list(*initialGroup)
	o.node.Contacts = list(*join)
	generationSet := false
	fs.Visit(func(f *flag.Flag) { generationSet = generationSet || f.Name == "generation" })
	o.node.Generation = uint64(now.UnixMilli())
	if generationSet {
		o.node.Generation = *generation
	}
	if len(o.node.InitialGroup) > 0 && (!generationSet || o.node.Generation != 0) {
		return options{}, errors.New("-initial-group needs -generation 0; restart a member with -join")
	}
	return o, nil
}

func list(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func randomSeed() (uint64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

func run(ctx context.Context, args []string, log io.Writer) error {
	o, err := parse(args, time.Now())
	if err != nil {
		return err
	}
	if o.node.Seed == 0 {
		if o.node.Seed, err = randomSeed(); err != nil {
			return err
		}
	}
	records, closeRecords, err := openRecords(o.records)
	if err != nil {
		return err
	}
	defer closeRecords()
	o.node.OnEvent = func(e node.Event) {
		if records == nil {
			return
		}
		if err := records.Write(record.FromChange(e.At.UnixNano(), e.Node, e.Change)); err != nil {
			fmt.Fprintln(log, "swimnode: writing a record:", err)
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tr, err := transport.Listen(ctx, o.transport)
	if err != nil {
		return err
	}
	defer tr.Close()
	n, err := node.New(o.node, tr)
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "swimnode: %s listening on %s, seed %d\n", node.ID(o.node.Address, o.node.Generation), tr.Address(), o.node.Seed)

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	result := make(chan error, 1)
	go func() { result <- n.Run(ctx) }()

	select {
	case err = <-result:
	case <-signals:
		err = leave(n, o.leaveTimeout, signals, cancel, result)
	}
	printStats(log, n, tr)
	return err
}

// leaves gracefully; a second signal or the timeout cancels the node instead.
func leave(n *node.Node, timeout time.Duration, signals <-chan os.Signal, cancel context.CancelFunc, result <-chan error) error {
	leaveCtx, stop := context.WithTimeout(context.Background(), timeout)
	defer stop()
	left := make(chan error, 1)
	go func() { left <- n.Leave(leaveCtx) }()
	select {
	case err := <-left:
		if err != nil {
			cancel()
			<-result
			return fmt.Errorf("leave: %w", err)
		}
		return <-result
	case <-signals:
		cancel()
		<-result
		return errors.New("interrupted while leaving")
	}
}

func printStats(log io.Writer, n *node.Node, tr *transport.Transport) {
	fmt.Fprintf(log, "swimnode: transport %+v\n", tr.Stats())
	if stats, err := n.Stats(context.Background()); err == nil {
		fmt.Fprintf(log, "swimnode: node %+v\n", stats)
	}
}

func openRecords(path string) (*record.Writer, func(), error) {
	switch path {
	case "":
		return nil, func() {}, nil
	case "-":
		return record.NewWriter(os.Stdout), func() {}, nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	return record.NewWriter(f), func() { f.Close() }, nil
}
