# How zipftrace works

This document explains the ideas behind zipftrace: what a trace is, how keys and
operations are drawn, and why the output is reproducible. For usage see
[README.md](../README.md).

## 1. What a trace is

A load test sends requests to a system. In most real systems the requests are
not spread evenly: a few items (popular products, hot accounts, trending posts)
receive most of the traffic, while most items are requested rarely.

zipftrace produces a **trace**: a fixed sequence of requests

```
(key_1, op_1), (key_2, op_2), ..., (key_L, op_L)
```

where each **key** identifies an item (for example an entity ID) and each
**operation** says what to do with it (for example `read` or `write`). The trace
is generated once and then replayed by a load-testing tool, so every test run
sends exactly the same requests in the same order.

## 2. Key popularity: the Zipf distribution

Keys are ranked by popularity: rank 1 is the most popular key, rank 2 the second
most popular, and so on up to rank *n* (the number of keys). Under a **Zipf
distribution** with exponent *s*, the probability of rank *k* is

```
P(k) = (1 / k^s) / H(n, s)        where   H(n, s) = Σ_{i=1..n} 1 / i^s
```

*H(n, s)* is the normalising constant (the generalised harmonic number) that makes
all probabilities sum to 1.

The exponent *s* controls the **skew**:

| *s* | Behaviour |
|---|---|
| `0` | uniform: every key is equally likely |
| `0.5 - 0.9` | mild skew |
| `≈ 1` | classic Zipf: rank 2 gets half the traffic of rank 1, rank 10 a tenth |
| `> 1` | strong skew: a handful of keys dominate |

The expected share of the hottest key is simply `1 / H(n, s)`. For example, with
*n* = 1000 keys and *s* = 1.1, *H* ≈ 5.55, so the hottest key should receive about
18 % of all requests. zipftrace reports the observed value in its metadata, so
this can be checked.

Because the distribution is skewed, a trace usually does **not** touch every key:
with 1000 keys and 10 000 requests at *s* = 1.1, only about 850 distinct keys appear.

## 3. Drawing a rank: inverse transform sampling

To draw a rank with the probabilities above, zipftrace uses **inverse transform
sampling** on the cumulative distribution:

```
C(k) = Σ_{i=1..k} 1 / i^s          (k = 1..n, so C(n) = H(n, s))
```

1. Draw a uniform random number *u* in `[0, C(n))`.
2. Return the smallest rank *k* with `C(k) >= u`.

Each rank *k* owns an interval of length `1 / k^s` on the line `[0, C(n))`, so it is
chosen with exactly probability *P(k)*. The table *C* is computed once; finding *k*
is a binary search, so each draw costs `O(log n)`.

This method is **exact** for every *s* ≥ 0, including *s* = 0 and *s* ≤ 1, where some
other Zipf generators only approximate the distribution or are undefined.

## 4. From rank to key: the permutation

Ranks are not key IDs. If rank 1 simply became key 1, rank 2 key 2, and so on, all
hot keys would be neighbours. Many systems store neighbouring keys together (the
same database page, cache line, partition or shard), so the test would measure an
unrealistically small hot spot.

zipftrace therefore maps ranks to keys through a **random permutation** of the key
range, created with the **Fisher–Yates shuffle**: every one of the *n!* possible
orderings is equally likely. The hot keys end up scattered across the whole range,
while the popularity distribution stays exactly the same.

The permutation can be turned off. Then rank *k* becomes key `first_key + k - 1`,
which makes the hottest keys the lowest IDs. This is useful for debugging and for
experiments that need predictable hot keys.

## 5. Operations: a weighted choice

Each request also gets an operation, drawn independently of the key from a
user-defined list with weights, for example `read=95, write=5`.

Weights are **normalised**: only their ratios matter, so `95,5` and `0.95,0.05`
describe the same mix. A draw works like the rank draw, on the cumulative weights:
draw *u* in `[0, total)` and pick the first operation whose cumulative weight
exceeds *u*.

Because key and operation are independent, every key sees the same operation mix:
a hot key receives 95 % reads just like a cold one.

## 6. Determinism

All randomness comes from **one pseudo-random number generator** started from a
**seed**. A pseudo-random generator produces a fixed sequence of numbers for a given
seed, so the whole trace is a function of the parameters:

```
trace = f(keys, first_key, length, s, seed, operations, permute, format, stride)
```

To keep this function stable, the random numbers are always consumed in the same
order:

1. the permutation (if enabled), once at the start;
2. then, for each request: **first the rank, then the operation**.

Changing this order, or how a draw is turned into a rank or an operation, gives a
different trace for the same parameters. Such a change is recorded as a new
**generator version**, so traces from different procedures are never mistaken for
each other.

## 7. Encoding the trace

A trace can be written in three formats:

- **`json`**: a list of objects `{"key": 611, "op": "read"}`, easy to read.
- **`csv`**: one `key,op` line per request.
- **`codes`**: one integer per request, the most compact form.

The `codes` format packs the key and the operation index into a single number:

```
code = key × stride + op_index          with  stride ≥ number of operations
key      = floor(code / stride)
op_index = code mod stride
```

This works because `op_index < stride`, so the two parts never overlap: the same
idea as writing a two-digit number where the last digit is the operation.

JavaScript (and therefore k6) stores numbers as 64-bit floating point, which
represents integers exactly only up to `2^53 − 1`. zipftrace refuses to write
larger values in `codes` and `json` instead of silently producing wrong keys;
`csv` stores keys as text and has no such limit.

## 8. Metadata and verification

Next to each trace zipftrace writes a metadata file with:

- **all parameters**, so the trace can be regenerated from the metadata alone;
- the **generator version**;
- a **SHA-256 fingerprint** of the trace file;
- **observed statistics**: the share of each operation, the number of distinct keys,
  and the share of traffic that goes to the 1, 10 and 1000 hottest keys.

SHA-256 is a cryptographic hash: any change to the file, even one byte, changes the
fingerprint completely. It lets you

- prove that every configuration you measured replayed the *same* trace;
- detect a corrupted, truncated or edited trace before using it;
- cite a trace unambiguously in a report or paper.

The observed statistics let you compare the trace with the theory: the operation
shares should be close to the normalised weights, and the hottest key's share close
to `1 / H(n, s)`. With a long trace the differences become small (law of large
numbers).

## 9. Why a pre-generated trace

Many benchmarks draw requests live, inside the load generator. A pre-generated trace
has different properties:

- **Identical input:** every configuration (cache sizes, code versions, hardware)
  is tested with exactly the same request sequence, so differences in the results
  come from the system, not from randomness in the workload.
- **Inspectable:** the workload is a file that can be analysed, shared and archived.
- **Tool-independent:** any tool that can read a list of numbers can replay it.

The cost is that the trace has a fixed length; a test that runs longer simply
starts the trace again from the beginning.
