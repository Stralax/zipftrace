// Command zipftrace writes a deterministic request trace for load tests
// (k6, wrk, custom tools, ...).
//
// A trace is a sequence of (key, operation) pairs. Keys follow a Zipf
// distribution (P(rank k) proportional to 1/k^s) over a configurable key
// range; operations are drawn from a user-defined list with weights.
// Ranks are mapped to key IDs through a seeded random permutation, so the
// hot keys are not neighbours (disable with -permute=false).
//
// The same parameters always produce a byte-identical trace. A .meta.json
// file next to the trace records the parameters, the SHA-256 of the trace and
// the observed statistics.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	// Version is the version of this tool (keep in sync with python/pyproject.toml).
	Version = "0.1.0"

	// GeneratorVersion identifies the drawing procedure. It must be bumped
	// whenever the procedure changes, because a change produces different
	// traces for the same parameters.
	GeneratorVersion = 1

	// DefaultOps is the default operation mix.
	DefaultOps = "get=0.665,children=0.285,update=0.05"

	// maxKeys bounds memory: the generator keeps roughly 24 bytes per key.
	maxKeys = 1_000_000_000

	// maxSafeInt is the largest integer that JavaScript (k6) represents exactly.
	maxSafeInt = 1<<53 - 1
)

// Op is one operation type with a relative weight (weights are normalised).
type Op struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
}

// Params fully determine a trace.
type Params struct {
	Keys     int64   `json:"keys"`      // number of distinct keys
	FirstKey int64   `json:"first_key"` // smallest key ID (keys are FirstKey..FirstKey+Keys-1)
	Length   int64   `json:"length"`    // number of requests
	ZipfS    float64 `json:"zipf_s"`    // Zipf exponent, >= 0 (0 = uniform)
	Seed     int64   `json:"seed"`      // random seed
	Ops      []Op    `json:"ops"`       // operations with weights; order defines the op index
	Permute  bool    `json:"permute"`   // scatter hot keys with a random permutation
	Format   string  `json:"format"`    // output format: codes | json | csv
	Stride   int64   `json:"stride"`    // codes format: code = key*Stride + opIndex (0 = number of ops)
}

// OpStat is the per-operation result stored in Meta.
type OpStat struct {
	Name          string  `json:"name"`
	Index         int     `json:"index"`
	Weight        float64 `json:"normalised_weight"`
	ObservedShare float64 `json:"observed_share"`
	ObservedCount int64   `json:"observed_count"`
}

// Meta is written next to the trace.
type Meta struct {
	Tool             string   `json:"tool"`
	ToolVersion      string   `json:"tool_version"`
	GeneratorVersion int      `json:"generator_version"`
	GoVersion        string   `json:"go_version"`
	Params           Params   `json:"params"`
	EffStride        int64    `json:"effective_stride,omitempty"` // codes format only
	SHA256           string   `json:"sha256"`                     // SHA-256 of the trace file
	Ops              []OpStat `json:"ops"`
	DistinctKeys     int64    `json:"distinct_keys"`
	Top1KeyShare     float64  `json:"top1_key_share"`
	Top10KeyShare    float64  `json:"top10_keys_share"`
	Top1000Share     float64  `json:"top1000_keys_share"`
}

// defaults returns the default parameters.
func defaults() Params {
	ops, _ := ParseOps(DefaultOps)
	return Params{
		Keys: 10000, FirstKey: 1, Length: 1000000, ZipfS: 0.99, Seed: 42,
		Ops: ops, Permute: true, Format: "codes",
	}
}

// ParseOps parses "name=weight,name=weight,...".
func ParseOps(s string) ([]Op, error) {
	var ops []Op
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, w, ok := strings.Cut(part, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, fmt.Errorf("bad op %q, want name=weight", part)
		}
		for _, r := range name {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				return nil, fmt.Errorf("bad op name %q: only letters, digits, _ and - are allowed", name)
			}
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate op name %q", name)
		}
		seen[name] = true
		weight, err := strconv.ParseFloat(strings.TrimSpace(w), 64)
		if err != nil {
			return nil, fmt.Errorf("bad weight for %q: %v", name, err)
		}
		ops = append(ops, Op{Name: name, Weight: weight})
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("no operations given")
	}
	return ops, nil
}

// ParseOpsFile reads operations from a text file with one name=weight pair
// per line. Empty lines and everything after '#' are ignored.
func ParseOpsFile(path string) ([]Op, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var parts []string
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	ops, err := ParseOps(strings.Join(parts, ","))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return ops, nil
}

