//go:build !linux || (!cgo && !libsignal_go)

package registration

import (
	"context"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
)

type Service struct{}

func New() *Service { return &Service{} }
func (*Service) Register(context.Context, signal.RegistrationRequest) (signal.RegistrationResult, error) {
	return signal.RegistrationResult{Action: signal.ActionUnsupported}, store.ErrRegistrationUnsupported
}

func (s *Service) Verify(ctx context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	return s.Register(ctx, req)
}
