package zipftrace_test

import (
	"fmt"
	"io"
	"log"

	"github.com/Stralax/zipftrace"
)

func Example() {
	p := zipftrace.DefaultParams()
	p.Keys = 1000
	p.Length = 10
	p.Format = "csv"
	p.Ops, _ = zipftrace.ParseOps("read=9,write=1")

	meta, err := zipftrace.Run(p, io.Discard) // or a file, os.Stdout, ...
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(meta.Ops[0].Name, meta.Ops[1].Name, meta.DistinctKeys > 0)
	// Output: read write true
}
