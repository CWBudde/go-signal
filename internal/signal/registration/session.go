//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/google/uuid"
)

const smsDelivery = "sms"

type Service struct {
	transport Transport
	svr       *svrEndpoint
	now       func() time.Time
	language  string
}

type sessionRun struct {
	*Service

	verify  bool
	journal *store.Registration
	req     signal.RegistrationRequest
	pending *store.Pending
	result  signal.RegistrationResult
}

func (s *Service) session(ctx context.Context, j *store.Registration, req signal.RegistrationRequest, verify bool) (
	*store.Pending, signal.RegistrationResult, error,
) {
	run := sessionRun{Service: s, journal: j, req: req, verify: verify}

	err := run.advance(ctx)
	if err == nil && verify {
		return run.pending, run.result, nil
	}

	return nil, run.result, err
}

func (run *sessionRun) registerCmd(resend bool) string {
	next := "register " + run.req.Number
	if run.req.Voice {
		next += " --voice"
	}

	if resend {
		next += " --resend"
	}

	return next
}

func (run *sessionRun) verifyCmd() string { return "verify " + run.req.Number }

func (run *sessionRun) stop(action, next string, err error) error {
	run.result.Action = action
	run.result.Next = next

	return err
}

func (run *sessionRun) loadSession(ctx context.Context) error {
	p, err := run.journal.Load()
	if err != nil {
		return fmt.Errorf("load registration: %w", err)
	}

	run.pending = p
	switch {
	case p != nil && p.Operation == store.OpCreate:
		return run.stop(signal.ActionUncertain, "account show", ErrUncertain)
	case p == nil || p.Phase == store.PhaseStarting:
		return run.start(ctx)
	case p.Phase == store.PhaseSession || p.Phase == store.PhaseVerified:
		if run.wait(p.RetryRefresh, run.retryCommand(Resume)) {
			return ErrRateLimited
		}

		return run.exchange(ctx, Request{Operation: Resume}, store.OpNone)
	default:
		return store.ErrRegistrationState
	}
}

func (run *sessionRun) advance(ctx context.Context) error {
	err := run.loadSession(ctx)
	if err != nil {
		return err
	}

	if run.pending.Phase == store.PhaseVerified {
		return run.verified()
	}

	if run.verify {
		return run.enter(ctx)
	}

	return run.requestCode(ctx)
}

func (run *sessionRun) verified() error {
	if !run.verify {
		return run.stop(signal.ActionVerified, run.verifyCmd(), ErrNotReady)
	}

	run.result.Action = signal.ActionVerified

	return nil
}

func (run *sessionRun) start(ctx context.Context) error {
	if run.verify || run.req.Resend {
		return run.stop(signal.ActionRegistrationRequired, run.registerCmd(false), ErrNotReady)
	}

	err := run.journal.CheckFree()
	if err != nil {
		return fmt.Errorf("check registration: %w", err)
	}

	if run.pending != nil {
		if run.wait(run.pending.RetryAt, run.registerCmd(false)) {
			return ErrRateLimited
		}

		err = run.journal.Retire()
		if err != nil {
			return fmt.Errorf("retire registration: %w", err)
		}
	}

	run.pending = &store.Pending{
		Version: 1, Environment: "production", Number: run.req.Number,
		AttemptID: uuid.NewString(), Phase: store.PhaseStarting,
	}

	return run.exchange(ctx, Request{Operation: Start, Number: run.req.Number}, store.OpStart)
}

func (run *sessionRun) secret(ctx context.Context, kind signal.SecretKind) string {
	if run.req.Read == nil {
		return ""
	}

	data, err := run.req.Read(ctx, kind)
	if err != nil {
		return ""
	}

	return string(data)
}

func (run *sessionRun) enter(ctx context.Context) error {
	p := run.pending
	if p.NextVerificationAttempt == nil {
		return run.stop(signal.ActionRegistrationRequired, run.registerCmd(p.CodeRequested), ErrNotReady)
	}

	if run.wait(later(p.NextVerificationAttempt, p.RetryVerification), run.verifyCmd()) {
		return ErrRateLimited
	}

	code := strings.ReplaceAll(run.secret(ctx, signal.SecretCode), "-", "")
	if code == "" {
		return run.stop(signal.ActionCodeRequired, run.verifyCmd(), ErrNotReady)
	}

	err := run.exchange(ctx, Request{Operation: Verify, Code: code}, store.OpVerify)
	if err != nil {
		return err
	}

	if p.Phase == store.PhaseVerified {
		return run.verified()
	}

	run.result.RetryAfter = remaining(run.now(), p.NextVerificationAttempt)

	return run.stop(signal.ActionCodeRequired, run.verifyCmd(), ErrDenied)
}

