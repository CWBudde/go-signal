//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
)

const (
	createNumber = "+12025550111"
	createACI    = "11111111-1111-4111-8111-111111111111"
	createPNI    = "22222222-2222-4222-8222-222222222222"
)

type creationPeer struct {
	elapsed     int64
	original    reg.Request
	t           *testing.T
	dir         *store.Dir
	journal     *store.Registration
	session     reg.Session
	resumeErr   error
	resumeRetry *int
	response    reg.Response
	failure     error
	requests    []reg.Request
	material    []byte
	closeOnPost bool
}

func creationOK(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func newCreationPeer(t *testing.T) *creationPeer {
	t.Helper()
	dir, err := store.OpenDir(filepath.Join(t.TempDir(), "data"), slog.Default())
	creationOK(t, err)
	peer := &creationPeer{
		t: t, dir: dir, session: reg.Session{ID: testSessionID, Verified: true},
		response: reg.Response{Acceptance: &reg.Acceptance{
			ACI: createACI, PNI: createPNI, Number: createNumber, DeviceID: 1,
		}},
	}
	peer.reopen()

	p := &store.Pending{
		Version: 1, Environment: "production", Number: createNumber, AttemptID: "attempt",
		Phase: store.PhaseStarting, Operation: store.OpStart,
	}
	creationOK(t, peer.journal.Save(p))
	p.Phase, p.Operation, p.SessionID = store.PhaseVerified, store.OpNone, testSessionID
	creationOK(t, peer.journal.Save(p))

	return peer
}

func (peer *creationPeer) Do(_ context.Context, req reg.Request) (reg.Response, error) {
	peer.requests = append(peer.requests, req)

	p := peer.load()
	if req.Operation == reg.Resume && p.Phase == store.PhaseLocked && p.Operation == store.OpNone &&
		req.SessionID == testSessionID {
		return reg.Response{Session: &peer.session, RetryAfter: peer.resumeRetry}, peer.resumeErr
	}

	peer.checkIntent(req, p)

	if peer.material == nil {
		peer.material = p.Material
		peer.original = req
	} else if !bytes.Equal(peer.material, p.Material) || !reflect.DeepEqual(peer.original, req) {
		peer.t.Fatal("creation changed after lock")
	}

	if peer.closeOnPost {
		creationOK(peer.t, peer.journal.Close())
	}

	return peer.response, peer.failure
}

func (peer *creationPeer) reopen() {
	if peer.journal != nil {
		creationOK(peer.t, peer.journal.Close())
	}

	j, err := peer.dir.LockRegistration(createNumber)
	creationOK(peer.t, err)
	peer.journal = j
	peer.t.Cleanup(func() { creationOK(peer.t, j.Close()) })
}

func (peer *creationPeer) load() *store.Pending {
	p, err := peer.journal.Load()
	creationOK(peer.t, err)

	return p
}

func (peer *creationPeer) checkIntent(req reg.Request, p *store.Pending) {
	if req.Operation != reg.Create || p.Operation != store.OpCreate ||
		req.Number != createNumber || req.Payload.SessionID != testSessionID {
		peer.t.Fatal("request without durable creation intent")
	}

	m, err := reg.DecodeMaterial(p.Material)
	creationOK(peer.t, err)

	if req.Payload.Password != m.Password || len(req.Payload.ACISignedPreKey.PublicKey) == 0 ||
		len(req.Payload.PNIPQLastResortPreKey.PublicKey) == 0 {
		peer.t.Fatal("missing account material")
	}
}

func (peer *creationPeer) service() *reg.Service {
	return reg.NewTestService(peer, func() time.Time { return time.Unix(100+peer.elapsed, 0) })
}

func (peer *creationPeer) run(want error) *reg.LockChallenge {
	peer.t.Helper()
	p := peer.load()

	challenge, err := peer.service().RunCreate(peer.t.Context(), peer.journal, p)
	if !errors.Is(err, want) {
		peer.t.Fatalf("got %v want %v", err, want)
	}

	if err != nil && (challenge != nil || p.Phase == store.PhaseAccepted) {
		peer.t.Fatal("released unresolved result")
	}

	return challenge
}

func TestRegistrationCreate(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	peer.failure, peer.response = reg.ErrUncertain, reg.Response{}
	peer.run(reg.ErrUncertain)
	peer.reopen()
	peer.run(reg.ErrUncertain)
	_, out, err := peer.service().RunSession(t.Context(), peer.journal, signal.RegistrationRequest{
		Number: createNumber,
	}, true)

	p := peer.load()
	if !errors.Is(err, reg.ErrUncertain) || out.Action != "uncertain" || len(peer.requests) != 1 ||
		p.Operation != store.OpCreate || !bytes.Equal(p.Material, peer.material) || p.ACI != "" {
		t.Fatal("ambiguous create")
	}

	creationOK(t, peer.journal.CheckFree())
}

func TestRegistrationCreateInvalid(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*reg.Acceptance){
		"missing ACI":  func(a *reg.Acceptance) { a.ACI = "" },
		"missing PNI":  func(a *reg.Acceptance) { a.PNI = "" },
		"wrong type":   func(a *reg.Acceptance) { a.ACI = "PNI:" + createACI },
		"malformed":    func(a *reg.Acceptance) { a.PNI = "invalid" },
		"zero":         func(a *reg.Acceptance) { a.PNI = "00000000-0000-0000-0000-000000000000" },
		"same":         func(a *reg.Acceptance) { a.PNI = createACI },
		"wrong number": func(a *reg.Acceptance) { a.Number = "+12025550112" },
		"secondary":    func(a *reg.Acceptance) { a.DeviceID = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			peer := newCreationPeer(t)
			change(peer.response.Acceptance)
			peer.run(reg.ErrUncertain)

			if peer.load().Operation != store.OpCreate {
				t.Fatal("accepted invalid identity")
			}
		})
	}
}

