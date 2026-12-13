//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
)

const (
	testSessionID = "private"
	testVoice     = "voice"
)

type sessionPeer struct {
	elapsed   int64
	dir       *store.Dir
	t         *testing.T
	journal   *store.Registration
	req       signal.RegistrationRequest
	state     reg.Session
	want      []reg.Operation
	failure   error
	retry     *int
	recovered *reg.Session
	breakSave bool
	reads     []signal.SecretKind
}

func newSessionPeer(t *testing.T) *sessionPeer {
	t.Helper()

	dir, err := store.OpenDir(filepath.Join(t.TempDir(), "data"), slog.Default())
	if err != nil {
		t.Fatal(err)
	}

	const number = "+12025550111"

	j, err := dir.LockRegistration(number)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		err := j.Close()
		if err != nil {
			t.Error(err)
		}
	})

	return &sessionPeer{
		t: t, dir: dir, journal: j, req: signal.RegistrationRequest{Number: number},
		state: reg.Session{ID: testSessionID, AllowedToRequestCode: true, NextSMS: new(0)},
	}
}

func (peer *sessionPeer) Do(_ context.Context, req reg.Request) (reg.Response, error) {
	t := peer.t
	if len(peer.want) == 0 || peer.want[0] != req.Operation {
		t.Fatalf("unexpected operation %v, remaining %v", req.Operation, peer.want)
	}

	peer.want = peer.want[1:]
	p := peer.load()

	if req.Operation != reg.Start && req.SessionID != testSessionID {
		t.Fatal("lost session")
	}

	peer.intent(req, p)

	if peer.breakSave {
		err := peer.journal.Close()
		if err != nil {
			t.Fatal(err)
		}
	}

	if len(peer.want) == 0 && peer.failure != nil {
		return reg.Response{RetryAfter: peer.retry, Session: peer.recovered}, peer.failure
	}

	return reg.Response{Session: &peer.state}, nil
}

func (peer *sessionPeer) intent(req reg.Request, p *store.Pending) {
	t := peer.t

	switch req.Operation {
	case reg.Start:
		peer.checkIntent(p.Operation, store.OpStart, req.Number, peer.req.Number)
	case reg.Captcha:
		peer.checkIntent(p.Operation, store.OpCaptcha, req.Captcha, "test-token")

		peer.state = reg.Session{ID: testSessionID, AllowedToRequestCode: true, NextSMS: new(0)}
	case reg.Deliver:
		peer.delivery(req, p)
	case reg.Verify:
		peer.checkIntent(p.Operation, store.OpVerify, req.Code, "123456")
	case reg.Resume:
	case reg.Create, reg.Inventory, reg.Upload:
		t.Fatal("unexpected creation")
	}
}

func (peer *sessionPeer) checkIntent(got, want store.RegistrationOperation, value, expected string) {
	if got != want || value != expected {
		peer.t.Fatalf("wrong intent or input for %s", want)
	}
}

func (peer *sessionPeer) delivery(req reg.Request, p *store.Pending) {
	t := peer.t
	if req.Language != "de-DE" {
		t.Fatal("language")
	}

	if peer.req.Voice {
		if req.Delivery != testVoice || p.Operation != store.OpVoice {
			t.Fatal("voice intent")
		}
	} else if req.Delivery != "sms" || p.Operation != store.OpSMS {
		t.Fatal("sms intent")
	}

	if peer.failure == nil {
		peer.state.NextVerificationAttempt = new(0)
	}
}

func (peer *sessionPeer) read(_ context.Context, kind signal.SecretKind) ([]byte, error) {
	peer.reads = append(peer.reads, kind)
	if kind == signal.SecretCaptcha {
		return []byte("signalcaptcha://test-token"), nil
	}

	return []byte("123-456"), nil
}

func (peer *sessionPeer) load() *store.Pending {
	p, err := peer.journal.Load()
	if err != nil {
		peer.t.Fatal(err)
	}

	return p
}

func (peer *sessionPeer) run(verify bool, action string, ops ...reg.Operation) signal.RegistrationResult {
	t := peer.t
	t.Helper()

	peer.want = ops
	svc := reg.NewTestService(peer, func() time.Time { return time.Unix(100+peer.elapsed, 0) })

	p, out, err := svc.RunSession(t.Context(), peer.journal, peer.req, verify)
	if len(peer.want) != 0 || out.Action != action {
		t.Fatalf("remaining %v, got %q want %q err %v", peer.want, out.Action, action, err)
	}

	success := action == "code_requested" || action == "verified" && verify
	if (err == nil) != success || !success && out.Next == "" {
		t.Fatalf("action %q next %q error %v", action, out.Next, err)
	}

	if success && verify {
		peer.checkVerified(p)
	}

	peer.checkFailure(err)

	return out
}

