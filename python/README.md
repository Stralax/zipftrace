# zipftrace

Deterministic **Zipf request traces** for load tests (k6, wrk, custom tools, ...).
The package bundles the compiled Go generator, so Python, the `zipftrace` command and
any other tool produce byte-identical traces for the same parameters.

```bash
pip install zipftrace          # add [numpy] for array output
zipftrace -keys 1000 -length 10000 -s 1.1 -out trace.json
```

```python
import zipftrace

t = zipftrace.generate(keys=1000, length=10_000, s=1.1, ops={"read": 95, "write": 5})
print(t)                      # Trace(length=10000, ...)
t = zipftrace.load("trace.json")   # verifies the SHA-256 against trace.meta.json
for key, op in t:
    ...
```

Full documentation: https://github.com/Stralax/zipftrace#readme
