package zipftrace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// params returns the default parameters with a shorter trace for fast tests.
func params() Params {
	p := DefaultParams()
	p.Length = 200000
	return p
}

func gen(t *testing.T, p Params) (string, Meta) {
	t.Helper()
	var b bytes.Buffer
	m, err := Run(p, &b)
	if err != nil {
		t.Fatal(err)
	}
	return b.String(), m
}

func decode(t *testing.T, s string) []int64 {
	t.Helper()
	var v []int64
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDeterministic(t *testing.T) {
	a, ma := gen(t, params())
	b, mb := gen(t, params())
	if a != b || ma.SHA256 != mb.SHA256 {
		t.Fatal("same params gave different traces")
	}
	p := params()
	p.Seed = 43
	c, mc := gen(t, p)
	if c == a || mc.SHA256 == ma.SHA256 {
		t.Fatal("different seeds gave identical traces")
	}
}

func TestHashMatchesOutput(t *testing.T) {
	s, m := gen(t, params())
	sum := sha256.Sum256([]byte(s))
	if m.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("meta SHA-256 does not match the written bytes")
	}
}

func TestSharesAndRange(t *testing.T) {
	p := params()
	s, m := gen(t, p)
	want := []float64{0.665, 0.285, 0.05}
	for i, o := range m.Ops {
		if math.Abs(o.ObservedShare-want[i]) > 0.01 {
			t.Errorf("op %s share %.4f, want %.4f", o.Name, o.ObservedShare, want[i])
		}
	}
	codes := decode(t, s)
	if int64(len(codes)) != p.Length {
		t.Fatalf("length %d", len(codes))
	}
	for _, c := range codes {
		k, op := c/3, c%3
		if k < 1 || k > p.Keys || op > 2 {
			t.Fatalf("bad code %d", c)
		}
	}
}

func TestWeightsAreNormalised(t *testing.T) {
	p := params()
	p.Ops, _ = ParseOps("read=95,write=5")
	_, m := gen(t, p)
	if math.Abs(m.Ops[1].ObservedShare-0.05) > 0.005 {
		t.Errorf("write share %.4f", m.Ops[1].ObservedShare)
	}
}

func TestZeroWeightOpNeverDrawn(t *testing.T) {
	p := params()
	p.Ops, _ = ParseOps("a=1,b=0,c=1,d=0")
	_, m := gen(t, p)
	if m.Ops[1].ObservedCount != 0 || m.Ops[3].ObservedCount != 0 {
		t.Fatalf("zero-weight op drawn: %+v", m.Ops)
	}
}

func TestSingleOp(t *testing.T) {
	p := params()
	p.Ops, _ = ParseOps("only=1")
	_, m := gen(t, p)
	if m.Ops[0].ObservedCount != p.Length {
		t.Fatal("single op not always chosen")
	}
}

func TestZipfSkew(t *testing.T) {
	p := params()
	_, m := gen(t, p)
	sum := 0.0
	for k := 1; k <= int(p.Keys); k++ {
		sum += 1 / math.Pow(float64(k), p.ZipfS)
	}
	want := 1 / sum // analytic share of rank 1
	if math.Abs(m.Top1KeyShare-want) > 0.004 {
		t.Errorf("top key share %.4f, analytic %.4f", m.Top1KeyShare, want)
	}
	if m.Top10KeyShare < 2.5*m.Top1KeyShare {
		t.Errorf("not skewed enough: top10 %.4f", m.Top10KeyShare)
	}
}

func TestUniformWhenSIsZero(t *testing.T) {
	p := params()
	p.ZipfS = 0
	_, m := gen(t, p)
	if m.Top1KeyShare > 0.001 {
		t.Errorf("s=0 should be uniform, top key %.4f", m.Top1KeyShare)
	}
}

func TestSAboveOne(t *testing.T) {
	p := params()
	p.ZipfS = 1.5
	_, m := gen(t, p)
	if m.Top1KeyShare < 0.3 {
		t.Errorf("s=1.5 should be very skewed, top key %.4f", m.Top1KeyShare)
	}
}

func TestHotKeysAreNotNeighbours(t *testing.T) {
	p := params()
	s, _ := gen(t, p)
	cnt := map[int64]int{}
	for _, c := range decode(t, s) {
		cnt[c/3]++
	}
	hot := 0
	for k := int64(1); k <= 5; k++ {
		if cnt[k] > int(p.Length)/200 {
			hot++
		}
	}
	if hot == 5 {
		t.Fatal("hot keys are the lowest IDs, permutation not applied")
	}
}

func TestNoPermuteMakesFirstKeyHottest(t *testing.T) {
	p := params()
	p.Permute = false
	p.FirstKey = 100
	s, _ := gen(t, p)
	cnt := map[int64]int{}
	for _, c := range decode(t, s) {
		cnt[c/3]++
	}
	for k := range cnt {
		if k < 100 || k > 100+p.Keys-1 {
			t.Fatalf("key %d out of range", k)
		}
		if cnt[k] > cnt[100] {
			t.Fatalf("key %d hotter than first key", k)
		}
	}
}