// Validate checks the parameters and returns the effective code stride
// (0 for formats other than "codes").
func (p Params) Validate() (stride int64, err error) {
	if p.Keys < 1 || p.Keys > maxKeys {
		return 0, fmt.Errorf("keys must be in 1..%d", int64(maxKeys))
	}
	if p.Length < 1 {
		return 0, fmt.Errorf("length must be positive")
	}
	if p.FirstKey < 0 || p.FirstKey > math.MaxInt64-p.Keys {
		return 0, fmt.Errorf("first-key must be >= 0 and first-key+keys must fit in int64")
	}
	if math.IsNaN(p.ZipfS) || math.IsInf(p.ZipfS, 0) || p.ZipfS < 0 {
		return 0, fmt.Errorf("s must be a finite number >= 0")
	}
	if len(p.Ops) == 0 {
		return 0, fmt.Errorf("at least one operation is required")
	}
	total := 0.0
	names := map[string]bool{}
	for _, o := range p.Ops {
		if o.Name == "" || names[o.Name] {
			return 0, fmt.Errorf("operation names must be non-empty and unique")
		}
		names[o.Name] = true
		if math.IsNaN(o.Weight) || math.IsInf(o.Weight, 0) || o.Weight < 0 {
			return 0, fmt.Errorf("weight of %q must be a finite number >= 0", o.Name)
		}
		total += o.Weight
	}
	if !(total > 0) || math.IsInf(total, 0) {
		return 0, fmt.Errorf("sum of weights must be positive and finite")
	}
	maxKey := p.FirstKey + p.Keys - 1
	switch p.Format {
	case "codes":
		stride = p.Stride
		if stride == 0 {
			stride = int64(len(p.Ops))
		}
		if stride < int64(len(p.Ops)) {
			return 0, fmt.Errorf("stride %d is smaller than the number of ops (%d)", stride, len(p.Ops))
		}
		// code = key*stride + op must fit in JavaScript's exact integer range
		// (which is also well inside int64).
		if maxKey > (maxSafeInt-(stride-1))/stride {
			return 0, fmt.Errorf("key*stride+op would exceed 2^53-1 (not exactly representable in k6/JavaScript); reduce keys/first-key/stride or use -format csv")
		}
	case "json":
		if maxKey > maxSafeInt {
			return 0, fmt.Errorf("keys above 2^53-1 are not exactly representable in JSON consumers such as k6; use -format csv")
		}
	case "csv":
	default:
		return 0, fmt.Errorf("unknown format %q (want codes, json or csv)", p.Format)
	}
	return stride, nil
}

// zipf draws ranks 1..n with probability proportional to 1/rank^s (s >= 0)
// by inverting a precomputed cumulative distribution table.
type zipf struct{ cdf []float64 }

func newZipf(n int, s float64) *zipf {
	cdf := make([]float64, n)
	sum := 0.0
	for k := 1; k <= n; k++ {
		sum += 1 / math.Pow(float64(k), s)
		cdf[k-1] = sum
	}
	return &zipf{cdf: cdf}
}

// rank returns a rank in 1..n.
func (z *zipf) rank(rng *rand.Rand) int {
	u := rng.Float64() * z.cdf[len(z.cdf)-1]
	i := sort.SearchFloat64s(z.cdf, u)
	if i >= len(z.cdf) { // guards against rounding at the upper end
		i = len(z.cdf) - 1
	}
	return i + 1
}

// permutation is a Fisher-Yates shuffle of first..first+n-1 that only depends
// on rng.Intn, so it stays identical across Go versions.
func permutation(n int, first int64, rng *rand.Rand) []int64 {
	p := make([]int64, n)
	for i := range p {
		p[i] = first + int64(i)
	}
	for i := n - 1; i > 0; i-- {
		j := rng.Intn(i + 1)
		p[i], p[j] = p[j], p[i]
	}
	return p
}