func TestRegistrationSession(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.state.NextCall = new(0)
	peer.run(false, "code_requested", reg.Start, reg.Deliver)
	peer.run(false, "code_required", reg.Resume)
	peer.req.Resend = true
	peer.state.NextSMS = nil
	peer.run(false, "unsupported", reg.Resume)
	peer.state.NextSMS = new(5)

	result := peer.run(false, "retry_later", reg.Resume)
	if result.RetryAfter == nil || *result.RetryAfter != 5 {
		t.Fatal("sms cooldown")
	}

	peer.state.NextSMS = new(0)
	peer.run(false, "code_requested", reg.Resume, reg.Deliver)
}

func TestRegistrationSessionCaptcha(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.state = reg.Session{ID: testSessionID, RequestedInformation: []string{"pushChallenge"}}
	peer.run(false, "unsupported", reg.Start)
	peer.state.RequestedInformation = []string{"captcha"}
	peer.run(false, "captcha_required", reg.Resume)
	peer.req.Read = peer.read
	peer.run(false, "code_requested", reg.Resume, reg.Captcha, reg.Deliver)

	if len(peer.reads) != 1 || peer.reads[0] != signal.SecretCaptcha {
		t.Fatal(peer.reads)
	}
}

func TestRegistrationSessionCode(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.run(true, "registration_required")
	peer.req.Voice = true
	peer.state.NextCall = new(0)
	peer.run(false, "code_requested", reg.Start, reg.Deliver)
	peer.req.Voice = false
	peer.run(true, "code_required", reg.Resume)
	peer.req.Read = peer.read
	peer.state.NextVerificationAttempt = new(3)
	peer.run(true, "retry_later", reg.Resume)
	peer.state.NextSMS = new(7)
	peer.state.NextVerificationAttempt = new(0)
	peer.run(true, "code_required", reg.Resume, reg.Verify)
	peer.failure = reg.ErrUncertain
	peer.run(true, "uncertain", reg.Resume, reg.Verify)
	peer.failure = nil
	peer.state.Verified = true
	peer.run(true, "verified", reg.Resume)

	if len(peer.reads) != 2 || peer.reads[0] != signal.SecretCode {
		t.Fatal(peer.reads)
	}
}

func TestRegistrationSessionInterruption(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.failure = reg.ErrUncertain
	peer.run(false, "uncertain", reg.Start, reg.Deliver)
	peer.failure = nil
	peer.state.NextVerificationAttempt = nil

	result := peer.run(false, "uncertain", reg.Resume)
	if !strings.Contains(result.Next, "--resend") {
		t.Fatal("missing explicit resend")
	}

	peer.run(false, "uncertain", reg.Resume)
	peer.req.Resend = true
	peer.run(false, "code_requested", reg.Resume, reg.Deliver)
	peer.failure = reg.ErrExpired
	peer.run(true, "registration_required", reg.Resume)

	if peer.load() != nil {
		t.Fatal("expired session retained")
	}
}

func TestRegistrationSessionStart(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.state.ID = ""
	peer.run(false, "registration_required", reg.Start)
	peer.run(true, "registration_required")
	peer.state.ID = testSessionID
	peer.breakSave = true
	peer.run(false, "uncertain", reg.Start)
}

func TestRegistrationSessionCreation(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.run(false, "code_requested", reg.Start, reg.Deliver)
	peer.state.Verified = true
	peer.run(true, "verified", reg.Resume)
	p := peer.load()
	p.Material = []byte("frozen")
	p.Operation = store.OpCreate

	err := peer.journal.Save(p)
	if err != nil {
		t.Fatal(err)
	}

	peer.run(true, "uncertain")
}

func TestRegistrationSessionRetry(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.run(false, "code_requested", reg.Start, reg.Deliver)
	peer.req.Read = peer.read
	peer.failure = reg.ErrRateLimited
	peer.retry = new(9)
	peer.run(true, "retry_later", reg.Resume, reg.Verify)
	peer.failure = nil

	result := peer.run(true, "retry_later", reg.Resume)
	if result.RetryAfter == nil || *result.RetryAfter != 9 {
		t.Fatal("lost Retry-After")
	}

	peer.req.Resend = true
	peer.run(false, "code_requested", reg.Resume, reg.Deliver)
}

func (peer *sessionPeer) checkVerified(p *store.Pending) {
	if p == nil || p.Phase != store.PhaseVerified || peer.load().Phase != store.PhaseVerified {
		peer.t.Fatal("missing verified checkpoint")
	}
}

