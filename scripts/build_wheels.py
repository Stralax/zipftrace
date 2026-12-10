#!/usr/bin/env python3
"""Cross-compile the Go binary and build one Python wheel per platform.

Usage (from anywhere):
    python scripts/build_wheels.py                  # all platforms -> dist/
    python scripts/build_wheels.py --only win_amd64 # only platforms whose tag contains this
    python scripts/build_wheels.py --outdir /tmp/w

Requirements: Go, and `pip install build`. No C compiler is needed because the
binary is built with CGO_ENABLED=0 (a fully static executable), so every
platform can be built from any machine.
"""
import argparse
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PKG = ROOT / "python"
BIN_DIR = PKG / "src" / "zipftrace" / "bin"

# (GOOS, GOARCH, wheel platform tag)
TARGETS = [
    ("linux", "amd64", "manylinux2014_x86_64"),
    ("linux", "arm64", "manylinux2014_aarch64"),
    ("linux", "amd64", "musllinux_1_2_x86_64"),   # Alpine and other musl distributions
    ("linux", "arm64", "musllinux_1_2_aarch64"),
    ("darwin", "amd64", "macosx_10_12_x86_64"),
    ("darwin", "arm64", "macosx_11_0_arm64"),
    ("windows", "amd64", "win_amd64"),
    ("windows", "arm64", "win_arm64"),
]


def read_versions():
    go = re.search(r'Version\s*=\s*"([^"]+)"', (ROOT / "zipftrace.go").read_text()).group(1)
    py = re.search(r'^version\s*=\s*"([^"]+)"', (PKG / "pyproject.toml").read_text(), re.M).group(1)
    return go, py


def clean_build_dirs():
    shutil.rmtree(PKG / "build", ignore_errors=True)
    for egg in (PKG / "src").glob("*.egg-info"):
        shutil.rmtree(egg, ignore_errors=True)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--only", help="build only platform tags containing this text")
    ap.add_argument("--outdir", default=str(ROOT / "dist"))
    args = ap.parse_args()

    try:
        import build  # noqa: F401
    except ImportError:
        sys.exit("The 'build' package is missing: run `pip install build` and try again.")

    go_v, py_v = read_versions()
    if go_v != py_v:
        sys.exit(f"Version mismatch: zipftrace.go has {go_v}, python/pyproject.toml has {py_v}")

    shutil.copy(ROOT / "LICENSE", PKG / "LICENSE")  # included in the wheels (git-ignored copy)
    outdir = Path(args.outdir).resolve()
    outdir.mkdir(parents=True, exist_ok=True)
    targets = [t for t in TARGETS if not args.only or args.only in t[2]]
    if not targets:
        sys.exit(f"no platform matches {args.only!r}")

    for goos, goarch, plat in targets:
        exe = BIN_DIR / ("zipftrace.exe" if goos == "windows" else "zipftrace")
        print(f"==> {plat} (GOOS={goos} GOARCH={goarch})", flush=True)
        for old in BIN_DIR.glob("zipftrace*"):
            old.unlink()
        env = dict(os.environ, CGO_ENABLED="0", GOOS=goos, GOARCH=goarch)
        subprocess.run(
            ["go", "build", "-trimpath", "-ldflags", "-s -w", "-o", str(exe), "./cmd/zipftrace"],
            cwd=ROOT, env=env, check=True,
        )
        exe.chmod(0o755)
        clean_build_dirs()  # otherwise setuptools reuses the previous platform's binary
        subprocess.run(
            [sys.executable, "-m", "build", "--wheel", "--outdir", str(outdir), str(PKG)],
            env=dict(os.environ, zipftrace_PLAT=plat), check=True,
        )

    for old in BIN_DIR.glob("zipftrace*"):
        old.unlink()
    clean_build_dirs()
    print("\nBuilt wheels:")
    for w in sorted(outdir.glob("zipftrace-*.whl")):
        print("  ", w.name)


if __name__ == "__main__":
    main()
