# SWIM Protocol Specification

Implement **SWIM+Inf.+Susp.** (paper Sections 3–4) with round-robin probe selection (Section 4.3). No Lifeguard or other extensions in the baseline. Architecture, simulation and determinism rules live in `CLAUDE.md`.

## Membership

Each entry holds: member ID, network address, Availability Zone, state and incarnation number.

| State | Meaning | Entered when |
|---|---|---|
| Alive | Considered responsive | Join, or a valid Alive update arrives (clears Suspect) |
| Suspect | Failed one probe round, not yet confirmed | Direct and indirect probes both fail |
| Dead | Declared failed | Suspicion timeout expires, or a Confirm arrives |
| Left | Left voluntarily | The member announced its leave |

Suspect members stay eligible for probing. Dead and Left members leave the active list, but their update may still need to be disseminated.

## Updates and incarnation

An update carries a member ID, a type (Alive, Suspect or Confirm) and an incarnation number.

- The incarnation starts at 0 on join. Only the member itself increments it.
- When a member receives Suspect about itself at its current incarnation, it increments and disseminates Alive.

Precedence (Section 4.2). Ignore any update that doesn't satisfy it:

| Incoming | Existing | Apply when |
|---|---|---|
| Alive(i) | Alive(j) | i > j |
| Alive(i) | Suspect(j) | i > j |
| Suspect(i) | Suspect(j) | i > j |
| Suspect(i) | Alive(j) | i >= j |
| Confirm(i) | Alive/Suspect(j) | always |
| Left(i) | Alive/Suspect/Dead(j) | always |

Nothing overrides Left. Left is our addition; see Decisions.

## Failure detection

Configurable parameters: `ProtocolPeriod`, `ProbeTimeout`, `IndirectProbeCount`, `SuspicionTimeout`. No universal defaults. Document whatever defaults are chosen.

Each protocol round:
1. Pick the target by round-robin. Send PING and wait up to `ProbeTimeout` for an ACK.
2. If no ACK arrives, send PING-REQ(target, probe ID) to `IndirectProbeCount` intermediaries. Each one PINGs the target and forwards any ACK back.
3. If no valid ACK arrives by the end of the round, mark the target Suspect, disseminate Suspect and start a local suspicion timer.
4. If the timer expires without a valid Alive, mark the target Dead and disseminate Confirm.

ACKs are bound to their probe, so a late or unrelated ACK never completes a different probe. The protocol must not rely on synchronized clocks. Several members can suspect the same target independently; resolve this through the precedence rules alone.

## Dissemination

- Piggyback updates on PING, PING-REQ and ACK only. Never send separate gossip packets.
- Keep a buffer with a local transmission count per update, and send the least-transmitted updates first.
- Cap the number of updates per message. Drop an update after `λ·log(n)` local transmissions, where `n` is the current group size.
- λ and the message-size limit are configurable.

## Probe target selection

Keep an ordered member list and traverse it sequentially. Insert new members at uniformly random positions, and shuffle the list after each full traversal. Keep selection behind its own interface so alternative strategies can be evaluated.

## Dynamic membership

- **Initial group:** every member starts with the full member list (all Alive, incarnation 0). See Decisions.
- **Join:** the joiner sends JoinReq to a known contact. The contact announces the joiner (Alive, disseminated) and replies with a JoinAck carrying its full view. See Decisions.
- **Leave:** a voluntary leave is announced before shutdown, and is represented separately from crash detection (state Left). See Decisions.
- **Restart:** a restarted process is a new member with a new ID, incarnation 0, joining through its contacts. See Decisions.

## Availability Zones

AZ is metadata only. Expose it to the simulator and the evaluation code. The baseline must not change probe selection, precedence, dissemination or suspicion based on AZ. AZ-aware behavior is a separate experimental extension. Candidate extensions are collected in `extensions.md`.

is ## Invariants

- A failed direct probe alone never leads to Dead. A failed indirect round leads to Suspect, not Dead.
- Only the member itself increments its incarnation. Stale updates never override newer ones, Confirm overrides Alive and Suspect, and Left overrides everything else.
- Late ACKs never complete unrelated probes.
- Every update eventually stops being retransmitted.
- Views may diverge temporarily. Correctness never depends on synchronized clocks.

