//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
)

func New() *Service { return &Service{transport: NewTransport(), now: time.Now, language: "en-US"} }

func (s *Service) Register(ctx context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	return s.run(ctx, req, false)
}

func (s *Service) Verify(ctx context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	return s.run(ctx, req, true)
}

func (s *Service) run(ctx context.Context, req signal.RegistrationRequest, verify bool,
) (signal.RegistrationResult, error) {
	if ctx.Err() != nil {
		return signal.RegistrationResult{}, publicError(ctx.Err())
	}

	if !numberPattern.MatchString(req.Number) {
		return signal.RegistrationResult{}, ErrInvalidRequest
	}

	dir, err := store.OpenDir(req.DataDir, slog.New(slog.DiscardHandler))
	if err != nil {
		return signal.RegistrationResult{}, store.ErrRegistrationState
	}

	j, err := dir.LockRegistration(req.Number)
	if err != nil {
		return signal.RegistrationResult{}, publicError(err)
	}

	defer func() { _ = j.Close() }()

	run := sessionRun{Service: s, journal: j, req: req, verify: verify}
	result, err := run.dispatch(ctx)

	return result, publicError(err)
}

// Select only fixed diagnostics. Wrapped errors can contain private paths or protocol data.
func publicError(err error) error {
	if err == nil {
		return nil
	}

	for _, safe := range []error{
		ErrPINUncertain, ErrUncertain, ErrPINMismatch, ErrPINUnavailable, ErrAttestation, ErrLocked,
		ErrDenied, ErrTransfer, ErrRateLimited, ErrExpired, ErrUnavailable, ErrNotReady, ErrInvalidRequest,
		ErrMalformed, ErrMaterial, context.Canceled, context.DeadlineExceeded, ErrTransport,
		store.ErrRegistrationBusy, store.ErrImportCollision, store.ErrAccountChanged,
		store.ErrAccountInUse, store.ErrAccountMissing,
	} {
		if errors.Is(err, safe) {
			return safe
		}
	}

	return store.ErrRegistrationState
}

func (run *sessionRun) dispatch(ctx context.Context) (signal.RegistrationResult, error) {
	j := run.journal

	p, err := j.Load()
	if err != nil {
		return run.result, publicError(err)
	}

	run.pending = p
	if p == nil {
		return run.fresh(ctx)
	}

	if p.Operation == store.OpCreate {
		return run.creationFailure(ErrUncertain)
	}

	switch p.Phase {
	case store.PhaseRejected:
		return run.rejected(ctx)
	case store.PhasePublished, store.PhaseReady:
		return run.setup(ctx, j, p)
	case store.PhaseAccepted:
		return run.install(ctx)
	case store.PhaseLocked, store.PhaseRecovered:
		if !run.verify {
			return run.creationFailure(ErrNotReady)
		}

		return run.complete(ctx)
	case store.PhaseSession, store.PhaseStarting, store.PhaseVerified:
		return run.startSession(ctx)
	}

	return run.result, store.ErrRegistrationState
}

func (run *sessionRun) fresh(ctx context.Context) (signal.RegistrationResult, error) {
	err := run.journal.CheckFree()
	if errors.Is(err, store.ErrImportCollision) {
		// A retired registration and an unrelated local account are indistinguishable here.
		run.result.Action, run.result.Next = signal.ActionUncertain, "account show -a "+run.req.Number
		return run.result, store.ErrImportCollision
	}

	if err != nil {
		return run.result, publicError(err)
	}

	return run.startSession(ctx)
}

func (run *sessionRun) rejected(ctx context.Context) (signal.RegistrationResult, error) {
	p := run.pending
	if run.verify || run.req.Resend || p.RetryAt != nil && run.now().Before(*p.RetryAt) {
		return run.creationFailure(rejectionError(p.Rejection))
	}

	if run.journal.Retire() != nil {
		return run.result, store.ErrRegistrationState
	}

	return run.startSession(ctx)
}

func (run *sessionRun) startSession(ctx context.Context) (signal.RegistrationResult, error) {
	var err error

	run.pending, run.result, err = run.session(ctx, run.journal, run.req, run.verify)
	if err != nil || run.pending == nil {
		return run.result, err
	}

	return run.complete(ctx)
}

func (run *sessionRun) complete(ctx context.Context) (signal.RegistrationResult, error) {
	challenge, err := run.create(ctx, run.journal, run.pending)
	if err == nil && challenge != nil {
		err = run.restore(ctx, run.journal, challenge, run.req)

		saved, loadErr := run.journal.Load()
		if loadErr != nil || saved == nil {
			return run.creationFailure(errors.Join(err, store.ErrRegistrationState))
		}

		run.pending = saved
		if err == nil {
			_, err = run.create(ctx, run.journal, saved)
		}
	}

	if err != nil {
		return run.creationFailure(err)
	}

	return run.install(ctx)
}

func (run *sessionRun) install(ctx context.Context) (signal.RegistrationResult, error) {
	err := run.publish(ctx, run.journal, run.pending)
	if err != nil {
		return signal.RegistrationResult{Action: signal.ActionVerified, Next: run.verifyCmd()}, err
	}

	return run.setup(ctx, run.journal, run.pending)
}

func (run *sessionRun) creationFailure(err error) (signal.RegistrationResult, error) {
	p := run.pending
	result := signal.RegistrationResult{Action: signal.ActionVerified, Next: run.verifyCmd()}

	switch {
	case errors.Is(err, ErrPINUncertain):
		result.Action = signal.ActionUncertain
	case errors.Is(err, ErrUncertain) || p.Operation == store.OpCreate:
		result.Action, result.Next = signal.ActionUncertain, "account show"
	case p.Phase == store.PhaseRejected:
		result.Action, result.Next = signal.ActionRegistrationRequired, run.registerCmd(false)

		result.RetryAfter = remaining(run.now(), later(p.RetryAt, p.LockUntil))
		if errors.Is(err, ErrRateLimited) {
			result.Action = signal.ActionRetryLater
		}

		if errors.Is(err, ErrTransfer) {
			result.Action = signal.ActionUnsupported
		}
	case errors.Is(err, ErrRateLimited):
		result.Action, result.RetryAfter = signal.ActionRetryLater, remaining(run.now(), p.RetryAt)
	case p.Phase == store.PhaseLocked:
		result.Action = signal.ActionLockRequired
		result.RetryAfter, result.AttemptsLeft = remaining(run.now(), p.LockUntil), p.AttemptsLeft
	}

	return result, err
}
