package output_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/cwbudde/go-signal/internal/output"
	"github.com/cwbudde/go-signal/internal/signal"
)

func TestAccountImportZeroCounts(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	printer := output.New(&buf, output.JSON, nil)

	err := printer.AccountImport(signal.AccountImportResult{Excluded: []string{"attachments"}})
	if err != nil {
		t.Fatal(err)
	}

	var result struct {
		AccountImport struct {
			Counts map[string]uint64 `json:"counts"`
		} `json:"accountImport"`
	}

	err = json.Unmarshal(buf.Bytes(), &result)
	if err != nil || len(result.AccountImport.Counts) != 10 {
		t.Fatal("missing zero counts", err)
	}
}