// Run generates the trace described by p, streams it to w and returns the
// statistics (including the SHA-256 of everything written to w).
// Memory use does not depend on p.Length.
func Run(p Params, w io.Writer) (Meta, error) {
	stride, err := p.Validate()
	if err != nil {
		return Meta{}, err
	}
	n := int(p.Keys)
	rng := rand.New(rand.NewSource(p.Seed))

	// Rank -> key ID mapping. With permute=false the key is simply
	// FirstKey + rank - 1, so hot keys are the lowest IDs.
	var keyOfRank []int64
	if p.Permute {
		keyOfRank = permutation(n, p.FirstKey, rng)
	}
	z := newZipf(n, p.ZipfS)

	// Cumulative operation weights.
	cum := make([]float64, len(p.Ops))
	total, lastNonZero := 0.0, 0
	for i, o := range p.Ops {
		total += o.Weight
		cum[i] = total
		if o.Weight > 0 {
			lastNonZero = i
		}
	}

	h := sha256.New()
	// bufio.Writer remembers the first write error and returns it from Flush,
	// so the individual write calls below do not need their own checks.
	bw := bufio.NewWriterSize(io.MultiWriter(w, h), 1<<20)
	buf := make([]byte, 0, 64)

	switch p.Format {
	case "codes", "json":
		bw.WriteByte('[')
	case "csv":
		bw.WriteString("key,op\n")
	}

	rankCount := make([]int64, n)
	opCount := make([]int64, len(p.Ops))

	for i := int64(0); i < p.Length; i++ {
		// Draw order is part of the format: first the rank, then the operation.
		r := z.rank(rng) - 1
		var key int64
		if keyOfRank != nil {
			key = keyOfRank[r]
		} else {
			key = p.FirstKey + int64(r)
		}
		u := rng.Float64() * total
		op := sort.Search(len(cum), func(j int) bool { return cum[j] > u })
		if op > lastNonZero {
			op = lastNonZero
		}
		rankCount[r]++
		opCount[op]++

		buf = buf[:0]
		switch p.Format {
		case "codes":
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = strconv.AppendInt(buf, key*stride+int64(op), 10)
		case "json":
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, `{"key":`...)
			buf = strconv.AppendInt(buf, key, 10)
			buf = append(buf, `,"op":"`...)
			buf = append(buf, p.Ops[op].Name...)
			buf = append(buf, `"}`...)
		case "csv":
			buf = strconv.AppendInt(buf, key, 10)
			buf = append(buf, ',')
			buf = append(buf, p.Ops[op].Name...)
			buf = append(buf, '\n')
		}
		bw.Write(buf)
	}
	if p.Format == "codes" || p.Format == "json" {
		bw.WriteString("]\n")
	}
	if err := bw.Flush(); err != nil {
		return Meta{}, err
	}

	// Statistics.
	freq := make([]int64, 0, n)
	for _, c := range rankCount {
		if c > 0 {
			freq = append(freq, c)
		}
	}
	sort.Slice(freq, func(a, b int) bool { return freq[a] > freq[b] })
	length := float64(p.Length)
	top := func(k int) float64 {
		var s int64
		for i := 0; i < k && i < len(freq); i++ {
			s += freq[i]
		}
		return float64(s) / length
	}
	ops := make([]OpStat, len(p.Ops))
	for i, o := range p.Ops {
		ops[i] = OpStat{
			Name: o.Name, Index: i, Weight: o.Weight / total,
			ObservedCount: opCount[i], ObservedShare: float64(opCount[i]) / length,
		}
	}
	m := Meta{
		Tool:             "zipftrace",
		ToolVersion:      Version,
		GeneratorVersion: GeneratorVersion,
		GoVersion:        runtime.Version(),
		Params:           p,
		SHA256:           hex.EncodeToString(h.Sum(nil)),
		Ops:              ops,
		DistinctKeys:     int64(len(freq)),
		Top1KeyShare:     top(1),
		Top10KeyShare:    top(10),
		Top1000Share:     top(1000),
	}
	if p.Format == "codes" {
		m.EffStride = stride
	}
	return m, nil
}

// metaPath derives the metadata path from the trace path:
// "dir/trace.json" -> "dir/trace.meta.json".
func metaPath(out string) string {
	return strings.TrimSuffix(out, filepath.Ext(out)) + ".meta.json"
}

// cli holds everything parsed from the command line.
type cli struct {
	params      Params
	out         string // trace path, "-" = stdout
	meta        string // metadata path, "" = none
	showVersion bool
}

// flagError marks an error the flag package has already printed.
type flagError struct{ error }

func (e flagError) Unwrap() error { return e.error }

