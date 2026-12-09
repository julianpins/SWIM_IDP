# Extensions and topology variants (candidates)

Ideas from the supervisor discussion (2026-12). Nothing is decided yet. Each extension must be separate, named and configurable. The baseline (SWIM+Inf.+Susp., round-robin) stays unchanged. Paper notes are in `docs/references/`. Works marked *(unverified)* have not been read yet.

## Is there a topology-aware SWIM?

No published one was found. The closest work:
- **[Lifeguard](../references/lifeguard-2018.md)** adapts timeouts to the prober's local health, not to topology.
- **Rapid** (Suresh et al. 2018) *(unverified)* lets K observers monitor each node.
- **Topology-aware hierarchical membership** (Chu et al. 2005) *(unverified)* and **HiScamp** (Ganesh et al. 2002) *(unverified)* group nodes by topology, but not on top of SWIM.
- **Consul** runs one SWIM pool per datacenter plus a separate pool across datacenters.

A topology-aware SWIM would combine:
- per-link timing (E1);
- probing and gossip scoped by topology (E2, E3);
- partial membership state (E5).

## Candidates

- **E1. Latency-adaptive timeouts.** The probe timeout per target comes from its measured RTT: `SRTT + k·RTTVAR`, clamped to below `ProtocolPeriod`. It is based on [Chen et al.](../references/chen-2002.md), who derive the heartbeat interval and timeout from QoS targets and estimated delay and loss, and on [Bertier et al.](../references/bertier-2002.md), who add a Jacobson safety margin. *Needs an architecture decision:* the protocol has no time. The environment would pass a monotonic `now` with every input, so the protocol stays a pure state machine.
- **E1b. Lazy probing.** Skip probing j if a message from j arrived recently. Based on [Satzger et al.](../references/satzger-2008.md), which generalizes Fetzer et al. (PRDC 2001). The savings come mainly from application traffic, e.g. SeaweedFS RPCs.
  - *Caveat:* a message from j proves only the link j→i.
  - *Caveat:* fewer probes also mean less piggybacked gossip.
- **E2. Neighbor-based probing.** Each node probes only K neighbors instead of all members. Memory drops from O(n) to O(K). Risk: a node whose K observers fail together, for example in one AZ, is never detected. Observers must therefore be spread across AZs.
- **E3. AZ hierarchy.**
  - Each node keeps a full table of its own AZ, plus a table of all AZs with r representatives each.
  - SWIM with short timeouts runs inside an AZ. Representatives probe each other across AZs with longer timeouts and gossip AZ summaries.
  - Failure model: local links are reliable. Failure probability across AZs and regions grows with the number of links. A whole AZ can fail at once.
  - This resolves the open decision "membership scope across AZs".
- **E4. Hybrid SWIM + central heartbeat.** SWIM inside an AZ. Representatives send heartbeats to the SeaweedFS master, which replaces per-server heartbeats across AZs. SWIM stays advisory.
- **E5. Storage.** Not every node needs every member. A volume server needs its replica peers and the master.
  - Options: E2 and E3 partial tables, expiring tombstones, gossip buffers per scope.
  - Memory per node: baseline O(n), E3 O(n/#AZ + #AZ·r), E2 O(K).

## Metrics (one result schema for all variants)

- **Time to detection:** crash → first Suspect, → first Dead, → all relevant views agree. Follows `T_D` in Chen et al.
- **Accuracy:** false suspicions and false Deads per node-hour, and their duration. Follows `T_MR` and `T_M` in Chen et al.
- **Message overhead:** messages and bytes per node per period, split into intra-AZ and cross-AZ.
- **Memory:** bytes of protocol state per node as a function of n.
- **Completeness:** fraction of crashes ever detected. It matters for E2 and E3.

"Relevant" means all members or only those in scope. Every result states which.

## Order

1. **Prerequisites.** Finish the baseline evaluation. Then add a topology model to the simulator:
   - node → AZ → region;
   - latency and loss per link class;
   - correlated AZ failures;
   - message, byte and memory counters.

   The network currently has a single uniform latency range.
2. **E1.** Smallest protocol change. Decide the `now` input first, then compare with the baseline and Lifeguard.
3. **E3.** First AZ-aware selection and timeouts with full membership, then partial membership (E3 + E5).
4. **E2.** Builds on E3's probe-selection interface and scoped gossip. It weakens completeness.
5. **E4, E1b.** After the SeaweedFS integration, because they need the real master heartbeat and real application traffic.

Each step needs a section in `protocol-specification.md`, unit tests, replayable simulation scenarios and multi-seed experiments.
