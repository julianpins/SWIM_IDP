# References
One short note per paper read. Keys match `report/references.bib`. PDFs go in `pdf/` (not committed).

- [van Renesse et al. (Middleware 1998)](vanrenesse-1998.md): gossip-style heartbeat failure detection.
- [Gupta et al. (PODC 2001)](gupta-2001.md): optimal failure detector load; theory behind SWIM.
- [Chen et al. (IEEE TC 2002)](chen-2002.md): QoS metrics for failure detectors; timeouts from estimated delay and loss.
- [SWIM (DSN 2002)](swim-2002.md): the protocol; our baseline.
- [Bertier et al. (DSN 2002)](bertier-2002.md): adaptive heartbeat detector, Chen plus Jacobson safety margin. *Not read in full.*
- [Satzger et al. (ARES 2008)](satzger-2008.md): lazy monitoring; application traffic replaces heartbeats. *Not read in full.*
- [Snyder et al. (PMBS 2014)](snyder-2014.md): SWIM for HPC storage, evaluated by discrete-event simulation.
- [Lifeguard (arXiv 2018)](lifeguard-2018.md): fewer false positives from slow members; candidate extension.
- [DSLabs (EuroSys 2019)](dslabs-2019.md): same handler model as our simulator, with model checking.
