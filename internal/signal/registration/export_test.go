//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
)

func NewTestService(transport Transport, now func() time.Time) *Service {
	return &Service{transport: transport, now: now, language: "de-DE"}
}

func (s *Service) RunSession(ctx context.Context, j *store.Registration, req signal.RegistrationRequest, verify bool) (
	*store.Pending, signal.RegistrationResult, error,
) {
	return s.session(ctx, j, req, verify)
}

func (s *Service) RunCreate(ctx context.Context, j *store.Registration, p *store.Pending) (*LockChallenge, error) {
	return s.create(ctx, j, p)
}