func TestStrideDecoding(t *testing.T) {
	p := params()
	p.Stride = 10
	s, m := gen(t, p)
	if m.EffStride != 10 {
		t.Fatalf("effective stride %d", m.EffStride)
	}
	for _, c := range decode(t, s) {
		if c%10 > 2 || c/10 < 1 || c/10 > p.Keys {
			t.Fatalf("bad code %d for stride 10", c)
		}
	}
}

func TestCSVAndJSONFormats(t *testing.T) {
	p := params()
	p.Length = 1000
	p.Format = "csv"
	s, _ := gen(t, p)
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if lines[0] != "key,op" || len(lines) != 1001 {
		t.Fatalf("bad csv: %q ... %d lines", lines[0], len(lines))
	}
	k, _, _ := strings.Cut(lines[1], ",")
	if _, err := strconv.ParseInt(k, 10, 64); err != nil {
		t.Fatal(err)
	}
	p.Format = "json"
	s, _ = gen(t, p)
	var v []struct {
		Key int64  `json:"key"`
		Op  string `json:"op"`
	}
	if err := json.Unmarshal([]byte(s), &v); err != nil || len(v) != 1000 {
		t.Fatalf("bad json: %v (%d)", err, len(v))
	}
}

func TestLargeInt64KeysCSV(t *testing.T) {
	p := params()
	p.Format = "csv"
	p.Keys = 100
	p.Length = 50
	p.FirstKey = math.MaxInt64 - 100
	s, _ := gen(t, p)
	for _, l := range strings.Split(strings.TrimSpace(s), "\n")[1:] {
		k, _, _ := strings.Cut(l, ",")
		v, err := strconv.ParseInt(k, 10, 64)
		if err != nil || v < p.FirstKey {
			t.Fatalf("bad key %q", k)
		}
	}
}

func TestValidation(t *testing.T) {
	bad := map[string]func(*Params){
		"keys 0":     func(p *Params) { p.Keys = 0 },
		"length 0":   func(p *Params) { p.Length = 0 },
		"negative s": func(p *Params) { p.ZipfS = -1 },
		"nan s":      func(p *Params) { p.ZipfS = math.NaN() },
		"inf s":      func(p *Params) { p.ZipfS = math.Inf(1) },
		"no ops":     func(p *Params) { p.Ops = nil },
		"negative w": func(p *Params) { p.Ops[0].Weight = -1 },
		"all zero w": func(p *Params) {
			for i := range p.Ops {
				p.Ops[i].Weight = 0
			}
		},
		"nan w":          func(p *Params) { p.Ops[0].Weight = math.NaN() },
		"dup names":      func(p *Params) { p.Ops[1].Name = p.Ops[0].Name },
		"bad format":     func(p *Params) { p.Format = "xml" },
		"stride too low": func(p *Params) { p.Stride = 2 },
		"first < 0":      func(p *Params) { p.FirstKey = -1 },
		"overflow":       func(p *Params) { p.FirstKey = math.MaxInt64 },
		"js unsafe code": func(p *Params) { p.FirstKey = 1 << 52 },
		"too many keys":  func(p *Params) { p.Keys = maxKeys + 1 },
	}
	for name, mut := range bad {
		p := params()
		p.Ops = append([]Op(nil), p.Ops...) // do not mutate the shared default
		mut(&p)
		if _, err := p.Validate(); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := params().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseOps(t *testing.T) {
	ops, err := ParseOps(" read = 0.9 , write=0.1 ")
	if err != nil || len(ops) != 2 || ops[0].Name != "read" || ops[1].Weight != 0.1 {
		t.Fatalf("%v %v", ops, err)
	}
	for _, s := range []string{"", "a", "a=", "a=x", "=1", "a=1,a=2", "a b=1", `a"=1`} {
		if _, err := ParseOps(s); err == nil {
			t.Errorf("ParseOps(%q): expected error", s)
		}
	}
}

func TestParseOpsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ops.txt")
	content := "# comment\nget = 8   # inline comment\r\n\nput=1\ndelete=1\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ops, err := ParseOpsFile(path)
	if err != nil || len(ops) != 3 || ops[0] != (Op{"get", 8}) || ops[2].Name != "delete" {
		t.Fatalf("%v %v", ops, err)
	}
	if _, err := ParseOpsFile(filepath.Join(t.TempDir(), "missing.txt")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

// TestExampleResultsAreReproducible regenerates every committed example from
// the parameters in its .meta.json and compares the SHA-256. A failure means
// the drawing procedure changed: bump GeneratorVersion and regenerate results/
// (sh scripts/run_examples.sh).
func TestExampleResultsAreReproducible(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("results", "*", "*.meta.json"))
	if len(files) == 0 {
		t.Skip("no committed example results")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var m Meta
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		got, err := Run(m.Params, io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if got.SHA256 != m.SHA256 {
			t.Errorf("%s: regenerated SHA-256 %s, committed %s", f, got.SHA256, m.SHA256)
		}
	}
}
