# Stockfish worker scheduling benchmark

We measured whether interleaving three games on a worker reduces the benefit of Stockfish's transposition table compared with finishing each game before starting the next. A shared queue shows how dynamic assignment affects wall time.

## Setup

| Environment | Details |
| --- | --- |
| CPU | Intel Core i5-1235U, 10 cores and 12 logical CPUs |
| CPU affinity | Logical CPUs 0, 2, and 4 |
| RAM | 7.48 GiB visible to Linux |
| OS | Linux Mint 22.1, kernel 6.8.0-147-generic, x86-64 |
| Stockfish | 19, `x86-64-avxvnni` build compiled with g++ 15.2.0 |

Nine completed games yielded 303 FENs per run after the first eight full moves were skipped. Each configuration ran three times at depths 14 and 18. Each run used three persistent Stockfish processes with one thread and 32 MB of hash per process. MultiPV was 1. Engine state reset before each run, and each process kept its hash throughout the run.

- **Shared queue** interleaves positions across all nine games and lets any available worker take the next position.
- **Mixed affinity** assigns three games to each worker and rotates among those games after each position.
- **Sequential affinity** uses the same game assignments and finishes one game before starting the next.

## Results

Each row shows the median of three runs. Wall time excludes engine startup and shutdown. Busy time is the fraction of available worker time spent evaluating. Hashfull is Stockfish's median occupancy reading in per mille. Peak PSS is sampled proportional memory for the runner and all three engines.

| Depth | Strategy | Wall time (s) | Nodes | Aggregate NPS | Workers busy | Hashfull (‰) | Peak PSS (MiB) |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 14 | Shared queue | 10.320 | 16,355,473 | 1,584,843 | 99.5% | 14 | 636.6 |
| 14 | Mixed affinity | 10.337 | 14,974,441 | 1,448,609 | 67.2% | 12 | 636.4 |
| 14 | Sequential affinity | 10.162 | 14,915,210 | 1,467,692 | 65.0% | 13 | 636.2 |
| 18 | Shared queue | 106.028 | 131,085,796 | 1,236,334 | 99.8% | 64 | 636.8 |
| 18 | Mixed affinity | 106.085 | 123,485,253 | 1,164,023 | 89.5% | 60 | 636.7 |
| 18 | Sequential affinity | 108.672 | 125,002,527 | 1,150,272 | 87.8% | 60 | 636.9 |

All 18 runs completed with zero failed, timed-out, or unexpected searches. Agreement is reported for same-round pairs across 299 nonterminal positions. Score deltas use positions where both evaluations were in centipawns.

| Depth | Pair | Best-move agreement | Median absolute score difference | p95 absolute score difference |
| ---: | --- | ---: | ---: | ---: |
| 14 | Mixed / sequential affinity | 80.60% | 12 cp | 78 cp |
| 14 | Shared queue / mixed affinity | 78.93% | 12 cp | 81 cp |
| 14 | Shared queue / sequential affinity | 78.93% | 12 cp | 84 cp |
| 18 | Mixed / sequential affinity | 86.29% | 11 cp | 57 cp |
| 18 | Shared queue / mixed affinity | 82.61% | 11 cp | 66 cp |
| 18 | Shared queue / sequential affinity | 81.61% | 10 cp | 65 cp |

## Findings

- Interleaving three games per worker showed little impact on search nodes. Mixed affinity used about **0.4% more nodes at depth 14** and **1.2% fewer at depth 18** than sequential affinity. The faster strategy changed across repetitions at both depths.
- Both affinity strategies used about **5–9% fewer nodes** than the shared queue. The shared queue kept workers almost fully occupied, and median wall times stayed within **2.5%** across strategies at each depth.
- The benchmark covered nine games and three repetitions per configuration. Evaluation agreement measures how much searches changed with scheduling. The experiment did not establish which evaluations were more accurate.
