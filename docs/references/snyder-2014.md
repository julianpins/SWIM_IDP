# Epidemic Fault Detection in HPC Storage (PMBS 2014)

Snyder, Carns, Jenkins, Harms, Ross, Mubarak, Carothers. *A Case for Epidemic Fault Detection and Group Membership in HPC Storage Systems.* PMBS @ SC14, LNCS 8966, pp. 237–248. [doi:10.1007/978-3-319-17248-4_12](https://doi.org/10.1007/978-3-319-17248-4_12) · `snyder2014epidemic`

- Proposes SWIM instead of heartbeats and consensus for group membership in HPC storage systems.
- Picks parameters from SWIM's analytical model, then checks them in a discrete-event simulation, including lossy networks. Closest prior work to our SeaweedFS comparison.
