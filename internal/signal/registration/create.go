//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/cwbudde/go-signal/internal/store"
)

// create is only entered from an explicit verify. A saved creation intent
// without a definitive response cannot be resolved by refreshing the session.
func (s *Service) create(ctx context.Context, j *store.Registration, p *store.Pending) (*LockChallenge, error) {
	err := loadCreation(j, p)
	if err != nil {
		return nil, err
	}

	if p.Phase == store.PhaseLocked && p.RetryAt != nil && s.now().Before(*p.RetryAt) {
		return nil, ErrRateLimited
	}

	payload, err := s.prepareCreation(j, p)
	if err != nil {
		return nil, err
	}

	if p.Phase == store.PhaseLocked {
		err = s.checkLockedSession(ctx, j, p)
		if err != nil {
			return nil, err
		}
	}

	err = j.CheckFree()
	if err != nil {
		return nil, fmt.Errorf("check registration: %w", err)
	}

	p.Operation = store.OpCreate

	err = j.Save(p)
	if err != nil {
		return nil, fmt.Errorf("checkpoint creation: %w", err)
	}

	reply, err := s.transport.Do(ctx, Request{
		Operation: Create, Number: p.Number, SessionID: p.SessionID, Payload: payload,
	})

	return s.resolveCreation(j, p, reply, err, payload.AccountAttributes.RegistrationLock != "")
}

func loadCreation(j *store.Registration, p *store.Pending) error {
	saved, err := j.Load()
	if err != nil {
		return fmt.Errorf("load creation: %w", err)
	}

	if saved == nil || p == nil || saved.AttemptID != p.AttemptID {
		return store.ErrRegistrationState
	}

	*p = *saved
	switch {
	case p.Operation == store.OpCreate:
		return ErrUncertain
	case p.Operation == store.OpRestore:
		// Report the unresolved attempt before accepting fresh explicit input.
		p.Operation, p.AttemptsLeft = store.OpNone, nil
		return errors.Join(ErrPINUncertain, j.Save(p))
	case p.Phase == store.PhaseRejected:
		return rejectionError(p.Rejection)
	case p.Operation != store.OpNone || !slices.Contains([]store.RegistrationPhase{
		store.PhaseVerified, store.PhaseLocked, store.PhaseRecovered,
	}, p.Phase):
		return store.ErrRegistrationState
	}

	return nil
}

func (s *Service) prepareCreation(j *store.Registration, p *store.Pending) (RegistrationPayload, error) {
	if !validID(p.SessionID) {
		return RegistrationPayload{}, store.ErrRegistrationState
	}

	if p.Phase == store.PhaseVerified && len(p.Material) == 0 {
		m, err := NewMaterial()
		if err != nil {
			return RegistrationPayload{}, err
		}

		p.Material, err = m.Encode()
		if err != nil {
			return RegistrationPayload{}, err
		}

		err = j.Save(p)
		if err != nil {
			return RegistrationPayload{}, fmt.Errorf("checkpoint account keys: %w", err)
		}
	}

	return s.creationPayload(p)
}

func (s *Service) creationPayload(p *store.Pending) (RegistrationPayload, error) {
	m, err := DecodeMaterial(p.Material)
	if err != nil {
		return RegistrationPayload{}, ErrMaterial
	}

	recovered := len(m.RecoveredMaster) > 0
	if recovered && p.Phase == store.PhaseLocked {
		if p.LockUntil == nil || s.now().Before(*p.LockUntil) {
			return RegistrationPayload{}, ErrLocked
		}
	} else if recovered != (p.Phase == store.PhaseRecovered) {
		return RegistrationPayload{}, ErrMaterial
	}

	payload, err := m.Payload(p.SessionID)
	if err == nil && recovered {
		proof := mac256(m.RecoveredMaster, []byte("Registration Lock"))
		payload.AccountAttributes.RegistrationLock = hex.EncodeToString(proof)
	}

	return payload, err
}

