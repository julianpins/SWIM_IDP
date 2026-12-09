# Gossip-Style Failure Detection (Middleware 1998)

van Renesse, Minsky, Hayden. *A Gossip-Style Failure Detection Service.* Middleware '98, pp. 55–70. [doi:10.1007/978-1-4471-1283-9_4](https://doi.org/10.1007/978-1-4471-1283-9_4) · `vanrenesse1998gossip`

- Each member gossips its table of heartbeat counters to a random member; a member whose counter stops increasing for a timeout is declared failed.
- Messages carry the whole table, so size grows with the group. This is the heartbeat-gossip design SWIM compares against.
