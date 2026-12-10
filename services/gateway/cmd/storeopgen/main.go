// Command storeopgen writes internal/store/operation.go from the store
// operation table. Run it through `go generate ./internal/store`.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store/operationgen"
)

func main() {
	table := flag.String("table", "", "path of operation_table.txt")
	out := flag.String("out", "", "path of the generated operation.go")
	flag.Parse()
	if *table == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "storeopgen: -table and -out are required")
		os.Exit(2)
	}
	raw, err := os.ReadFile(*table)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storeopgen:", err)
		os.Exit(1)
	}
	source, err := operationgen.Generate(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storeopgen:", *table+":", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, source, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "storeopgen:", err)
		os.Exit(1)
	}
}