func (s *Service) checkLockedSession(ctx context.Context, j *store.Registration, p *store.Pending) error {
	reply, err := s.transport.Do(ctx, Request{Operation: Resume, SessionID: p.SessionID})
	if errors.Is(err, ErrExpired) {
		return s.rejectCreation(j, p, store.RejectExpired, reply.RetryAfter)
	}

	if errors.Is(err, ErrRateLimited) && reply.RetryAfter != nil {
		p.RetryAt = deadline(s.now(), reply.RetryAfter)

		saveErr := j.Save(p)
		if saveErr != nil {
			return fmt.Errorf("save refresh delay: %w", saveErr)
		}
	}

	if err != nil {
		return fmt.Errorf("refresh registration: %w", err)
	}

	if reply.Session == nil || reply.Session.ID != p.SessionID || !reply.Session.Verified {
		return ErrMalformed
	}

	return nil
}

func (s *Service) resolveCreation(j *store.Registration, p *store.Pending,
	reply Response, failure error, proof bool,
) (*LockChallenge, error) {
	next := *p
	next.Operation = store.OpNone
	next.RetryAt = nil

	if errors.Is(failure, ErrUncertain) {
		return nil, failure
	}

	if errors.Is(failure, errUnsent) {
		err := j.CancelUnsentCreate(p.AttemptID)
		if err != nil {
			return nil, errors.Join(ErrUncertain, err)
		}

		p.Operation = store.OpNone

		return nil, failure
	}

	if failure != nil && !errors.Is(failure, ErrLocked) {
		return nil, s.rejectCreation(j, p, rejectionKind(failure), reply.RetryAfter)
	}

	if !s.applyCreation(&next, reply, failure) {
		return nil, errors.Join(ErrUncertain, ErrMalformed)
	}

	err := j.Save(&next)
	if err != nil {
		return nil, errors.Join(ErrUncertain, err)
	}

	*p = next

	if proof && reply.Lock != nil {
		return nil, ErrLocked
	}

	return reply.Lock, nil
}

func (s *Service) applyCreation(next *store.Pending, reply Response, failure error) bool {
	if failure != nil {
		if reply.Lock == nil || reply.Lock.TimeRemaining < 0 || reply.Acceptance != nil {
			return false
		}
		next.Phase = store.PhaseLocked
		next.LockUntil = new(s.now().Add(reply.Lock.TimeRemaining))

		return true
	}

	accepted := reply.Acceptance
	if accepted == nil || reply.Lock != nil || (accepted.Number != "" && accepted.Number != next.Number) {
		return false
	}
	// Save validates both distinct, canonical, nonzero UUIDs and device 1.
	next.Phase, next.LockUntil = store.PhaseAccepted, nil
	next.ACI, next.PNI, next.DeviceID = accepted.ACI, accepted.PNI, accepted.DeviceID

	return true
}

func rejectionKind(err error) store.RegistrationRejection {
	switch {
	case errors.Is(err, ErrDenied):
		return store.RejectDenied
	case errors.Is(err, ErrTransfer):
		return store.RejectTransfer
	case errors.Is(err, ErrExpired):
		return store.RejectExpired
	case errors.Is(err, ErrRateLimited):
		return store.RejectRateLimited
	default:
		return ""
	}
}

func rejectionError(kind store.RegistrationRejection) error {
	switch kind {
	case store.RejectDenied:
		return ErrDenied
	case store.RejectTransfer:
		return ErrTransfer
	case store.RejectExpired:
		return ErrExpired
	case store.RejectRateLimited:
		return ErrRateLimited
	default:
		return ErrUncertain
	}
}

func (s *Service) rejectCreation(j *store.Registration, p *store.Pending,
	kind store.RegistrationRejection, retry *int,
) error {
	if kind == "" {
		return ErrUncertain
	}

	next := *p
	next.Phase, next.Operation, next.Rejection = store.PhaseRejected, store.OpNone, kind
	next.RetryAt = deadline(s.now(), retry)

	err := j.Save(&next)
	if err != nil {
		return errors.Join(ErrUncertain, err)
	}

	*p = next

	return rejectionError(kind)
}
