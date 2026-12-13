//go:build !linux || (!cgo && !libsignal_go)

package registration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cwbudde/go-signal/internal/signal"
	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
)

func TestRegistrationSetupUnsupported(t *testing.T) {
	t.Parallel()
	req := signal.RegistrationRequest{
		Number: "+12025550111", DataDir: filepath.Join(t.TempDir(), "data"),
		Read: func(context.Context, signal.SecretKind) ([]byte, error) {
			t.Fatal("prompted")
			return nil, os.ErrInvalid
		},
	}

	service := reg.New()
	for _, verify := range []bool{false, true} {
		run := service.Register
		if verify {
			run = service.Verify
		}

		result, err := run(t.Context(), req)
		if !errors.Is(err, store.ErrRegistrationUnsupported) || result.Action != signal.ActionUnsupported {
			t.Fatal(err)
		}

		_, err = os.Stat(req.DataDir)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("created state")
		}
	}
}