func (run *sessionRun) requestCode(ctx context.Context) error {
	p := run.pending
	if p.CodeRequested && !run.req.Resend {
		if p.NextVerificationAttempt == nil {
			return run.stop(signal.ActionUncertain, run.registerCmd(true), ErrUncertain)
		}

		run.result.RetryAfter = remaining(run.now(), p.NextVerificationAttempt)

		return run.stop(signal.ActionCodeRequired, run.verifyCmd(), ErrNotReady)
	}

	if !p.AllowedToRequestCode {
		err := run.challenge(ctx)
		if err != nil {
			return err
		}

		if p.Phase == store.PhaseVerified {
			return run.verified()
		}
	}

	return run.deliver(ctx)
}

func (run *sessionRun) challenge(ctx context.Context) error {
	next := run.registerCmd(run.req.Resend)
	if !slices.Contains(run.pending.Challenges, "captcha") {
		return run.stop(signal.ActionUnsupported, next, ErrUnavailable)
	}

	if run.wait(run.pending.RetryAt, next) {
		return ErrRateLimited
	}

	token := strings.TrimPrefix(run.secret(ctx, signal.SecretCaptcha), "signalcaptcha://")
	if token == "" {
		return run.stop(signal.ActionCaptchaRequired, next, ErrNotReady)
	}

	err := run.exchange(ctx, Request{Operation: Captcha, Captcha: token}, store.OpCaptcha)
	if err != nil {
		return err
	}

	if run.pending.AllowedToRequestCode || run.pending.Phase == store.PhaseVerified {
		return nil
	}

	if slices.Contains(run.pending.Challenges, "captcha") {
		return run.stop(signal.ActionCaptchaRequired, next, ErrDenied)
	}

	return run.stop(signal.ActionUnsupported, next, ErrUnavailable)
}

func (run *sessionRun) deliver(ctx context.Context) error {
	delivery, intent, when, retry := smsDelivery, store.OpSMS, run.pending.NextSMS, run.pending.RetrySMS
	if run.req.Voice {
		delivery, intent, when, retry = "voice", store.OpVoice, run.pending.NextCall, run.pending.RetryCall
	}

	next := run.registerCmd(run.req.Resend)
	if when == nil {
		return run.stop(signal.ActionUnsupported, next, ErrUnavailable)
	}

	if run.wait(later(when, retry), next) {
		return ErrRateLimited
	}

	err := run.exchange(ctx, Request{Operation: Deliver, Delivery: delivery, Language: run.language}, intent)
	if err != nil {
		return err
	}

	if run.pending.Phase == store.PhaseVerified {
		return run.verified()
	}

	return run.stop(signal.ActionCodeRequested, run.verifyCmd(), nil)
}

func later(at, retry *time.Time) *time.Time {
	if retry != nil && (at == nil || retry.After(*at)) {
		return retry
	}

	return at
}

func deadline(now time.Time, delay *int) *time.Time {
	if delay == nil {
		return nil
	}

	return new(now.Add(time.Duration(*delay) * time.Second))
}

func remaining(now time.Time, at *time.Time) *int {
	if at == nil {
		return nil
	}

	delta := max(0, at.Sub(now))

	return new(int((delta + time.Second - 1) / time.Second))
}

func (run *sessionRun) wait(at *time.Time, next string) bool {
	delay := remaining(run.now(), at)
	if delay == nil || *delay == 0 {
		return false
	}

	run.result = signal.RegistrationResult{Action: signal.ActionRetryLater, Next: next, RetryAfter: delay}

	return true
}

func (run *sessionRun) exchange(ctx context.Context, req Request, op store.RegistrationOperation) error {
	p := run.pending

	req.SessionID = p.SessionID
	if op != store.OpNone {
		p.Operation = op

		err := run.journal.Save(p)
		if err != nil {
			return run.stop(signal.ActionUncertain, run.registerCmd(false), err)
		}
	}

	response, err := run.transport.Do(ctx, req)
	if errors.Is(err, ErrExpired) {
		return run.stop(signal.ActionRegistrationRequired, run.registerCmd(false), errors.Join(err, run.journal.Retire()))
	}

	saveErr := run.checkpoint(req, response, err)
	if saveErr != nil {
		return run.failure(req.Operation, errors.Join(ErrUncertain, saveErr))
	}

	if err != nil {
		run.result.RetryAfter = retryDelay(req, response)

		return run.failure(req.Operation, err)
	}

	return nil
}

