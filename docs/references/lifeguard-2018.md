# Lifeguard (arXiv 2018)

Dadgar, Phillips, Currey. *Lifeguard: Local Health Awareness for More Accurate Failure Detection.* arXiv:1707.00788. [arXiv](https://arxiv.org/abs/1707.00788) · `dadgar2018lifeguard`

- Most SWIM false positives come from slow members that miss Acks and refute too late, not from the suspected member.
- Slow members stretch their own timeouts, and suspicion timeouts shrink as independent confirmations arrive: more than 50x fewer false positives. Used in HashiCorp memberlist.
