package store

import (
	"bytes"
	"os"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store/operationgen"
)

// TestOperationRegistryIsGenerated keeps operation.go a pure product of
// operation_table.txt: the committed file must equal the generator output.
func TestOperationRegistryIsGenerated(t *testing.T) {
	table, err := os.ReadFile("operation_table.txt")
	if err != nil {
		t.Fatal(err)
	}
	generated, err := operationgen.Generate(table)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile("operation.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, generated) {
		t.Fatal("operation.go is stale; run `go generate ./internal/store` in services/gateway")
	}
}
