# zipftrace

Deterministic **Zipf request traces** for load tests (k6, wrk, custom tools, ...).

A trace is a long list of *(key, operation)* pairs written to a file. Because the
file is generated once and then replayed by every configuration you test, all
runs see exactly the same requests, which makes results comparable and repeatable.

- **Keys** follow a Zipf distribution: the probability of the key with popularity
  rank *k* is proportional to `1 / k^s`. `s = 0` is uniform, a larger `s` means
  a few very hot keys.
- **Operations** are any list of names with weights, e.g. `read=95,write=5`.
- **Hot keys are scattered** across the key range with a seeded random permutation
  (switch off with `-permute=false`).
- **Deterministic**: the same parameters always give a byte-identical file.
- **Provenance**: a `.meta.json` next to the trace stores all parameters, the
  SHA-256 of the trace and the observed statistics.
- **int64 keys**, exact for any `s >= 0`, streaming output (memory does not depend
  on the trace length).
- Comes as a **command-line tool**, a **Python package** (`pip install zipftrace`)
  and plain JSON/CSV files that any tool (k6, wrk, ...) can read.

## Contents

- [Install](#install)
- [Quick start](#quick-start)
- [Command-line reference](#command-line-reference)
- [Input files](#input-files): ops file, config file
- [Output files](#output-files): formats, metadata
- [Examples](#examples)
- [Using a trace](#using-a-trace): k6, Python, other tools
- [Design notes](#design-notes): stride, permutation, SHA-256, Zipf generators, YCSB, why Go
- [Limits](#limits) and [reproducibility](#reproducibility)
- [Development](#development)

How the tool works in theory (Zipf distribution, sampling, permutation,
determinism, encoding) is explained in [`docs/HOW_IT_WORKS.md`](docs/HOW_IT_WORKS.md).

## Install

**Python (Linux, macOS, Windows)** - ships the command and the Python API:

```bash
pip install zipftrace            # add "zipftrace[numpy]" to get numpy arrays
zipftrace -version
```

**Go** (1.21 or newer):

```bash
go install github.com/Stralax/zipftrace/cmd/zipftrace@latest     # or: go build ./cmd/zipftrace
```

**From a checkout** without installing: `go run ./cmd/zipftrace -out traces/t.json`.

**Go library** - use the generator from your own Go code:

```bash
go get github.com/Stralax/zipftrace
```

```go
import "github.com/Stralax/zipftrace"

p := zipftrace.DefaultParams()
p.Keys = 100000
p.Length = 5000000
p.Ops, _ = zipftrace.ParseOps("read=95,write=5")

f, _ := os.Create("trace.json")
defer f.Close()
meta, err := zipftrace.Run(p, f) // meta holds the SHA-256 and observed statistics
```

API reference: [pkg.go.dev/github.com/Stralax/zipftrace](https://pkg.go.dev/github.com/Stralax/zipftrace).

## Quick start

```bash
# Defaults: 10,000 keys, 1,000,000 requests, s=0.99, get/scan/update mix.
# Writes zipftrace.json and zipftrace.meta.json to the current directory.
zipftrace

# 95% reads, 5% writes, 100,000 keys, 5 million requests, steep skew
zipftrace -ops "read=95,write=5" -keys 100000 -length 5000000 -s 1.1 -out traces/rw.json

# named operations from a file, CSV output
zipftrace -ops-file examples/04-ops-from-file/ops.txt -format csv -out traces/mixed.csv

# everything from a JSON config file
zipftrace -config examples/05-config-file/config.json -out traces/cfg.json
```

When it finishes, a one-line summary is printed to stderr:

```
traces/rw.json: 5000000 requests, read 95.0%, write 5.0%, top key 13.45%, sha256 76275b437acc
```

## Command-line reference

| Flag | Default | Meaning |
|---|---|---|
| `-out` | `zipftrace.json` | trace file to write; `-` means stdout. Missing directories are created |
| `-meta` | `<out without extension>.meta.json` | metadata file. Not written when `-out -`, unless you set this |
| `-config` | | JSON file with parameters (see [Config file](#config-file)); flags override it |
| `-keys` | `10000` | number of distinct keys (1 ... 1,000,000,000) |
| `-first-key` | `1` | smallest key ID; keys are `first-key ... first-key+keys-1` |
| `-length` | `1000000` | number of requests in the trace |
| `-s` | `0.99` | Zipf exponent, `>= 0` (`0` = uniform) |
| `-seed` | `42` | random seed |
| `-ops` | `get=0.665,scan=0.285,update=0.05` | operations: `name=weight,name=weight,...` |
| `-ops-file` | | read the operations from a file (cannot be combined with `-ops`) |
| `-permute` | `true` | scatter hot keys with a seeded random permutation |
| `-format` | `codes` | output format: `codes`, `json` or `csv` |
| `-stride` | `0` | `codes` only: `code = key*stride + opIndex` (`0` = number of ops) |
| `-version` | | print the version and exit |

**Precedence:** built-in defaults < `-config` file < command-line flags.

**Operations.** Format `name=weight`, separated by commas. Names may contain
letters, digits, `_` and `-` and must be unique. Weights are *relative* and are
normalised (`read=95,write=5` equals `read=0.95,write=0.05`); a weight of `0`
means the operation is never chosen. **The order matters**: the position in the
list is the operation's index (0, 1, 2, ...).

**Invalid input** (negative or `NaN` `s`, negative weights, duplicate names, a key
range that overflows, ...) stops the program with a clear error and writes nothing.

## Input files

### Ops file

One `name=weight` per line. Empty lines are ignored and `#` starts a comment.

```text
# examples/04-ops-from-file/ops.txt
get    = 80
put    = 15
delete = 5   # comments after a value are fine
```

```bash
zipftrace -ops-file ops.txt
```

### Config file

A JSON file with the same fields as the `params` block of the metadata file, so
you can copy `params` from any `.meta.json` to reproduce that trace. Missing
fields keep their defaults; unknown fields are an error (this catches typos).

```json
{
  "keys": 500,
  "first_key": 1,
  "length": 2000,
  "zipf_s": 0.9,
  "seed": 7,
  "ops": [
    { "name": "read",  "weight": 70 },
    { "name": "write", "weight": 20 },
    { "name": "scan",  "weight": 10 }
  ],
  "permute": true,
  "format": "json"
}
```

```bash
zipftrace -config config.json -out traces/cfg.json
zipftrace -config config.json -keys 1000 -seed 8     # flags override the file
```

## Output files

For `-out results/x/trace.json` two files are written:

- `results/x/trace.json` - the trace itself;
- `results/x/trace.meta.json` - the metadata (`<name without extension>.meta.json`).

### Formats (`-format`)

`-format` selects the format of the **output** file.

**`codes`** (default) - a JSON array of integers, one per request. Smallest and
fastest to load; this is what the Python API reads. Each integer
packs the key and the operation index:

```text
code      = key * stride + opIndex
key       = floor(code / stride)
opIndex   = code % stride
```

```json
[629,936,172,629, ...]
```

`stride` is stored in the metadata as `effective_stride`. See [Why a stride?](#why-a-stride).

**`json`** - an array of objects; larger but readable:

```json
[{"key":246,"op":"read"},{"key":105,"op":"read"},{"key":192,"op":"write"}]
```

**`csv`** - a header and one line per request; the only format that can carry keys
above 2^53 exactly:

```text
key,op
155,get
73,get
64,delete
```

### Metadata file

```json
{
  "tool": "zipftrace",
  "tool_version": "0.1.0",
  "generator_version": 1,
  "go_version": "go1.22.2",
  "params": { "keys": 1000, "first_key": 1, "length": 10000, "zipf_s": 1.1, "seed": 42,
              "ops": [{"name": "read", "weight": 95}, {"name": "write", "weight": 5}],
              "permute": true, "format": "codes", "stride": 0 },
  "effective_stride": 2,
  "sha256": "678bb376...e50ce446f",
  "ops": [
    { "name": "read",  "index": 0, "normalised_weight": 0.95, "observed_share": 0.9482, "observed_count": 9482 },
    { "name": "write", "index": 1, "normalised_weight": 0.05, "observed_share": 0.0518, "observed_count": 518 }
  ],
  "distinct_keys": 846,
  "top1_key_share": 0.1802,
  "top10_keys_share": 0.4872,
  "top1000_keys_share": 1
}
```

| Field | Meaning |
|---|---|
| `generator_version` | version of the drawing procedure (see [Reproducibility](#reproducibility)) |
| `go_version` | Go toolchain that produced the trace |
| `params` | everything that determines the trace; usable as a `-config` file |
| `effective_stride` | the stride actually used (`codes` format only) |
| `sha256` | [SHA-256](#why-sha-256) of the trace file |
| `ops[]` | per operation: normalised weight, observed share and count |
| `distinct_keys` | how many different keys occur in the trace |
| `top1_key_share`, `top10_keys_share`, `top1000_keys_share` | share of all requests that go to the 1, 10 and 1000 hottest keys |

## Examples

The [`examples/`](examples) folder holds the **input** of each use case (the
command and any ops/config file) and [`results/`](results) holds the matching
**output** (trace + metadata), so you can see exactly what is written.

| Example | Shows |
|---|---|
| [`01-defaults`](examples/01-defaults) | the default mix and `s=0.99` |
| [`02-read-heavy`](examples/02-read-heavy) | custom `-ops`, steeper skew |
| [`03-uniform`](examples/03-uniform) | `s=0`: uniform keys, one operation |
| [`04-ops-from-file`](examples/04-ops-from-file) | `-ops-file`, CSV output |
| [`05-config-file`](examples/05-config-file) | `-config`, JSON output |
| [`06-no-permute`](examples/06-no-permute) | `-permute=false`: key 1 is the hottest |
| [`07-large-int64-keys`](examples/07-large-int64-keys) | keys near the int64 limit |

Run one with `sh examples/02-read-heavy/cmd.sh` from the repository root, or all
of them with `sh scripts/run_examples.sh`. More in [`examples/README.md`](examples/README.md).

## Using a trace

### k6

Decode each code by hand: `key = floor(code / STRIDE)` and `op = OPS[code % STRIDE]`.
`STRIDE` is `effective_stride` from the `.meta.json`, and `OPS` must be in the same
order as `-ops`.

```js
import http from 'k6/http';
import exec from 'k6/execution';
import { SharedArray } from 'k6/data';

const STRIDE = 3;                            // from .meta.json -> effective_stride
const OPS = ['get', 'scan', 'update'];   // same order as in -ops

const trace = new SharedArray('trace', () => JSON.parse(open('./traces/trace.json')));

export default function () {
  // the trace repeats cyclically if the test is longer than the trace
  const code = trace[exec.scenario.iterationInTest % trace.length];
  const key = Math.floor(code / STRIDE);
  const op = OPS[code % STRIDE];

  if (op === 'update') {
    http.put(`${__ENV.BASE}/entities/${key}`, JSON.stringify({ v: 1 }));
  } else {
    http.get(`${__ENV.BASE}/entities/${key}`);
  }
}
```

This works with the `codes` format.

### Python

```bash
pip install zipftrace
```

```python
import zipftrace

trace = zipftrace.generate(keys=100_000, length=1_000_000, s=1.1,
                            ops={"read": 95, "write": 5}, seed=1)
print(trace)                # Trace(length=1000000, keys=100000, s=1.1, ops=['read', 'write'], sha256=...)
trace.keys, trace.ops       # numpy int64 arrays (plain lists if numpy is not installed)
trace.op_names              # ['read', 'write']; ops[i] indexes into this list
trace.meta                  # the parsed metadata
for key, op in trace:       # (123, 'read'), ...
    ...

# keep the files, and load an existing trace later (SHA-256 is verified)
zipftrace.generate(keys=1000, length=10_000, out="traces/t.json")
trace = zipftrace.load("traces/t.json")
```

`generate()` takes the same options as the command line (`keys, length, s, seed, ops, permute,
first_key, stride, out`). `ops` may be a dict (insertion order is the op index), a list of
`(name, weight)` pairs or a string `"read=95,write=5"`. Errors raise `zipftrace.zipftraceError`.
`load()` reads all three output formats. The `zipftrace` command is installed together with the package.

The package bundles the Go executable, so the trace is **byte-identical** to what the command line writes.
See [`PUBLISHING.md`](PUBLISHING.md) for how the wheels are built and published.

### Other tools

`csv` and `json` are easy to feed to wrk (Lua), vegeta, locust, JMeter or your own
client. Read the file once at start-up, and index it with a global counter.

## Design notes

### What `-permute=false` does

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
8 bytes of memory per key. See [`results/06-no-permute`](results/06-no-permute).

### Why a stride?

The `codes` format stores one integer per request: `code = key * stride + opIndex`.
That is about 6-8 bytes per request instead of 25+ bytes for a JSON object, which
matters when a k6 test keeps the whole trace in memory (`SharedArray`). To get both
numbers back, the stride must be at least the number of operations; by default it
equals the number of operations, so `stride` is `3` for three operations.
Set `-stride` explicitly only if you want a fixed constant, for example `-stride 10`
to leave room for operations you may add later without changing the decoding.
The value in use is always in the metadata (`effective_stride`) and the Python API
reads it from there.

### Why SHA-256?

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

### How the generator works

1. A `math/rand` generator is created from the seed.
2. If `-permute` is on, a Fisher-Yates shuffle (using only `rng.Intn`) builds the rank -> key mapping.
3. A cumulative table of `1/k^s` is computed once; each draw inverts it by binary search (`O(log keys)`).
4. Every request draws **two** random numbers in this fixed order: the key's rank, then the operation (by cumulative weights).
5. The request is streamed to the output and into the SHA-256; statistics are updated on the fly.

### How this differs from other Zipf generators

| Generator | Range of `s` | Key range | Exact? | Memory |
|---|---|---|---|---|
| Go `math/rand.Zipf` | `s > 1` only | `0 ... imax` | yes (rejection inversion) | O(1) |
| NumPy `Generator.zipf` | `a > 1` only | `1 ... infinity` (you must truncate) | yes, on the infinite range | O(1) |
| YCSB `ZipfianGenerator` (Gray et al. 1994) | `0 < theta < 1`; `theta = 1` is not possible in the formula | `min ... max` | approximation of Zipf | O(1) after computing the normalisation constant |
| **zipftrace** | any `s >= 0` | `first-key ... first-key+keys-1` | exact finite Zipf | O(keys) |

The common YCSB default `0.99` cannot be produced with Go's or NumPy's built-in
Zipf (they require an exponent above 1), which is why this tool inverts an explicit
table: it is exact for every `s >= 0` and for a bounded number of keys, at the cost
of memory proportional to the number of keys (about 24 bytes per key).

### How this differs from YCSB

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

**When to use which.** Use YCSB when you benchmark a database engine and want
results comparable with the literature. Use zipftrace when you test an application
or API (for example with k6), when you need the *identical* request sequence for every
configuration (cache sizes, replication, code versions), when your operations are not
database reads and writes, or when you want to document the exact workload.

### Why Go?

Go is a good fit here: it compiles to one static executable per platform (easy to
ship and to bundle in Python wheels), cross-compiles from any machine, is fast enough
to write tens of millions of requests in a few seconds, has testing built in, and
the sequence of `rand.NewSource(seed)` is one Go keeps stable. A Python/NumPy
version would be shorter but needs an interpreter, is slower for very large traces,
and NumPy's `Generator` does not promise the same random stream across releases.
Rust would be faster but is more work for no visible gain here, since the generator is
not the bottleneck of a load test.

## Limits

- **Memory** depends on the number of keys, not on the trace length: about 24 bytes per
  key (cumulative table, permutation, counters). 10 million keys is roughly 240 MB.
- **At most 10^9 keys** (`-keys`).
- **2^53 - 1 limit:** k6 and other JavaScript consumers store numbers as `float64`.
  `codes` and `json` therefore refuse values above `2^53 - 1` (for `codes`: `key*stride + op`)
  instead of silently producing wrong keys. For larger keys use `-format csv`.
- Keys are `int64`: `first-key + keys - 1` must fit in `int64`.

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

## Development

```bash
go vet ./...                  # static analysis: finds suspicious code without running it
go test ./...                 # runs the unit tests (functions named TestXxx in *_test.go)
go test -v -run Zipf ./...    # run only tests whose name matches, verbosely
go test -cover ./...          # also report test coverage
gofmt -l .                    # list files that are not formatted

# Python
go build -o python/src/zipftrace/bin/zipftrace ./cmd/zipftrace   # (zipftrace.exe on Windows)
pip install -e python[numpy] pytest
pytest python/tests
```

The Go tests cover determinism, the SHA-256 of the output, operation shares and
normalisation, the analytic share of the hottest key, `s = 0` and `s > 1`, key
scattering, `-permute=false`, strides, all three formats, `int64` keys, input
validation, ops/config files, flag precedence, and reproduction of the committed
examples. The Python tests cover the API, the command line, loading all formats,
tamper detection, and operation without numpy.

Repository layout:

```
zipftrace.go, *_test.go    the generator (Go library package zipftrace)
cmd/zipftrace/             the command-line tool
python/                    Python package (API + bundled executable)
scripts/                   build_wheels.py, run_examples.sh
examples/                  inputs: one folder per use case
results/                   outputs: the trace and metadata for every example
docs/                      documentation: how the tool works (HOW_IT_WORKS.md)
PUBLISHING.md              building wheels and releasing to PyPI / GitHub
```

## License

MIT, see [LICENSE](LICENSE).