func TestRegistrationCreateSaveFailure(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	peer.closeOnPost = true
	peer.run(reg.ErrUncertain)
	peer.reopen()
	peer.run(reg.ErrUncertain)

	if len(peer.requests) != 1 || peer.load().Operation != store.OpCreate {
		t.Fatal("replayed unsaved acceptance")
	}
}

func TestRegistrationCreateCollision(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	creationOK(t, peer.dir.PutAccount(store.AccountEntry{Number: createNumber, ACI: createACI}))
	peer.run(store.ErrImportCollision)

	p := peer.load()
	if len(peer.requests) != 0 || len(p.Material) == 0 || p.Operation != store.OpNone {
		t.Fatal("collision")
	}
}

func TestRegistrationCreateRejected(t *testing.T) {
	t.Parallel()

	for _, failure := range []error{reg.ErrDenied, reg.ErrTransfer, reg.ErrExpired, reg.ErrRateLimited} {
		t.Run(failure.Error(), func(t *testing.T) {
			t.Parallel()
			peer := newCreationPeer(t)
			peer.failure, peer.response = failure, reg.Response{RetryAfter: new(12)}
			peer.run(failure)
			peer.reopen()
			peer.run(failure)

			p := peer.load()
			if len(peer.requests) != 1 || p.Phase != store.PhaseRejected || p.RetryAt == nil || p.RetryAt.Unix() != 112 {
				t.Fatal("lost definite rejection")
			}

			creationOK(t, peer.journal.Retire())
		})
	}
}

func (peer *creationPeer) locked() {
	peer.failure, peer.response = reg.ErrLocked, reg.Response{Lock: &reg.LockChallenge{TimeRemaining: time.Minute}}
	lock := peer.run(nil)
	peer.reopen()

	p := peer.load()
	if lock == nil || lock.SVR2Credentials != nil || p.Phase != store.PhaseLocked || p.LockUntil == nil ||
		p.LockUntil.Unix() != 160 || len(peer.requests) != 1 {
		peer.t.Fatal("lock without credentials")
	}
}

