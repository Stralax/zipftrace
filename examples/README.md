# Examples

Every example is a folder here (the **input**: the command and any input files)
with a matching folder in [`../results/`](../results) (the **output**: the
trace and its `.meta.json`).

Run an example from the repository root:

```bash
sh examples/02-read-heavy/cmd.sh        # needs `zipftrace` on your PATH
sh scripts/run_examples.sh              # rebuild the binary and run all examples
```

| Example | Input | Output | Shows |
|---|---|---|---|
| `01-defaults` | `cmd.sh` | `results/01-defaults/trace.json` | the default mix and `s=0.99` |
| `02-read-heavy` | `cmd.sh` | `results/02-read-heavy/trace.json` | custom `-ops`, steeper skew `s=1.1` |
| `03-uniform` | `cmd.sh` | `results/03-uniform/trace.json` | `s=0`: uniform keys, a single operation |
| `04-ops-from-file` | `cmd.sh`, `ops.txt` | `results/04-ops-from-file/trace.csv` | `-ops-file`, CSV output |
| `05-config-file` | `cmd.sh`, `config.json` | `results/05-config-file/trace.json` | `-config`, JSON-objects output |
| `06-no-permute` | `cmd.sh` | `results/06-no-permute/trace.json` | `-permute=false`: key 1 is the hottest |
| `07-large-int64-keys` | `cmd.sh` | `results/07-large-int64-keys/trace.csv` | keys near the int64 limit |

The results are committed so you can see exactly what the tool writes, and the
Go test suite regenerates each one from its `.meta.json` and checks the SHA-256
(`TestExampleResultsAreReproducible`).
