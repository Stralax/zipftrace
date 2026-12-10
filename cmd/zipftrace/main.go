// Command zipftrace writes a deterministic request trace for load tests
// (k6, wrk, custom tools, ...) and a .meta.json file next to it with the
// parameters, the SHA-256 of the trace and the observed statistics.
//
// The generator itself is the library package github.com/Stralax/zipftrace.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Stralax/zipftrace"
)

// metaPath derives the metadata path from the trace path:
// "dir/trace.json" -> "dir/trace.meta.json".
func metaPath(out string) string {
	return strings.TrimSuffix(out, filepath.Ext(out)) + ".meta.json"
}

// cli holds everything parsed from the command line.
type cli struct {
	params      zipftrace.Params
	out         string // trace path, "-" = stdout
	meta        string // metadata path, "" = none
	showVersion bool
}

// flagError marks an error the flag package has already printed.
type flagError struct{ error }

func (e flagError) Unwrap() error { return e.error }

// loadConfig reads a JSON file with the same fields as Params into p.
// Fields missing in the file keep their current value.
func loadConfig(path string, p *zipftrace.Params) error {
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
	d := zipftrace.DefaultParams()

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
	fs.StringVar(&opsStr, "ops", zipftrace.DefaultOps, "operations with weights: name=weight,name=weight,... (weights are normalised)")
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
		ops, err := zipftrace.ParseOps(opsStr)
		if err != nil {
			return nil, err
		}
		p.Ops = ops
	}
	if set["ops-file"] {
		ops, err := zipftrace.ParseOpsFile(opsFile)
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
		fmt.Fprintf(stdout, "zipftrace %s (generator %d, %s)\n", zipftrace.Version, zipftrace.GeneratorVersion, runtime.Version())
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
	meta, err := zipftrace.Run(c.params, w)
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