## Required tests

- **Failure detection:** direct ACK; direct fails but indirect succeeds; both fail.
- **Suspicion:** Alive→Suspect, Suspect→Alive, Suspect→Dead on timeout, self-refutation by incarnation increment.
- **Updates:** precedence table, duplicate and outdated updates, concurrent suspicions, Confirm overriding.
- **Dissemination:** piggybacking on all three message types, prioritization, retransmission limit, eventual delivery under loss.
- **Network/faults:** loss, delay, reordering, duplication, partitions, crash and restart.

## Simulation checks

`simulation/check` runs many seeds with random faults (`TestSweep`). It only reads node views and the trace; the simulator does not depend on it.

Phase 1 injects crashes and restarts, leaves, partitions into two groups, loss bursts and duplication bursts. A duplicated message arrives a second time with its own delay. Phase 2 starts by healing partitions and setting loss and duplication to 0, and adds no faults.

Safety, after every event:
- **S1** An entry changes only as the precedence table allows.
- **S2** Dead changes only to Left, and Left is final.
- **S3** No node knows a higher incarnation for a member than the member itself.
- **S4** Dead at incarnation i only after some node has suspected that member at i for at least `SuspicionTimeout`.
- **S5** A node's view matches its `Changed` outputs (no silent changes).
- **S6** A member is Left only if it called Leave (no false leaves).

Liveness, by `B` after phase 2 starts:
- **L1** Every live node sees every stopped node it knows as Dead or Left. Crashed processes and processes that stopped after Rejoin or Leave count as stopped. Dead is accepted for a leaver because it can crash or be declared Dead before its Left arrives everywhere.
- **L2** Every live node knows every live node as Alive, at any incarnation. A pair where neither side sees the other as Alive is a known limitation (below): the sweep logs it instead of failing.
- **L3** No message sent after the deadline carries updates.

`B = (2n−1)·T + T + SuspicionTimeout + (2n−1)·T + (n−1)·T + (2n−1)·T + ⌈λ·ln n⌉·T + T`:
- a member is probed (round-robin bound, Section 4.3), suspected at the end of the period and declared Dead
- a falsely declared node probes a node that holds its Dead and receives the Dead notice
- it rejoins, with one attempt per contact, and probes every member, which introduces it
- the last updates use up their retransmissions, plus latency slack

`B` assumes no faults and no loss in phase 2, `2·LatencyMax < ProbeTimeout`, and `n ≤ MaxUpdatesPerMessage`.

Decisions:
- **Independent oracle.** The checker restates the precedence table from this document instead of calling the protocol's implementation. Checking the protocol against itself could never fail. When the table changes, both copies change.
- **Faults address processes.** Crash and Restart of `n3` hit n3's latest process (e.g. `n3#1` after a rejoin). Contacts are addresses: a JoinReq to `n3` reaches n3's latest process at delivery time, whichever process that is.
- **Protocol-internal invariants are unit-tested, not swept.** For example, a node never applies an update about itself. The sweep checks SWIM's externally visible behavior.

Known limitations of the baseline, found by the sweep:
- **Long partitions split the group permanently.** After a partition longer than `SuspicionTimeout`, each side holds the other as Dead and never probes it, so no Dead notice and no refutation crosses. The sweep keeps partitions below `SuspicionTimeout`.
- **Mutual ignorance.** Heavy loss (bursts up to 50%), partitions that end just before a suspicion expires, and rejoins can leave two live nodes that each hold the other as Dead or do not know it. Neither probes the other, and dissemination is finite, so nothing ever repairs the pair. Loss bursts are not capped; L2 logs such pairs instead of failing. About 0.1% of seeds hit this.

## Decisions

