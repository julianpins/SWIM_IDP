# Scalable and Efficient Failure Detectors (PODC 2001)

Gupta, Chandra, Goldszmidt. *On Scalable and Efficient Distributed Failure Detectors.* PODC 2001, pp. 170–179. [doi:10.1145/383962.384010](https://doi.org/10.1145/383962.384010) · `gupta2001scalable`

- Defines the optimal network load for a failure detector given a required detection time and false-positive probability; heartbeating misses this optimum by a factor that grows with group size.
- Randomized probing (ping a random member, then k indirect pings) gets close to the optimum independently of group size. This is the theory behind SWIM's failure detector.
