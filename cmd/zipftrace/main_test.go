package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Stralax/zipftrace"
)

func TestMetaPath(t *testing.T) {
	cases := map[string]string{
		"zipftrace.json":   "zipftrace.meta.json",
		"a/b/rw.json":      "a/b/rw.meta.json",
		"trace.csv":        "trace.meta.json",
		"noext":            "noext.meta.json",
		"my.trace.v2.json": "my.trace.v2.meta.json",
	}
	for in, want := range cases {
		if got := metaPath(filepath.FromSlash(in)); got != filepath.FromSlash(want) {
			t.Errorf("metaPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseArgsDefaults(t *testing.T) {
	c, err := parseArgs(nil, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if c.out != "zipftrace.json" || c.meta != "zipftrace.meta.json" {
		t.Fatalf("out %q meta %q", c.out, c.meta)
	}
	if c.params.Keys != 10000 || len(c.params.Ops) != 3 || !c.params.Permute {
		t.Fatalf("bad defaults %+v", c.params)
	}
}

func TestParseArgsStdoutHasNoMeta(t *testing.T) {
	c, err := parseArgs([]string{"-out", "-"}, &bytes.Buffer{})
	if err != nil || c.meta != "" {
		t.Fatalf("%v meta=%q", err, c.meta)
	}
	c, err = parseArgs([]string{"-out", "-", "-meta", "m.json"}, &bytes.Buffer{})
	if err != nil || c.meta != "m.json" {
		t.Fatalf("%v meta=%q", err, c.meta)
	}
}

func TestConfigFileAndFlagOverride(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg.json")
	os.WriteFile(cfg, []byte(`{"keys":500,"length":1000,"zipf_s":1.2,"ops":[{"name":"r","weight":9},{"name":"w","weight":1}],"permute":false}`), 0o644)

	c, err := parseArgs([]string{"-config", cfg}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	p := c.params
	if p.Keys != 500 || p.Length != 1000 || p.ZipfS != 1.2 || p.Permute || len(p.Ops) != 2 || p.Seed != 42 {
		t.Fatalf("config not applied: %+v", p)
	}
	// Flags override the config; unset flags keep the config value.
	c, err = parseArgs([]string{"-config", cfg, "-keys", "77", "-permute=true", "-ops", "x=1"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	p = c.params
	if p.Keys != 77 || !p.Permute || len(p.Ops) != 1 || p.Ops[0].Name != "x" || p.Length != 1000 {
		t.Fatalf("override failed: %+v", p)
	}
}

func TestConfigRejectsUnknownFields(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg.json")
	os.WriteFile(cfg, []byte(`{"kyes":500}`), 0o644)
	if _, err := parseArgs([]string{"-config", cfg}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestOpsAndOpsFileAreExclusive(t *testing.T) {
	if _, err := parseArgs([]string{"-ops", "a=1", "-ops-file", "x.txt"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestUnexpectedArgument(t *testing.T) {
	if _, err := parseArgs([]string{"oops"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestHelpIsNotAnError(t *testing.T) {
	err := execute([]string{"-h"}, &bytes.Buffer{}, &bytes.Buffer{})
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("got %v", err)
	}
}

func TestExecuteWritesTraceAndMeta(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "nested", "t.json")
	var stderr bytes.Buffer
	if err := execute([]string{"-out", out, "-length", "5000", "-keys", "100"}, &bytes.Buffer{}, &stderr); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	mb, err := os.ReadFile(filepath.Join(dir, "nested", "t.meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m zipftrace.Meta
	if err := json.Unmarshal(mb, &m); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if m.SHA256 != hex.EncodeToString(sum[:]) || m.Tool != "zipftrace" || m.EffStride != 3 {
		t.Fatalf("bad meta: %+v", m)
	}
}

func TestExecuteStdout(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := execute([]string{"-out", "-", "-length", "10", "-format", "csv"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stdout.String(), "key,op\n") || strings.Count(stdout.String(), "\n") != 11 {
		t.Fatalf("bad stdout: %q", stdout.String())
	}
}

func TestExecuteInvalidInputWritesNothing(t *testing.T) {
	out := filepath.Join(t.TempDir(), "t.json")
	if err := execute([]string{"-out", out, "-s", "-1"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("file should not exist")
	}
}
