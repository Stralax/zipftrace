# Contributing

How to build, test and change zipftrace.

## Development

```bash
go vet ./...                  # static analysis: finds suspicious code without running it
go test ./...                 # runs the unit tests (functions named TestXxx in *_test.go)
go test -v -run Zipf ./...    # run only tests whose name matches, verbosely
go test -cover ./...          # also report test coverage
gofmt -l .                    # list files that are not formatted

# Python
go build -o python/src/zipftrace/bin/zipftrace ./cmd/zipftrace   # (zipftrace.exe on Windows)
pip install -e "python[numpy]" pytest
pytest python/tests
```

The Go tests cover determinism, the SHA-256 of the output, operation shares and
normalisation, the analytic share of the hottest key, `s = 0` and `s > 1`, key
scattering, `-permute=false`, strides, all three formats, `int64` keys, input
validation, ops/config files, flag precedence, and reproduction of the committed
examples. The Python tests cover the API, the command line, loading all formats,
tamper detection, and operation without numpy.

If you change the drawing procedure, read
[Reproducibility](docs/DESIGN.md#reproducibility) first: you must bump
`GeneratorVersion` and regenerate `results/`.

## Repository layout

```
zipftrace.go, *_test.go    the generator (Go library package zipftrace)
cmd/zipftrace/             the command-line tool
python/                    Python package (API + bundled executable)
scripts/                   build_wheels.py, run_examples.sh
examples/                  inputs: one folder per use case
results/                   outputs: the trace and metadata for every example
docs/                      HOW_IT_WORKS.md (theory), DESIGN.md (design decisions)
```