- **Initial group (project decision).** Members start with the full member list instead of joining one by one. The paper does not say how its experimental groups were formed. Starting complete keeps join time out of detection-time measurements.
- **Start offset (simulation).** Each member starts its first protocol period at a random offset in `[0, ProtocolPeriod)`, drawn from a seeded stream. Starting all members at once would synchronize every round, which real clusters do not do. The paper does not assume synchronized clocks (Section 3.1).
- **Restart identity (deviation: paper is silent).** The paper initializes incarnation to 0 on join and requires a confirmed member to drop out and rejoin (Section 4.2), but says nothing about restarts or identifiers. A restarted process therefore joins as a new member with a new ID (`<id>#<restart count>`) and incarnation 0. Reusing the old ID would let a still-circulating Confirm, which overrides Alive at any incarnation, remove the new process.
- **Updates about unknown members (paper is silent).** Any update about an unknown member is stored with its state and incarnation. Suspect or Confirm can arrive before a joiner's Alive because of reordering; storing keeps that information, and a stored Dead blocks a later stale Alive.
- **Dead entries are kept (tombstones).** A Dead member leaves the probe order but stays in the membership table, so a late Alive at an old incarnation cannot re-add it. The paper keeps recently failed members in a separate list (Section 4.1); expiring tombstones is left for later. The table grows by one entry per ID ever seen, which is bounded by nodes plus restarts.
- **Probe IDs.** One increasing counter per node, starting at 1 (0 means no probe open). An ACK completes the open probe only if both its probe ID and its sender match. It still counts after `ProbeTimeout`, until the period ends.
- **Indirect probing (paper is silent on these details).**
  - Intermediaries are up to `IndirectProbeCount` random non-Dead members other than the node itself and the target. If fewer are available, all of them are used.
  - An intermediary pings the target with its own probe ID from the same counter, so relayed Pings never collide with its own probe. It forwards the target's Ack to the requester as `Ack{requester's probe ID, Target: target}`.
  - The requester accepts a forwarded Ack only from one of the intermediaries it chose for that probe.
  - An intermediary drops its relay entry after one `ProtocolPeriod` (`RelayTimeout`). By then the requester's period has ended, and a later Ack would be useless. This keeps the relay table bounded.
- **Suspicion.**
  - A target is suspected at `PeriodEnd` if neither a direct nor a forwarded Ack arrived (paper step 3).
  - Every change to Suspect starts a timer of the fixed `Config.SuspicionTimeout`. The formula is still open.
  - The timer carries the suspected incarnation, and it declares Dead only if the member is still Suspect at that incarnation. A stale timer from before a refutation can therefore never kill a re-suspected member.
- **Gossip.**
  - **Retransmission limit.** Each update is sent at most `⌈RetransmitMultiplier · ln(n)⌉` times, and at least once. `n` is the number of non-Dead members, including self. The paper leaves λ and the log base open; the base only rescales λ.
  - **Message size.** Each message carries at most `MaxUpdatesPerMessage` updates. A byte limit follows once serialization exists.
  - **Order.** The least-transmitted updates go first, with ties broken by member ID.
  - **Buffer.** It holds at most one update per member. A newer update replaces the older one and resets its count. Dead updates are disseminated like any other.
  - **Refutation.** Suspect about self at the current incarnation or higher sets the incarnation to that value + 1 and enqueues Alive. Alive about self and stale suspicions are ignored. Dead about self emits `Rejoin` and stops the node; the environment starts a new process with a new ID (paper Section 4.2 requires a rejoin).
- **Observability.**
  - Every change to a member's entry in a node's view is emitted as a `Changed` output: member, previous and new state, incarnation, and whether the member was known before. It carries no timestamp; the environment adds one.
  - The initial member list emits nothing.
  - A refutation emits nothing at the refuting node. It becomes visible as Suspect → Alive in the views of the nodes that suspected it, which is all the detection metrics need.
  - The simulator stores the changes with the trace entry of the event that caused them, so they are part of the trace hash.
- **Ping from an unknown sender.** It is answered, but the sender is not added to the view. Members are added only through updates; the paper learns about members only through join announcements and dissemination.
- **Join (paper Section 3.2 uses one static coordinator; the rest is ours).**
  - The joiner tries its contacts in turn, one per `ProtocolPeriod` (`JoinTimeout`), until a JoinAck arrives.
  - Only a started member answers JoinReq. A member still joining has a partial view; answering would announce the joiner to almost nobody.
  - The JoinAck carries the contact's full view and no piggybacked gossip. The joiner applies the view under the precedence rules but does not gossip it, because it is no news to the group.
  - The joiner does not gossip its own Alive; the contact does, and the joiner introduces itself (below).
  - Members learned later are inserted into the probe order at random positions (Section 4.3).
- **Leave.** The paper only says that leaves are disseminated like joins and failures (Section 3.2).
  - `Leave()` enqueues `Left(self, incarnation)`. The node keeps running, so it keeps answering pings and is not suspected, until its Left has used up its retransmissions. It then stops and emits `Stopped`. A node that has not started, or has no active peer, stops at once.
  - While leaving, it neither refutes nor rejoins: an Alive would replace its Left in the buffer. It introduces itself to nobody.
  - Left members are not probed, not picked as intermediaries and get no notices. A process that left can come back only under a new ID, as after a restart.
  - **Left overrides Dead.** Both are final for membership, but without an order two nodes could keep different states for the same member forever (one Left, one Dead), so views would never converge on why it is gone. Left wins because only the member itself creates it, while Dead is an inference. With the order, all views converge on Left whenever its dissemination reaches them, the same guarantee as every other update.
- **Suspect and Dead notice (deviation).** Every message to a member that the node holds as Suspect or Dead carries that update, even after its gossip ran out. It may exceed `MaxUpdatesPerMessage` by one.
  - Suspect: the member refutes in its reply, so the prober un-marks it through the incarnation-checked Alive. This realizes the paper's rule that a successful ping of a suspected member un-marks it and spreads Alive (Section 4.2). Taken literally, that rule conflicts with the precedence table: the prober cannot raise the member's incarnation, so its Alive would not override Suspect at other members.
  - Dead: the member learns it was declared Dead and rejoins. The paper relies on gossip alone, so a falsely declared member that misses the finite Dead gossip would keep running and never rejoin.
- **Self-introduction (deviation).** Every message to a member that has not acked one of our direct probes yet carries our own Alive at our current incarnation. This applies to every member of a joiner's JoinAck view and to every member a node learns about after its initial view. The member is introduced once it acks a direct probe or is declared Dead.
  - Why: the paper's join relies on infection-style dissemination, which reaches all members only with high probability (Section 4.1). A member that misses it never learns about the joiner, even though the joiner keeps pinging it. The same happens with concurrent joins, where neither joiner is in the other's JoinAck view.
  - Members are still learned only through updates, never from a message's sender, so precedence and tombstones apply. A member that holds us as Dead ignores the Alive and replies with the Dead notice.
  - The notices add at most two updates beyond `MaxUpdatesPerMessage`.
  - A node still joining sends no notices: its view is gossip it overheard before joining, and a Dead notice based on it can make a live contact stop.

## Runtime

- **Wire format (`runtime/wire`, version 1).** A custom binary encoding: version byte, sender ID, kind, probe, target, then the updates (ID, state, incarnation). Integers are unsigned varints in their shortest form, so every packet has exactly one encoding. IDs are at most 255 bytes.
  - The sender ID travels in the packet, because a UDP source address is not a member ID.
  - Decoding validates every field and rejects trailing bytes. A malformed packet is dropped, never passed to the protocol. Fuzzed: every accepted packet re-encodes to the same bytes.
  - Why not JSON, gob, protobuf or msgpack: JSON is 3–4× larger, gob is Go-only and stream-oriented, protobuf needs code generation, msgpack is an external dependency. A hand-written format has explicit limits and no dependencies.
- **Datagram size.** At most 1400 bytes per UDP packet, which fits a common 1500-byte MTU. A larger message goes over TCP: in practice a JoinAck with the full view, or a message whose `MaxUpdatesPerMessage` updates plus notices have long IDs (`wire.MaxUpdateSize` bounds one update). The runtime counts such messages, so experiments can choose `MaxUpdatesPerMessage` to avoid them. The protocol does not see the difference.
- **Event loop (`runtime/node`).** One goroutine owns the protocol state and handles received packets, due timers, API requests (`Leave`, `Members`, `Stats`) and cancellation. Timers sit in a min-heap ordered by deadline, FIFO on ties as in the simulator; none is cancelled, because the protocol ignores stale timers. View changes go to an `OnEvent` callback with a wall-clock timestamp.
  - Packets that do not decode, claim our own ID or carry an ID without an address are dropped and counted (`Stats`), never passed to the protocol. A failed send counts like a lost packet.
  - The initial group (the simulator's full member list) starts at generation 0 and needs no join. A node outside it joins through its contacts, or starts a new group without any. After `Rejoin`, the node continues at the same address with the next generation and joins through its contacts, or through the initial group if it has none.
- **Transport (`runtime/transport`).** UDP and TCP listen on the same port. A message of at most 1400 bytes goes as one datagram; a larger one goes over a new TCP connection, one message per connection behind a 4-byte big-endian length. TCP sends run in background goroutines, at most `MaxStreams` at once, so the event loop never waits for the network.
  - Bounded everywhere: received packets wait in a queue of `QueueSize` and are dropped when it is full (like a full socket buffer); a TCP message is at most `MaxStreamSize` bytes, and one TCP send or receive takes at most `Timeout`. Drops and failures are counted.
  - No persistent connections: messages above a datagram are rare (JoinAcks), so a connection per message keeps the transport simple.
- **Change records (`record`).** The simulator (`swimsim -records`) and the runtime (`swimnode -records`) write every view change as one JSON line: kind, time, node, member, known, from, to, incarnation. Time is virtual nanoseconds since the start in the simulator and Unix nanoseconds in the runtime. One format lets one analysis pipeline read every environment. Each record is flushed at once, so a killed process loses nothing it reported.
- **Loopback test.** `runtime/loopback` runs real nodes on 127.0.0.1 and applies the simulator's L1 and L2 checks after `B`. Safety checks after every event and L3 stay simulation-only: real runs are not deterministic and have no global trace.
- **Authentication** is deferred (see Open decisions).
- **Node IDs carry the address.** A runtime ID is `host:port#generation`, e.g. `10.0.0.5:7946#1733840000123`. The runtime parses the address out of the ID, so every member learned through gossip is reachable without a lookup table, and the protocol stays unaware of addresses.
  - `host:port` is the address the node advertises, which may differ from the one it binds (NAT, containers). The host may be a DNS name.
  - The generation distinguishes processes at the same address: a restart takes the process start time in milliseconds, a rejoin the previous generation + 1. Members of the initial group start at generation 0; `swimnode` requires it explicitly (`-generation 0`), because a restart that reused it would revive the old ID and hide the crash.
  - Only senders with a generation are accepted: a plain `host:port` names an address (a contact), not a process.
  - A DNS name in an address is looked up in the background and cached for `ResolveTTL`, so the event loop never waits for DNS. Until the first result, sends to it fail like lost packets. This is the simulator's `<base>#<k>` with the address as the base.
  - A contact is given as a plain `host:port`. A JoinReq goes to whatever process runs there, as in the simulator.
  - Alternatives: an address book in the environment works only for static clusters (a host missing from a node's book stays unreachable there), and with DNS names it is a special case of this scheme. Gossiping the address in updates (memberlist, Serf) supports fully dynamic membership but puts network addressing into the protocol's updates; it can be added later behind the runtime's address resolution.

## Open decisions

Document and justify each of these before or during implementation:
- default period and timeout
- indirect probe count
- suspicion timeout formula
- values for `RetransmitMultiplier` and `MaxUpdatesPerMessage`
- membership scope across AZs
- **Message authentication.** The baseline trusts every received message: any sender can piggyback Alive or Dead about anyone. Admission control belongs in `runtime/` (e.g. an HMAC with a group key), not in the protocol. Deferred until the runtime works.

Never introduce behavior that neither the paper nor this document specifies without saying so.
