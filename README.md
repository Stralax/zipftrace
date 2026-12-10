# zipftrace

Realistic, repeatable request workloads for load tests (k6, wrk, custom tools, ...).

In real systems a few items receive most of the traffic: popular products, hot
accounts, trending posts. zipftrace writes such a workload to a file, a **trace**:
a long list of requests, each with a **key** (which item) and an **operation**
(what to do with it). Your load-testing tool replays the file, so every test run
sends exactly the same requests and the results are comparable and repeatable.

```console
$ zipftrace -keys 1000 -length 10000 -s 1.1 -ops read=95,write=5 -out trace.json
trace.json: 10000 requests, read 94.8%, write 5.2%, top key 18.02%, sha256 678bb3762669
```

### When to use it

- **Caches:** the hit rate depends on which keys are requested, not just how many.
- **Databases and sharded systems:** hot rows, lock contention, hot partitions.
- **Comparing versions or configurations:** cache sizes, replication, code changes,
  all tested with the *identical* request sequence.
- **Papers and reports:** the trace and its SHA-256 document the exact workload.

If you do not need the same requests in every run, and a new random sequence each
time is fine, a live generator such as YCSB may suit you better: it draws requests
while the test runs, so every run sees a different sequence (see
[How this differs from YCSB](docs/DESIGN.md#how-this-differs-from-ycsb)).

### Features

- **Exact Zipf keys** for any skew `s >= 0`, with hot keys scattered across the key range.
- **Any operations** with weights, e.g. `read=95,write=5`.
- **Deterministic**: the same parameters give a byte-identical file; a `.meta.json`
  records the parameters, the SHA-256 and the observed statistics.
- **Scales**: `int64` keys, streaming output, memory independent of the trace length.
- **Command-line tool, Python package and Go library**; the output is plain JSON/CSV
  that any tool can read.

## Contents

- [Getting started](#getting-started): install, first trace, reading the output, choosing parameters
- [Command-line reference](#command-line-reference)
- [Input files](#input-files): ops file, config file
- [Output files](#output-files): formats, metadata
- [Examples](#examples)
- [Using a trace](#using-a-trace): k6, Python, other tools
- [Limits](#limits)
- [Learn more](#learn-more): theory, design decisions, contributing

## Getting started

### 1. Install

Pick **one** option. If you only want to generate trace files, use option A or B:
both give you the same `zipftrace` command.

**A. With pip** (Python 3.8+ on Linux, macOS or Windows; Go is *not* needed).
Installs the command and the Python API:

```bash
pip install zipftrace            # add "zipftrace[numpy]" to get numpy arrays
zipftrace -version
```

**B. With Go** (Go 1.22 or newer). Installs the command only:

```bash
go install github.com/Stralax/zipftrace/cmd/zipftrace@latest
zipftrace -version
```

From a checkout of this repository you can also run it without installing:
`go run ./cmd/zipftrace -out traces/t.json`.

**C. As a Go library**, only if you write your own Go program and want to call the
generator from it instead of running the command:

```bash
go get github.com/Stralax/zipftrace
```

API reference and a complete example:
[pkg.go.dev/github.com/Stralax/zipftrace](https://pkg.go.dev/github.com/Stralax/zipftrace).

### 2. Generate your first trace

Describe your system with four numbers and let zipftrace do the rest:

```bash
zipftrace -keys 1000 -length 10000 -s 1.1 -ops read=95,write=5 -out traces/trace.json
```

| Flag | Here | Meaning |
|---|---|---|
| `-keys` | `1000` | how many different items exist (key IDs `1 ... 1000`) |
| `-length` | `10000` | how many requests the trace contains |
| `-s` | `1.1` | how skewed the popularity is (`0` = all keys equally popular) |
| `-ops` | `read=95,write=5` | which operations to send, and how often |

Running `zipftrace` without any flags also works: it uses the
[defaults](#command-line-reference) and writes `zipftrace.json` to the current directory.

### 3. Look at the output

Two files are written:

```
traces/trace.json        the trace: what your load tool replays
traces/trace.meta.json   the metadata: parameters, SHA-256, statistics
```

The summary line printed at the end tells you what you got:

```
traces/trace.json: 10000 requests, read 94.8%, write 5.2%, top key 18.02%, sha256 678bb3762669
```

Here the hottest key alone receives 18 % of all requests. The trace itself is a list
of numbers, one per request, each packing a key and an operation
(`1258` = key 629, `read`); see [Formats](#formats--format) for how to decode them.
If you prefer readable output, add `-format json` or `-format csv`.

### 4. Replay it

Load the trace in your load-testing tool and send one request per entry:
see [Using a trace](#using-a-trace) for k6, Python and other tools.

### 5. Choosing the parameters

| Parameter | How to choose it |
|---|---|
| `-keys` | the number of items in your test data set (users, products, documents) |
| `-length` | at least the number of requests your test sends; a shorter trace is replayed from the start again |
| `-s` | `0` uniform, `0.6 - 0.8` mild skew, `0.99` a common default (also YCSB's), `1.1` and more: a few keys dominate. Compare `top key` in the summary with what you see in production |
| `-ops` | the operation mix of your real traffic, e.g. from access logs |
| `-seed` | change it to get a *different* trace with the *same* statistics, e.g. for repeated measurements |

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
# ops.txt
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
fastest to load, and what `zipftrace.generate()` uses. Each integer
packs the key and the operation index:

```text
code      = key * stride + opIndex
key       = floor(code / stride)
opIndex   = code % stride
```

```json
[1258,1872,344,930, ...]
```

With `stride` 2, `1258` is key `1258 / 2 = 629` and operation `1258 % 2 = 0` (the first one, e.g. `read`).

`stride` is stored in the metadata as `effective_stride`. See [Why a stride?](docs/DESIGN.md#why-a-stride).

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

The metadata of [`results/02-read-heavy`](results/02-read-heavy) (SHA-256 shortened):

```json
{
  "tool": "zipftrace",
  "tool_version": "0.1.1",
  "generator_version": 1,
  "go_version": "go1.27.4",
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
| `generator_version` | version of the drawing procedure (see [Reproducibility](docs/DESIGN.md#reproducibility)) |
| `go_version` | Go toolchain that produced the trace |
| `params` | everything that determines the trace; usable as a `-config` file |
| `effective_stride` | the stride actually used (`codes` format only) |
| `sha256` | [SHA-256](docs/DESIGN.md#why-sha-256) of the trace file |
| `ops[]` | per operation: normalised weight, observed share and count |
| `distinct_keys` | how many different keys occur in the trace |
| `top1_key_share`, `top10_keys_share`, `top1000_keys_share` | share of all requests that go to the 1, 10 and 1000 hottest keys |

## Examples

The [`examples/`](examples) folder holds the **input** of each use case (the
command and any ops/config file) and [`results/`](results) holds the matching
**output** (trace + metadata), so you can see exactly what is written.

| Example | Command | Shows |
|---|---|---|
| [`01-defaults`](examples/01-defaults) | `zipftrace` | the defaults: 10,000 keys, 1,000,000 requests, `s=0.99`, get/scan/update |
| [`02-read-heavy`](examples/02-read-heavy) | `zipftrace -keys 1000 -length 10000 -s 1.1 -ops read=95,write=5` | custom `-ops`, steeper skew |
| [`03-uniform`](examples/03-uniform) | `zipftrace -keys 1000 -length 10000 -s 0 -ops get=1` | `s=0`: uniform keys, one operation |
| [`04-ops-from-file`](examples/04-ops-from-file) | `zipftrace -ops-file ops.txt -format csv` | operations from a file, CSV output |
| [`05-config-file`](examples/05-config-file) | `zipftrace -config config.json` | everything from a JSON file, JSON output |
| [`06-no-permute`](examples/06-no-permute) | `zipftrace -permute=false` | key 1 is the hottest |
| [`07-large-int64-keys`](examples/07-large-int64-keys) | `zipftrace -first-key 9223372036854770000 -format csv` | keys near the int64 limit |

The commands are shortened; the exact ones are in each folder's `cmd.sh`.

Run one with `sh examples/02-read-heavy/cmd.sh` from the repository root, or all
of them with `sh scripts/run_examples.sh`. More in [`examples/README.md`](examples/README.md).

## Using a trace

### k6

Decode each code as described in [Formats](#formats--format). Copy `STRIDE`
(`effective_stride`) and `OPS` (the `ops` names, in the same order) from the trace's `.meta.json`.

```js
import http from 'k6/http';
import exec from 'k6/execution';
import { SharedArray } from 'k6/data';

const STRIDE = 3;                            // from .meta.json -> effective_stride
const OPS = ['get', 'scan', 'update'];       // from .meta.json -> ops[].name, same order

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

Install with pip ([option A](#1-install)), then:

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

`generate()` takes the generator options of the command line (`keys, length, s, seed, ops, permute,
first_key, stride, out`) and always writes the `codes` format. `ops` may be a dict (insertion order is the op index), a list of
`(name, weight)` pairs or a string `"read=95,write=5"`. Errors raise `zipftrace.zipftraceError`.
`load()` reads all three output formats. The `zipftrace` command is installed together with the package.

The package bundles the Go executable, so the trace is **byte-identical** to what the command line writes.

### Other tools

`csv` and `json` are easy to feed to wrk (Lua), vegeta, locust, JMeter or your own
client. Read the file once at start-up, and index it with a global counter.

## Limits

- **Memory** depends on the number of keys, not on the trace length: up to about 32 bytes
  per key, so 10 million keys need roughly 320 MB (see [Memory use](docs/DESIGN.md#memory-use)).
- **At most 10^9 keys** (`-keys`).
- **2^53 - 1 limit:** k6 and other JavaScript consumers store numbers as `float64`.
  `codes` and `json` therefore refuse values above `2^53 - 1` (for `codes`: `key*stride + op`)
  instead of silently producing wrong keys. For larger keys use `-format csv`.
- Keys are `int64`: `first-key + keys - 1` must fit in `int64`.

## Learn more

- [`docs/HOW_IT_WORKS.md`](docs/HOW_IT_WORKS.md): the theory: Zipf distribution, sampling,
  permutation, determinism, encoding.
- [`docs/DESIGN.md`](docs/DESIGN.md): design decisions: what `-permute=false` does, why a
  stride, why SHA-256, how zipftrace differs from other Zipf generators and from YCSB,
  why Go, and reproducibility.
- [`CONTRIBUTING.md`](CONTRIBUTING.md): building, testing and the repository layout.

## License

MIT, see [LICENSE](LICENSE).