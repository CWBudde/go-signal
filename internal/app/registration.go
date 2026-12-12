package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/cwbudde/go-signal/internal/signal"
)

var ErrRegistrationNumber = errors.New("registration requires one E.164 number")

type Registrar interface {
	Register(ctx context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error)
	Verify(ctx context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error)
}

func Register(ctx context.Context, r Registrar, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	if !e164.MatchString(req.Number) {
		return signal.RegistrationResult{}, ErrRegistrationNumber
	}

	result, err := r.Register(ctx, req)
	if err != nil {
		return result, fmt.Errorf("register: %w", err)
	}

	return result, nil
}

func Verify(ctx context.Context, r Registrar, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	if !e164.MatchString(req.Number) {
		return signal.RegistrationResult{}, ErrRegistrationNumber
	}

	result, err := r.Verify(ctx, req)
	if err != nil {
		return result, fmt.Errorf("verify: %w", err)
	}

	return result, nil
}
