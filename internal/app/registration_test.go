package app_test

import (
	"context"
	"testing"

	"github.com/cwbudde/go-signal/internal/app"
	"github.com/cwbudde/go-signal/internal/signal"
)

type testRegistrar struct{ calls []string }

func (r *testRegistrar) Register(_ context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	r.calls = append(r.calls, "register "+req.Number)
	return signal.RegistrationResult{RetryAfter: new(0)}, nil
}

func (r *testRegistrar) Verify(_ context.Context, req signal.RegistrationRequest) (signal.RegistrationResult, error) {
	r.calls = append(r.calls, "verify "+req.Number)
	return signal.RegistrationResult{AttemptsLeft: new(0)}, nil
}

func TestRegistrationSession(t *testing.T) {
	t.Parallel()

	reg := new(testRegistrar)

	for _, number := range []string{
		"", "+01", "+1234567890123456", "12025550111", " +12025550111", "+12 +34",
		app.SelfRecipient,
	} {
		req := signal.RegistrationRequest{Number: number}

		_, err := app.Register(t.Context(), reg, req)
		if err == nil {
			t.Fatalf("register accepted %q", number)
		}

		_, err = app.Verify(t.Context(), reg, req)
		if err == nil {
			t.Fatalf("verify accepted %q", number)
		}
	}

	if len(reg.calls) != 0 {
		t.Fatal(reg.calls)
	}
}

func TestRegistrationSessionZero(t *testing.T) {
	t.Parallel()

	reg := new(testRegistrar)
	req := signal.RegistrationRequest{Number: "+12025550111"}

	result, err := app.Register(t.Context(), reg, req)
	if err != nil || result.RetryAfter == nil || *result.RetryAfter != 0 {
		t.Fatal("lost zero delay")
	}

	result, err = app.Verify(t.Context(), reg, req)
	if err != nil || result.AttemptsLeft == nil || *result.AttemptsLeft != 0 {
		t.Fatal("lost zero attempts")
	}

	if len(reg.calls) != 2 || reg.calls[0] != "register +12025550111" || reg.calls[1] != "verify +12025550111" {
		t.Fatal(reg.calls)
	}
}
