//go:build !linux || (!cgo && !libsignal_go)

package cmd_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cwbudde/go-signal/cmd"
	"github.com/cwbudde/go-signal/internal/store"
)

func TestRegistrationCommandUnsupported(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "missing")

	for _, verb := range []string{"register", "verify"} {
		var out, diagnostics bytes.Buffer

		root := cmd.NewRootCmd(noLiveClient(t))
		root.SetOut(&out)
		root.SetErr(&diagnostics)
		root.SetArgs([]string{dataDirFlag, dir, verb, "+12025550111"})

		err := root.ExecuteContext(t.Context())
		if !errors.Is(err, store.ErrRegistrationUnsupported) || out.String() != "Registration: unsupported\n" ||
			diagnostics.Len() != 0 {
			t.Fatal(out.String(), err)
		}

		_, err = os.Stat(dir)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("created data directory")
		}
	}
}
