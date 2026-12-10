# Design notes

Why zipftrace works the way it does. For the theory behind the generator (Zipf
distribution, sampling, permutation, determinism) see [HOW_IT_WORKS.md](HOW_IT_WORKS.md);
for usage see the [README](../README.md).

## What `-permute=false` does

A Zipf distribution first decides **how popular each rank is** (rank 1 is the
hottest, rank 2 the next, ...). The generator then has to turn ranks into key IDs:

- `-permute=true` (default): a seeded random permutation maps ranks to keys, so the
  hot keys are spread over the whole key range (key 4,211 might be the hottest,
  key 87 the second hottest).
- `-permute=false`: rank *r* is simply key `first-key + r - 1`. **Key 1 is the
  hottest, key 2 the second hottest**, and so on; the hot keys are neighbours.

Neighbouring hot keys are usually unrealistic and distort results whenever
adjacent IDs share something: a database page or cache line, a shard under range
partitioning, a parent entity with shared children. Keep the default unless you
*want* that effect (for example to test a range-partitioned hot shard) or want to save
8 bytes of memory per key. See [`results/06-no-permute`](../results/06-no-permute).

## Why a stride?

The `codes` format stores one integer per request: `code = key * stride + opIndex`.
That is about 6-8 bytes per request instead of 25+ bytes for a JSON object, which
matters when a k6 test keeps the whole trace in memory (`SharedArray`). To get both
numbers back, the stride must be at least the number of operations; by default it
equals the number of operations, so `stride` is `3` for three operations.
Set `-stride` explicitly only if you want a fixed constant, for example `-stride 10`
to leave room for operations you may add later without changing the decoding.
The value in use is always in the metadata (`effective_stride`) and the Python API
reads it from there.

## Why SHA-256?

SHA-256 is a cryptographic hash function: it turns a file of any size into a
fixed 64-hex-character fingerprint. Change one byte of the trace and the
fingerprint changes completely. Storing it in the metadata lets you

- **prove** that every configuration you measured replayed the *same* trace (put the hash next to your results);
- **detect** a corrupted, truncated or accidentally edited trace (`zipftrace.load` checks it);
- **cite** a trace unambiguously in a paper or thesis, and
- **notice** if a different Go version or a changed generator produces a different file.

It is a fingerprint, not encryption, and nothing is secret. A simpler checksum
(CRC32) would catch accidents; SHA-256 is used because it is the standard,
collision-resistant choice and available everywhere (`sha256sum`, Python
`hashlib`, k6 `crypto`, PowerShell `Get-FileHash`).

## How this differs from other Zipf generators

| Generator | Range of `s` | Key range | Exact? | Memory |
|---|---|---|---|---|
| Go `math/rand.Zipf` | `s > 1` only | `0 ... imax` | yes (rejection inversion) | O(1) |
| NumPy `Generator.zipf` | `a > 1` only | `1 ... infinity` (you must truncate) | yes, on the infinite range | O(1) |
| YCSB `ZipfianGenerator` (Gray et al. 1994) | `0 < theta < 1`; `theta = 1` is not possible in the formula | `min ... max` | approximation of Zipf | O(1) after computing the normalisation constant |
| **zipftrace** | any `s >= 0` | `first-key ... first-key+keys-1` | exact finite Zipf | O(keys) |

The common YCSB default `0.99` cannot be produced with Go's or NumPy's built-in
Zipf (they require an exponent above 1), which is why this tool inverts an explicit
table: it is exact for every `s >= 0` and for a bounded number of keys, at the cost
of memory proportional to the number of keys (about 32 bytes per key, see
[Memory use](#memory-use)).

## Memory use

Memory grows linearly with the number of keys (`-keys`) and does not depend on the
length of the trace, which is streamed to the output. At its peak the generator holds
four tables with one 8-byte entry per key:

| Table | Type | Per key | Needed for |
|---|---|---|---|
| cumulative Zipf table | `float64` | 8 B | drawing a rank (binary search) |
| rank → key permutation | `int64` | 8 B | scattering hot keys (not allocated with `-permute=false`) |
| hit counter per rank | `int64` | 8 B | the statistics in the metadata |
| sorted frequencies | `int64` | 8 B | `distinct_keys` and the `top*_share` fields, built after the trace is written |
| **Peak** | | **32 B** | 24 B with `-permute=false` |

The first three tables exist during the whole run (24 B per key); the fourth is
allocated only at the end, while computing the statistics, and raises the peak to
32 B per key. Examples:

| `-keys` | Peak memory |
|---|---|
| 1,000,000 | ~32 MB |
| 10,000,000 | ~320 MB |
| 1,000,000,000 (maximum) | ~32 GB |

The trace itself is identical whatever the memory use: the statistics are computed
after all requests have been drawn.

## How this differs from YCSB

[YCSB](https://github.com/brianfrankcooper/YCSB) (Yahoo! Cloud Serving Benchmark) is a
benchmarking *framework* with database client bindings and the standard workloads A-F.
zipftrace is a *trace generator*: it produces a file and does not talk to any system.

| | YCSB | zipftrace |
|---|---|---|
| What it is | A benchmark that runs against a database through client bindings | A generator of request files that any load tool can replay |
| Requests | Drawn live by each client thread | Generated once into a file and replayed |
| Reproducibility | Same workload definition, but a different request sequence on every run | Same file = same requests, with a SHA-256 to prove it |
| Key popularity | `zipfian` (a scrambled Zipfian, see below), `latest`, `uniform`, `hotspot`, ... | exact Zipf over your key range, hot keys scattered by default |
| Operations | Fixed set: read, update, insert, scan, read-modify-write | Any names and weights; you decide what they mean |
| Target | Database operations | Anything: HTTP APIs, caches, ... (e.g. via k6) |
| Comparable with published numbers | Yes, it is the de facto standard | No |

Notes on YCSB's Zipfian workloads: they use a *scrambled* Zipfian generator that draws from a Zipfian over 10^10 items, hashes the
result with 64-bit FNV and takes it modulo the number of keys. Hash collisions merge
the popularity of different items, so the real key frequencies are only approximately
Zipf over your key range. Check the YCSB source if the exact behaviour matters for your work.

## Why Go?

Go is a good fit here: it compiles to one static executable per platform (easy to
ship and to bundle in Python wheels), cross-compiles from any machine, is fast enough
to write tens of millions of requests in a few seconds, has testing built in, and
the sequence of `rand.NewSource(seed)` is one Go keeps stable. A Python/NumPy
version would be shorter but needs an interpreter, is slower for very large traces,
and NumPy's `Generator` does not promise the same random stream across releases.
Rust would be faster but is more work for no visible gain here, since the generator is
not the bottleneck of a load test.

## Reproducibility

A trace is determined by the **parameters**, the **generator version** and the **Go
toolchain's `math/rand` and `math.Pow`**. The generator only uses `rand.NewSource`
(whose sequence Go keeps stable), basic floating-point arithmetic and `math.Pow`,
so output is expected to be identical on all platforms. It has been verified on one platform
only, so compare the SHA-256 in the metadata if you generate a trace on different machines. The
metadata also records the Go version for this reason.

If you change the drawing procedure (the order of draws, how the operation is chosen,
the permutation), the same parameters give a different trace and old results are no
longer directly comparable. Bump `GeneratorVersion` in `zipftrace.go` and regenerate
`results/` with `sh scripts/run_examples.sh`. A test regenerates every committed example from its
metadata and fails if the SHA-256 changes.
