"""Locate the bundled Go executable."""
import os
import sys

_EXE = "zipftrace.exe" if sys.platform == "win32" else "zipftrace"


def binary_path() -> str:
    """Path of the executable. ``zipftrace_BIN`` overrides the bundled one (for tests)."""
    override = os.environ.get("zipftrace_BIN")
    if override:
        return override
    path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "bin", _EXE)
    if not os.path.isfile(path):
        raise FileNotFoundError(
            f"zipftrace executable not found at {path}; build it with "
            "`go build -o python/src/zipftrace/bin/zipftrace ./cmd/zipftrace` or set zipftrace_BIN"
        )
    return path