// loadConfig reads a JSON file with the same fields as Params into p.
// Fields missing in the file keep their current value.
func loadConfig(path string, p *Params) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(p); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// parseArgs parses the command line. Precedence: defaults < -config file < flags.
func parseArgs(args []string, stderr io.Writer) (*cli, error) {
	fs := flag.NewFlagSet("zipftrace", flag.ContinueOnError)
	fs.SetOutput(stderr)
	d := defaults()

	var (
		keys, first, length, seed, stride int64
		s                                 float64
		permute                           bool
		format, opsStr, opsFile, config   string
		out, meta                         string
		showVersion                       bool
	)
	fs.StringVar(&config, "config", "", "JSON file with parameters (same fields as the .meta.json 'params'); flags override it")
	fs.Int64Var(&keys, "keys", d.Keys, "number of distinct keys")
	fs.Int64Var(&first, "first-key", d.FirstKey, "smallest key ID")
	fs.Int64Var(&length, "length", d.Length, "number of requests in the trace")
	fs.Float64Var(&s, "s", d.ZipfS, "Zipf exponent (>= 0, 0 = uniform)")
	fs.Int64Var(&seed, "seed", d.Seed, "random seed")
	fs.StringVar(&opsStr, "ops", DefaultOps, "operations with weights: name=weight,name=weight,... (weights are normalised)")
	fs.StringVar(&opsFile, "ops-file", "", "read operations from a file, one name=weight per line ('#' starts a comment)")
	fs.BoolVar(&permute, "permute", d.Permute, "scatter hot keys with a seeded random permutation")
	fs.StringVar(&format, "format", d.Format, "output format: codes | json | csv")
	fs.Int64Var(&stride, "stride", d.Stride, "codes format: code = key*stride + opIndex (0 = number of ops)")
	fs.StringVar(&out, "out", "zipftrace.json", "output trace file ('-' = stdout)")
	fs.StringVar(&meta, "meta", "", "metadata file (default: <out without extension>.meta.json; none when -out is '-')")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "zipftrace - deterministic Zipf request traces for load tests")
		fmt.Fprintln(stderr, "\nUsage: zipftrace [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return nil, flagError{err}
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	p := d
	if config != "" {
		if err := loadConfig(config, &p); err != nil {
			return nil, err
		}
	}
	if set["keys"] {
		p.Keys = keys
	}
	if set["first-key"] {
		p.FirstKey = first
	}
	if set["length"] {
		p.Length = length
	}
	if set["s"] {
		p.ZipfS = s
	}
	if set["seed"] {
		p.Seed = seed
	}
	if set["permute"] {
		p.Permute = permute
	}
	if set["format"] {
		p.Format = format
	}
	if set["stride"] {
		p.Stride = stride
	}
	if set["ops"] && set["ops-file"] {
		return nil, fmt.Errorf("-ops and -ops-file cannot be combined")
	}
	if set["ops"] {
		ops, err := ParseOps(opsStr)
		if err != nil {
			return nil, err
		}
		p.Ops = ops
	}
	if set["ops-file"] {
		ops, err := ParseOpsFile(opsFile)
		if err != nil {
			return nil, err
		}
		p.Ops = ops
	}

	c := &cli{params: p, out: out, meta: meta, showVersion: showVersion}
	if out != "-" && meta == "" {
		c.meta = metaPath(out)
	}
	return c, nil
}

// execute runs the tool; it is separate from main so it can be tested.
func execute(args []string, stdout, stderr io.Writer) error {
	c, err := parseArgs(args, stderr)
	if err != nil {
		return err
	}
	if c.showVersion {
		fmt.Fprintf(stdout, "zipftrace %s (generator %d, %s)\n", Version, GeneratorVersion, runtime.Version())
		return nil
	}
	if _, err := c.params.Validate(); err != nil {
		return err
	}

	var w io.Writer = stdout
	var f *os.File
	if c.out != "-" {
		if err := os.MkdirAll(filepath.Dir(c.out), 0o755); err != nil {
			return err
		}
		if f, err = os.Create(c.out); err != nil {
			return err
		}
		w = f
	}
	meta, err := Run(c.params, w)
	if f != nil {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(c.out) // do not leave a partial trace behind
		}
	}
	if err != nil {
		return err
	}
	if c.meta != "" {
		if err := os.MkdirAll(filepath.Dir(c.meta), 0o755); err != nil {
			return err
		}
		mb, _ := json.MarshalIndent(meta, "", "  ")
		if err := os.WriteFile(c.meta, append(mb, '\n'), 0o644); err != nil {
			return err
		}
	}

	var parts []string
	for _, o := range meta.Ops {
		parts = append(parts, fmt.Sprintf("%s %.1f%%", o.Name, o.ObservedShare*100))
	}
	fmt.Fprintf(stderr, "%s: %d requests, %s, top key %.2f%%, sha256 %s\n",
		c.out, c.params.Length, strings.Join(parts, ", "), meta.Top1KeyShare*100, meta.SHA256[:12])
	return nil
}

func main() {
	err := execute(os.Args[1:], os.Stdout, os.Stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	var fe flagError
	if errors.As(err, &fe) {
		os.Exit(2) // the flag package already printed the message
	}
	fmt.Fprintln(os.Stderr, "zipftrace:", err)
	os.Exit(1)
}
