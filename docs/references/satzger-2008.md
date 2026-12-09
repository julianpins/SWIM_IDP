# Satzger et al. (ARES 2008)

Satzger, Pietzowski, Trumler, Ungerer. *A Lazy Monitoring Approach for Heartbeat-Style Failure Detectors.* ARES 2008, pp. 404–409. [doi:10.1109/ARES.2008.51](https://doi.org/10.1109/ARES.2008.51) · `satzger2008lazy`


- Plugin for any heartbeat-style detector: application messages count as heartbeats, and explicit heartbeats are sent only when there is no application traffic. This generalizes the lazy detector of Fetzer, Raynal, Tronel (PRDC 2001), which saves up to 50% of messages.
- Basis for traffic-based (lazy) probing in SWIM (extension E1b).