func TestRegistrationCreateRefresh(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	success := peer.response
	peer.locked()

	creds := &reg.Credentials{Username: "user", Password: "transient"}
	peer.response.Lock = &reg.LockChallenge{TimeRemaining: time.Second, SVR2Credentials: creds}

	lock := peer.run(nil)
	if lock == nil || lock.SVR2Credentials != creds || peer.load().LockUntil.Unix() != 101 {
		t.Fatal("missing renewed challenge")
	}

	peer.reopen()
	peer.failure, peer.response = nil, success

	peer.response.Acceptance.Number = ""
	if peer.run(nil) != nil {
		t.Fatal("unexpected challenge")
	}

	peer.reopen()
	peer.checkAccepted()

	if len(peer.requests) != 5 || peer.requests[1].Operation != reg.Resume || peer.requests[3].Operation != reg.Resume {
		t.Fatal("missing verified refresh")
	}
}

func (peer *creationPeer) checkAccepted() {
	p := peer.load()
	if p.Phase != store.PhaseAccepted || p.Operation != store.OpNone || p.ACI != createACI || p.PNI != createPNI ||
		p.DeviceID != 1 || p.LockUntil != nil || !bytes.Equal(p.Material, peer.material) {
		peer.t.Fatal("acceptance")
	}
}

func TestRegistrationCreateSession(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	peer.locked()
	peer.session.Verified = false
	peer.run(reg.ErrMalformed)
	peer.resumeErr = reg.ErrExpired
	peer.run(reg.ErrExpired)

	p := peer.load()
	if len(peer.requests) != 3 || p.Phase != store.PhaseRejected || p.LockUntil == nil {
		t.Fatal("invalid lock refresh")
	}
}

func TestRegistrationCreateRefreshDelay(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	peer.locked()
	peer.resumeErr, peer.resumeRetry = reg.ErrRateLimited, new(12)
	peer.run(reg.ErrRateLimited)
	peer.reopen()
	peer.resumeErr = nil
	peer.run(reg.ErrRateLimited)

	p := peer.load()
	if len(peer.requests) != 2 || p.RetryAt == nil || p.RetryAt.Unix() != 112 {
		t.Fatal("ignored retry delay")
	}
}

func TestRegistrationCreateUpgradeFailure(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)

	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()

	svc := reg.NewTestService(serverTransport(t, server), time.Now)
	_, err := svc.RunCreate(t.Context(), peer.journal, peer.load())
	checkError(t, err, reg.ErrTransport)
	peer.reopen()

	p := peer.load()
	if p.Operation != store.OpNone || p.Phase != store.PhaseVerified || len(p.Material) == 0 {
		t.Fatal("unsent creation frozen")
	}

	peer.run(nil)

	if !bytes.Equal(peer.load().Material, p.Material) {
		t.Fatal("keys changed")
	}

	peer.checkAccepted()

	// Even a confirmed handshake failure cannot authorize a retry if the
	// journal was closed before that result could be recorded.
	interrupted := newCreationPeer(t)
	interrupted.closeOnPost, interrupted.failure = true, err
	interrupted.response = reg.Response{}
	interrupted.run(reg.ErrUncertain)
	interrupted.reopen()
	interrupted.run(reg.ErrUncertain)

	if len(interrupted.requests) != 1 || interrupted.load().Operation != store.OpCreate {
		t.Fatal("retried without durable confirmation")
	}
}

func TestRegistrationCreateRecoveredRetry(t *testing.T) {
	t.Parallel()

	for _, failure := range []error{nil, reg.ErrLocked, reg.ErrUncertain} {
		test := newRestorePeer(t, svrSuccess)
		test.restore(nil)
		test.material = nil
		test.run(reg.ErrLocked)
		test.reopen()
		test.elapsed = 59
		test.run(reg.ErrLocked)

		if len(test.requests) != 2 {
			t.Fatal("early proof")
		}

		test.elapsed = 60

		test.failure = failure
		switch {
		case failure == nil:
			test.response = reg.Response{Acceptance: &reg.Acceptance{ACI: createACI, PNI: createPNI, DeviceID: 1}}
		case errors.Is(failure, reg.ErrUncertain):
			test.response = reg.Response{}
		}

		test.run(failure)
		test.reopen()

		if failure == nil {
			test.checkAccepted()
		} else {
			test.run(failure)
		}

		if len(test.requests) != 4 || test.requests[2].Operation != reg.Resume ||
			test.restores.Load() != 1 || test.reads != 1 {
			t.Fatal("unexpected proof retry or restore")
		}
	}
}
