// Command configgen writes configs/sparkclaw.default.json from the Go
// configuration defaults (config.RepositoryDefault). Run it through
// `go generate ./internal/config`.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

func main() {
	out := flag.String("out", "", "path of the generated sparkclaw.default.json")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "configgen: -out is required")
		os.Exit(2)
	}
	raw, err := config.RepositoryDefaultJSON()
	if err != nil {
		fmt.Fprintln(os.Stderr, "configgen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "configgen:", err)
		os.Exit(1)
	}
}
