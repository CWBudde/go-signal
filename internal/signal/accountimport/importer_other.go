//go:build !linux && (cgo || libsignal_go)

package accountimport

import (
	"context"

	"github.com/cwbudde/go-signal/internal/signal"
)

// Import refuses before touching either path on platforms lacking publication support.
func (Importer) Import(context.Context, signal.AccountImportOptions) (signal.AccountImportResult, error) {
	return signal.AccountImportResult{}, signal.ErrUnsupportedAccountImport
}