// A recovered session and Retry-After constrain the same attempted operation.
func retryDelay(req Request, response Response) *int {
	state := response.Session
	if state == nil {
		return response.RetryAfter
	}

	var delay *int

	switch {
	case req.Operation == Verify:
		delay = state.NextVerificationAttempt
	case req.Operation == Deliver && req.Delivery == smsDelivery:
		delay = state.NextSMS
	case req.Operation == Deliver:
		delay = state.NextCall
	}

	if delay != nil && (response.RetryAfter == nil || *delay > *response.RetryAfter) {
		return delay
	}

	return response.RetryAfter
}

func (run *sessionRun) checkpoint(req Request, response Response, failure error) error {
	if req.Operation == Resume && errors.Is(failure, ErrRateLimited) && response.RetryAfter != nil {
		err := run.journal.DelayRefresh(*deadline(run.now(), response.RetryAfter))
		if err != nil {
			return fmt.Errorf("save refresh delay: %w", err)
		}

		return nil
	}

	// A definite rejection resolves this delivery intent. Preserve earlier
	// deliveries and active codes, but do not infer a delivery from this attempt.
	rejected := req.Operation == Deliver && failure != nil && !errors.Is(failure, ErrUncertain)
	if !rejected && !needsCheckpoint(req, response, failure) {
		return nil
	}

	if rejected {
		run.pending.Operation = store.OpNone
	}

	return run.saveResponse(req, response, failure == nil)
}

func needsCheckpoint(req Request, response Response, failure error) bool {
	return response.Session != nil || failure == nil || (response.RetryAfter != nil && req.Operation != Resume)
}

func (run *sessionRun) saveResponse(req Request, response Response, success bool) error {
	p := run.pending
	run.retry(req, response)

	if success || response.Session != nil {
		err := run.refresh(response.Session)
		if err != nil {
			return err
		}
	} else if p.Phase != store.PhaseStarting && req.Operation != Resume {
		p.Operation = store.OpNone
	}

	err := run.journal.Save(p)
	if err != nil {
		return fmt.Errorf("checkpoint registration: %w", err)
	}

	return nil
}

func (run *sessionRun) retry(req Request, response Response) {
	p := run.pending
	if response.RetryAfter != nil {
		retryAt := deadline(run.now(), response.RetryAfter)

		switch req.Operation {
		case Start, Captcha:
			p.RetryAt = retryAt
		case Verify:
			p.RetryVerification = retryAt
		case Deliver:
			if req.Delivery == smsDelivery {
				p.RetrySMS = retryAt
			} else {
				p.RetryCall = retryAt
			}
		case Resume, Create, Inventory, Upload:
		}
	}
}

func (run *sessionRun) refresh(state *Session) error {
	p := run.pending
	if state == nil || !validID(state.ID) || (p.SessionID != "" && p.SessionID != state.ID) ||
		(p.Phase == store.PhaseVerified && !state.Verified) {
		return ErrMalformed
	}

	now := run.now()
	p.SessionID = state.ID
	p.RetryRefresh = nil

	p.Phase = store.PhaseSession
	if state.Verified {
		p.Phase = store.PhaseVerified
	}

	p.CodeRequested = p.CodeRequested || deliveryPending(p) || state.NextVerificationAttempt != nil
	p.Operation = store.OpNone
	p.Challenges = state.RequestedInformation
	p.AllowedToRequestCode = state.AllowedToRequestCode
	p.NextSMS = deadline(now, state.NextSMS)
	p.NextCall = deadline(now, state.NextCall)
	p.NextVerificationAttempt = deadline(now, state.NextVerificationAttempt)

	return nil
}

func deliveryPending(p *store.Pending) bool {
	return p.Operation == store.OpSMS || p.Operation == store.OpVoice
}

func (run *sessionRun) retryCommand(operation Operation) string {
	if run.verify {
		return run.verifyCmd()
	}

	return run.registerCmd(run.req.Resend || operation == Deliver && run.pending.CodeRequested)
}

func (run *sessionRun) failure(operation Operation, err error) error {
	next := run.retryCommand(operation)

	switch {
	case operation == Start && errors.Is(err, ErrMalformed):
		return run.stop(signal.ActionRegistrationRequired, next, err)
	case errors.Is(err, ErrUncertain):
		return run.stop(signal.ActionUncertain, next, err)
	case errors.Is(err, ErrUnavailable):
		return run.stop(signal.ActionUnsupported, next, err)
	case errors.Is(err, ErrRateLimited):
		return run.stop(signal.ActionRetryLater, next, err)
	case operation == Verify:
		return run.stop(signal.ActionCodeRequired, next, err)
	case operation == Captcha:
		return run.stop(signal.ActionCaptchaRequired, next, err)
	default:
		return run.stop(signal.ActionRetryLater, next, err)
	}
}
