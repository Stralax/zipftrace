import json
import subprocess
import sys

import pytest

import zipftrace
from zipftrace._binary import binary_path


def test_generate_is_deterministic():
    a = zipftrace.generate(keys=100, length=2000, seed=1)
    b = zipftrace.generate(keys=100, length=2000, seed=1)
    assert a.sha256 == b.sha256
    assert len(a) == 2000
    assert list(a.keys) == list(b.keys)


def test_ops_dict_and_names():
    t = zipftrace.generate(keys=50, length=1000, ops={"read": 95, "write": 5})
    assert t.op_names == ["read", "write"]
    assert {op for _, op in t} <= {"read", "write"}


def test_out_keeps_files(tmp_path):
    out = tmp_path / "trace.json"
    t = zipftrace.generate(keys=50, length=500, out=out)
    assert out.exists() and (tmp_path / "trace.meta.json").exists()
    assert zipftrace.load(out).sha256 == t.sha256


@pytest.mark.parametrize("fmt", ["codes", "json", "csv"])
def test_load_all_formats(tmp_path, fmt):
    out = tmp_path / f"t.{fmt}"
    subprocess.run(
        [binary_path(), "-keys", "50", "-length", "300", "-ops", "a=1,b=1",
         "-format", fmt, "-out", str(out)],
        check=True,
    )
    t = zipftrace.load(out)
    assert len(t) == 300
    assert t.op_names == ["a", "b"]


def test_tamper_detection(tmp_path):
    out = tmp_path / "trace.json"
    zipftrace.generate(keys=50, length=500, out=out)
    out.write_text(out.read_text().replace("[", "[0,", 1))
    with pytest.raises(zipftrace.zipftraceError):
        zipftrace.load(out)
    zipftrace.load(out, verify=False)


def test_invalid_parameters():
    with pytest.raises(zipftrace.zipftraceError):
        zipftrace.generate(keys=0)


def test_cli_version():
    r = subprocess.run([sys.executable, "-m", "zipftrace.cli", "-version"],
                       capture_output=True, text=True)
    assert r.returncode == 0 and r.stdout.startswith("zipftrace")


def test_without_numpy(monkeypatch):
    from zipftrace import core
    monkeypatch.setattr(core, "_np", None)
    t = zipftrace.generate(keys=50, length=200)
    assert isinstance(t.keys, list) and len(t) == 200
    json.dumps(t.keys)