func TestRegistrationSessionStartRetry(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.failure = reg.ErrRateLimited
	peer.retry = new(6)
	peer.run(false, "retry_later", reg.Start)
	peer.failure = nil

	result := peer.run(false, "retry_later")
	if result.RetryAfter == nil || *result.RetryAfter != 6 {
		t.Fatal("lost start retry")
	}
}

func TestRegistrationSessionDeliveryRetry(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.failure = reg.ErrRateLimited
	peer.retry = new(6)

	first := peer.run(false, "retry_later", reg.Start, reg.Deliver)
	if first.Next != "register "+peer.req.Number {
		t.Fatal("wrong first delivery guidance")
	}

	peer.failure = nil

	result := peer.run(false, "retry_later", reg.Resume)
	if result.RetryAfter == nil || *result.RetryAfter != 6 {
		t.Fatal("lost delivery retry")
	}

	peer.req.Voice = true
	peer.state.NextCall = new(0)
	peer.run(false, "code_requested", reg.Resume, reg.Deliver)
}

func TestRegistrationSessionResumeRetry(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.failure = reg.ErrUncertain
	peer.run(false, "uncertain", reg.Start, reg.Deliver)
	peer.failure = reg.ErrRateLimited
	peer.retry = new(2)
	peer.run(false, "retry_later", reg.Resume)

	creationOK(t, peer.journal.Close())
	journal, err := peer.dir.LockRegistration(peer.req.Number)
	creationOK(t, err)

	defer journal.Close()

	peer.journal = journal
	peer.elapsed = 1

	result := peer.run(true, "retry_later")
	if result.RetryAfter == nil || *result.RetryAfter != 1 || result.Next != "verify "+peer.req.Number ||
		peer.load().Operation != store.OpSMS {
		t.Fatal("erased interrupted delivery")
	}

	peer.elapsed = 2
	peer.failure = nil
	peer.run(false, "uncertain", reg.Resume)
}

func (peer *sessionPeer) checkFailure(err error) {
	if peer.failure != nil && !errors.Is(err, peer.failure) {
		peer.t.Fatal("lost typed failure")
	}
}

func TestRegistrationSessionVerifyRetry(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.run(false, "code_requested", reg.Start, reg.Deliver)
	peer.failure = reg.ErrTransport

	result := peer.run(true, "retry_later", reg.Resume)
	if result.Next != "verify "+peer.req.Number {
		t.Fatal("failed refresh must resume verify")
	}
}

func TestRegistrationSessionRecoveredVerification(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name   string
		delay  int
		header *int
		want   int
	}{
		{"no header", 30, nil, 30},
		{"zero", 0, nil, 0},
		{"shorter header", 30, new(6), 30},
		{"later header", 4, new(10), 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			peer := newSessionPeer(t)
			peer.run(false, "code_requested", reg.Start, reg.Deliver)
			peer.req.Read = peer.read
			peer.failure = reg.ErrRateLimited
			peer.retry = test.header
			peer.recovered = &reg.Session{ID: testSessionID, NextVerificationAttempt: new(test.delay), NextSMS: new(90)}

			result := peer.run(true, "retry_later", reg.Resume, reg.Verify)
			if result.RetryAfter == nil || *result.RetryAfter != test.want {
				t.Fatalf("expected %d seconds", test.want)
			}
		})
	}
}

func TestRegistrationSessionRejectedVoice(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.req.Voice = true
	peer.state.NextCall = new(0)
	peer.failure = reg.ErrRateLimited
	peer.recovered = &reg.Session{ID: testSessionID, AllowedToRequestCode: true, NextCall: new(15), NextSMS: new(80)}

	result := peer.run(false, "retry_later", reg.Start, reg.Deliver)
	if result.Next != "register "+peer.req.Number+" --voice" || result.RetryAfter == nil || *result.RetryAfter != 15 {
		t.Fatal("wrong voice guidance")
	}

	peer.failure = nil
	peer.run(false, "code_requested", reg.Resume, reg.Deliver)
}

func TestRegistrationSessionRejectedResend(t *testing.T) {
	t.Parallel()
	peer := newSessionPeer(t)
	peer.run(false, "code_requested", reg.Start, reg.Deliver)
	peer.req.Resend = true
	peer.failure = reg.ErrRateLimited
	peer.recovered = &reg.Session{ID: testSessionID, NextSMS: new(5), NextVerificationAttempt: new(0)}

	result := peer.run(false, "retry_later", reg.Resume, reg.Deliver)
	if result.Next != "register "+peer.req.Number+" --resend" || result.RetryAfter == nil || *result.RetryAfter != 5 {
		t.Fatal("wrong resend guidance")
	}

	peer.req.Resend = false
	peer.failure = nil
	peer.run(false, "code_required", reg.Resume)
}
