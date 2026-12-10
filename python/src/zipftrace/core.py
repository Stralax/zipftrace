"""Python API: generate traces with the bundled executable and load existing ones."""
from __future__ import annotations

import hashlib
import json
import os
import subprocess
import tempfile
from typing import Iterator, List, Mapping, Optional, Sequence, Tuple, Union

from ._binary import binary_path

try:  # numpy is optional; without it keys and ops are plain Python lists
    import numpy as _np
except ImportError:  # pragma: no cover
    _np = None

OpsArg = Union[None, str, Mapping[str, float], Sequence[Tuple[str, float]]]


class zipftraceError(RuntimeError):
    """The executable rejected the parameters or the trace file is invalid."""


def meta_path(trace_path: Union[str, os.PathLike]) -> str:
    """'dir/trace.json' -> 'dir/trace.meta.json' (same rule as the CLI)."""
    return os.path.splitext(os.fspath(trace_path))[0] + ".meta.json"


class Trace:
    """A decoded trace.

    Attributes:
        keys:      key of every request (numpy int64 array, or list without numpy)
        ops:       operation *index* of every request (same type as keys)
        op_names:  names of the operations; ``op_names[i]`` is the name of index ``i``
        meta:      the parsed .meta.json
        path:      path of the trace file, if it exists on disk
    """

    def __init__(self, keys, ops, meta: dict, path: Optional[str] = None):
        self.keys = keys
        self.ops = ops
        self.meta = meta
        self.path = path
        self.op_names: List[str] = [o["name"] for o in meta["ops"]]

    def __len__(self) -> int:
        return len(self.keys)

    def __iter__(self) -> Iterator[Tuple[int, str]]:
        names = self.op_names
        for k, o in zip(self.keys, self.ops):
            yield int(k), names[int(o)]

    def __getitem__(self, i: int) -> Tuple[int, str]:
        return int(self.keys[i]), self.op_names[int(self.ops[i])]

    @property
    def sha256(self) -> str:
        return self.meta["sha256"]

    def __repr__(self) -> str:
        p = self.meta["params"]
        return (f"Trace(length={len(self)}, keys={p['keys']}, s={p['zipf_s']}, "
                f"ops={self.op_names}, sha256={self.sha256[:12]})")


def _ops_to_flag(ops: OpsArg) -> Optional[str]:
    if ops is None:
        return None
    if isinstance(ops, str):
        return ops
    items = ops.items() if isinstance(ops, Mapping) else ops
    return ",".join(f"{name}={weight}" for name, weight in items)


def _decode_codes(codes: list, stride: int):
    if _np is not None:
        arr = _np.asarray(codes, dtype=_np.int64)
        return arr // stride, arr % stride
    keys, ops = [], []
    for c in codes:
        k, o = divmod(c, stride)
        keys.append(k)
        ops.append(o)
    return keys, ops


def load(path: Union[str, os.PathLike], verify: bool = True) -> Trace:
    """Load a trace written by the CLI (formats codes, json and csv).

    The metadata file is found next to the trace (``trace.json`` ->
    ``trace.meta.json``). With ``verify=True`` the SHA-256 of the trace file is
    compared with the one recorded in the metadata.
    """
    path = os.fspath(path)
    mpath = meta_path(path)
    try:
        with open(mpath, encoding="utf-8") as f:
            meta = json.load(f)
        with open(path, "rb") as f:
            raw = f.read()
    except OSError as e:
        raise zipftraceError(str(e)) from e

    if verify and hashlib.sha256(raw).hexdigest() != meta["sha256"]:
        raise zipftraceError(f"{path}: SHA-256 does not match {mpath}; the file was modified")

    fmt = meta["params"]["format"]
    names = [o["name"] for o in meta["ops"]]
    if fmt == "codes":
        keys, ops = _decode_codes(json.loads(raw), meta["effective_stride"])
    elif fmt == "json":
        index = {n: i for i, n in enumerate(names)}
        items = json.loads(raw)
        keys = [it["key"] for it in items]
        ops = [index[it["op"]] for it in items]
    elif fmt == "csv":
        index = {n: i for i, n in enumerate(names)}
        keys, ops = [], []
        for line in raw.decode("utf-8").splitlines()[1:]:  # skip the header
            k, _, name = line.partition(",")
            keys.append(int(k))
            ops.append(index[name])
    else:
        raise zipftraceError(f"unknown format {fmt!r} in {mpath}")

    if fmt != "codes" and _np is not None:
        keys, ops = _np.asarray(keys, dtype=_np.int64), _np.asarray(ops, dtype=_np.int64)
    return Trace(keys, ops, meta, path)


def generate(
    *,
    keys: int = 10_000,
    length: int = 1_000_000,
    s: float = 0.99,
    seed: int = 42,
    ops: OpsArg = None,
    permute: bool = True,
    first_key: int = 1,
    stride: int = 0,
    out: Union[None, str, os.PathLike] = None,
) -> Trace:
    """Generate a trace and return it decoded.

    Args mirror the command-line flags. ``ops`` can be a dict
    ``{"read": 95, "write": 5}`` (order defines the op index), a list of
    ``(name, weight)`` pairs, or a string ``"read=95,write=5"``; ``None`` uses the
    CLI default mix.

    By default the files live in a temporary directory that is deleted afterwards.
    Pass ``out="results/x/trace.json"`` to keep the trace and its .meta.json.
    """
    args = [
        "-keys", str(keys), "-first-key", str(first_key), "-length", str(length),
        "-s", repr(float(s)), "-seed", str(seed), f"-permute={'true' if permute else 'false'}",
        "-format", "codes",
    ]
    if stride:
        args += ["-stride", str(stride)]
    ops_flag = _ops_to_flag(ops)
    if ops_flag is not None:
        args += ["-ops", ops_flag]

    def run(trace_file: str) -> Trace:
        proc = subprocess.run(
            [binary_path(), *args, "-out", trace_file],
            capture_output=True, text=True,
        )
        if proc.returncode != 0:
            msg = proc.stderr.strip() or f"exit code {proc.returncode}"
            raise zipftraceError(msg)
        return load(trace_file)

    if out is not None:
        return run(os.fspath(out))
    with tempfile.TemporaryDirectory(prefix="zipftrace-") as tmp:
        trace = run(os.path.join(tmp, "trace.json"))
    trace.path = None  # the temporary file is gone
    return trace
