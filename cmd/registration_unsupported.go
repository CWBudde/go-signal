//go:build !linux || (!cgo && !libsignal_go)

package cmd

import (
	"context"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/spf13/cobra"
)

const registrationSupported = false

func readRegistrationInput(context.Context, *cobra.Command, signal.SecretKind, int32) ([]byte, error) {
	return nil, store.ErrRegistrationUnsupported
}
