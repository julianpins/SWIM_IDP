# SWIM_IDP

A reusable Go implementation of SWIM (Das, Gupta, Motivala 2002), evaluated through deterministic simulation and real-network benchmarks, and integrated into SeaweedFS for comparison against its heartbeat mechanism.

Protocol semantics and project decisions: [docs/protocol/protocol-specification.md](docs/protocol/protocol-specification.md). Repository layout and rules: [CLAUDE.md](CLAUDE.md).

## Status

`protocol/` implements SWIM+Inf.+Susp.: round-robin probing, indirect probing, suspicion, gossip and refutation, plus join, rejoin and voluntary leave. `simulation/` runs it deterministically, and `runtime/` runs it on a real network (UDP, with TCP for large messages). The SeaweedFS integration is not implemented yet.

## SeaweedFS

SeaweedFS 4.57 is pinned as a git submodule in `seaweedfs/upstream/` (commit `7ccf7ed`). It is never edited in place. Fetch it with:

```sh
git submodule update --init --depth 1 seaweedfs/upstream
```

It is a separate Go module, so `go test ./...` in this repository does not build it.

## Build and test

```sh
go test ./...
```

`TestSweep` runs 100 seeds with random crashes, restarts, leaves, partitions, loss and duplication bursts. It checks the safety invariants after every event, and liveness once the faults stop (`simulation/check/`, see "Simulation checks" in the spec). A failure prints the seed, the faults and the membership changes; seeds that hit a known baseline limitation are logged (`-v`).

```sh
go test ./simulation/check -run TestSweep -sweep-seeds 10000   # long run
go test ./simulation/check -run TestSweep -sweep-seed 42 -v    # one seed
```

`runtime/loopback` runs six real nodes on 127.0.0.1, crashes one, lets one leave, and applies the same liveness checks (about 6 s). `go test -short ./...` skips it.

## Run real nodes

```sh
go run ./cmd/swimnode -bind 127.0.0.1:7001 -initial-group 127.0.0.1:7001,127.0.0.1:7002 -generation 0 -records n1.jsonl
go run ./cmd/swimnode -bind 127.0.0.1:7002 -initial-group 127.0.0.1:7001,127.0.0.1:7002 -generation 0 -records n2.jsonl
go run ./cmd/swimnode -bind 127.0.0.1:7003 -join 127.0.0.1:7001
```

Node IDs are `host:port#generation`. Members of the initial group start at generation 0, which must be given explicitly; restart a crashed member with `-join`, never with `-initial-group`, or its old ID would answer again and the crash would go unnoticed. Ctrl-C leaves the group gracefully; a second Ctrl-C or `kill -9` is a crash. `-records` writes membership changes as JSON lines, in the same format as `swimsim -records`.

## Run a simulation

```sh
go run ./cmd/swimsim -nodes 5 -seed 1 -until 30s -crash n3@2s -leave n4@5s -changes-only
```

`go run ./cmd/swimsim -help` lists all flags. The defaults are for exploration, not experiments.

To animate a run (up to 10 nodes) as a standalone HTML page, using only the Python standard library:

```sh
go run ./cmd/swimsim -nodes 6 -crash n3@2s -json | python3 scripts/trace_animation.py - -o trace.html
```

If `go` is the snap launcher, redirecting its output to a file (`> trace.json`) fails with `bad file descriptor`. Pipe it as shown above, or build a binary first with `go build -o bin/swimsim ./cmd/swimsim`.

By default, the animation stretches every flight to at least `--min-flight` (0.15 periods), so a Ping and its Ack can overlap on screen. To show the real flight times, raise the latency, pass `--min-flight 0`, and scale the timeouts so that `2 × latency-max < probe-timeout` and `probe-timeout + 4 × latency-max < period`:

```sh
go run ./cmd/swimsim -nodes 6 -crash n3@4s -until 40s \
  -period 2s -probe-timeout 700ms -suspicion 10s \
  -latency-min 200ms -latency-max 300ms -json \
| python3 scripts/trace_animation.py - -o trace.html --min-flight 0
```

These latencies are only for visualization, not for experiments.
