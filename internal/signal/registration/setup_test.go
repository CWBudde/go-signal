//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/cwbudde/go-signal/internal/signal"
	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

type setupPeer struct {
	t           *testing.T
	password    string
	failure     error
	inventories int
	uploads     int
	aciReady    bool
}

func (peer *setupPeer) Do(_ context.Context, req reg.Request) (reg.Response, error) {
	if req.Auth.Username != createACI+".1" || req.Auth.Password != peer.password {
		peer.t.Fatal("incorrect credentials")
	}

	if req.Operation == reg.Inventory {
		if req.PNI != (peer.inventories%2 == 1) {
			peer.t.Fatal("wrong inventory")
		}

		peer.inventories++

		count := 0
		if !req.PNI && peer.aciReady {
			count = 100
		}

		return reg.Response{Inventory: &reg.Counts{EC: count, PQ: count}}, peer.failure
	}

	return peer.upload(req)
}

func (peer *setupPeer) upload(req reg.Request) (reg.Response, error) {
	if req.Operation != reg.Upload || peer.inventories != 2 || req.PNI != peer.aciReady {
		peer.t.Fatal("premature or repeated upload")
	}

	peer.checkBatch(req.Keys)
	peer.uploads++

	if !req.PNI {
		return reg.Response{}, reg.ErrUncertain
	}

	return reg.Response{}, nil
}

func (peer *setupPeer) checkBatch(batch *reg.KeyBatch) {
	if len(batch.EC) != 100 || len(batch.PQ) != 100 || len(batch.Identity) != 33 {
		peer.t.Fatal("wrong key batch")
	}

	for _, key := range batch.PQ {
		if key["keyId"] == uint32(1) || key["signature"] == nil {
			peer.t.Fatal("last resort or unsigned key")
		}
	}
}

func TestRegistrationSetup(t *testing.T) {
	t.Parallel()
	creation := newCreationPeer(t)
	creation.run(nil)
	m, err := reg.DecodeMaterial(creation.material)
	creationOK(t, err)
	creationOK(t, creation.journal.Close())
	peer := &setupPeer{t: t, password: m.Password, failure: reg.ErrDenied}
	service := reg.NewTestService(peer, time.Now)
	req := signal.RegistrationRequest{DataDir: creation.dir.Path(), Number: createNumber}

	result, err := service.Verify(t.Context(), req)
	if !errors.Is(err, reg.ErrDenied) || result.Action != "published" || peer.uploads != 0 {
		t.Fatal("bad credentials", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = service.Verify(ctx, req)
	if !errors.Is(err, context.Canceled) || peer.inventories != 1 {
		t.Fatal("canceled", err)
	}

	checkLostUpload(t, creation, peer, service, req)
	finishSetup(t, creation, peer, service, req)
}

func checkLostUpload(t *testing.T, creation *creationPeer, peer *setupPeer, service *reg.Service,
	req signal.RegistrationRequest,
) {
	t.Helper()

	peer.failure = nil
	for i := range 2 {
		peer.inventories = 0

		result, err := service.Verify(t.Context(), req)
		if !errors.Is(err, reg.ErrUncertain) || result.Action != "published" || peer.uploads != 1 || peer.inventories != 2 {
			t.Fatal("lost reply", err)
		}

		creation.reopen()

		if p := creation.load(); p == nil || p.Operation != store.OpSetup || p.UploadScope != "aci" {
			t.Fatal("retired early")
		}

		creationOK(t, creation.journal.Close())

		if i == 0 {
			checkFailedInventory(t, creation, peer, service, req)
		}
	}
}

func checkFailedInventory(t *testing.T, creation *creationPeer, peer *setupPeer, service *reg.Service,
	req signal.RegistrationRequest,
) {
	t.Helper()

	peer.inventories = 0
	peer.failure = reg.ErrRateLimited

	_, err := service.Verify(t.Context(), req)
	if !errors.Is(err, reg.ErrRateLimited) {
		t.Fatal(err)
	}

	creation.reopen()

	if p := creation.load(); p == nil || p.UploadScope != "aci" {
		t.Fatal("failed inventory lost intent")
	}

	creationOK(t, creation.journal.Close())

	peer.failure = nil
}

func finishSetup(t *testing.T, creation *creationPeer, peer *setupPeer, service *reg.Service,
	req signal.RegistrationRequest,
) {
	t.Helper()

	peer.aciReady = true
	peer.inventories = 0
	result, err := service.Verify(t.Context(), req)
	creationOK(t, err)

	if peer.uploads != 2 || result.Action != "ready" || result.Account == nil || result.Account.DeviceID != 1 {
		t.Fatal("premature readiness")
	}

	creation.reopen()

	if creation.load() != nil {
		t.Fatal("pending after success")
	}

	creationOK(t, creation.journal.Close())

	result, err = service.Verify(t.Context(), req)
	if err == nil || result.Next != "account show -a "+createNumber || result.Action == "" {
		t.Fatal("lost stdout")
	}
}

func TestRegistrationSetupWire(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		user, password, ok := req.BasicAuth()
		if !ok || user+":"+password != createACI+".1:"+wireCanary {
			t.Error("wrong handshake")
			return
		}

		conn, err := websocket.Accept(writer, req, nil)
		if err != nil {
			t.Error(err)
			return
		}

		defer func() { _ = conn.CloseNow() }()

		_, raw, err := conn.Read(req.Context())

		var msg signalpb.WebSocketMessage
		if err != nil || proto.Unmarshal(raw, &msg) != nil ||
			msg.GetRequest().GetPath() != "/v2/keys?identity=pni" || msg.GetRequest().GetVerb() != "GET" {
			t.Error("wrong inventory request")
			return
		}

		push, _ := proto.Marshal(&signalpb.WebSocketMessage{
			Type:    signalpb.WebSocketMessage_REQUEST.Enum(),
			Request: &signalpb.WebSocketRequestMessage{Path: new("/api/v1/queue/empty")},
		})
		_ = conn.Write(req.Context(), websocket.MessageBinary, push)
		_ = conn.Write(req.Context(), websocket.MessageBinary, replyFrame(t, 1, 200, `{"count":3,"pqCount":4}`))
	}))
	defer server.Close()

	reply, err := serverTransport(t, server).Do(t.Context(), reg.Request{
		Operation: reg.Inventory, PNI: true,
		Auth: reg.Credentials{Username: createACI + ".1", Password: wireCanary},
	})
	creationOK(t, err)

	if reply.Inventory == nil || *reply.Inventory != (reg.Counts{EC: 3, PQ: 4}) {
		t.Fatal("inventory")
	}
}

func TestRegistrationSetupDispatch(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name    string
		failure error
		restore bool
		action  string
		want    error
	}{
		{"ambiguous", reg.ErrUncertain, false, signal.ActionUncertain, reg.ErrUncertain},
		{"denied", reg.ErrDenied, false, "registration_required", reg.ErrDenied},
		{"interrupted PIN", reg.ErrLocked, true, signal.ActionUncertain, reg.ErrPINUncertain},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			creation := newCreationPeer(t)
			creation.response = reg.Response{}

			creation.failure = testCase.failure
			if testCase.restore {
				creation.response.Lock = &reg.LockChallenge{TimeRemaining: time.Minute}
				creation.run(nil)
				p := creation.load()
				p.Operation = store.OpRestore
				creationOK(t, creation.journal.Save(p))
			} else {
				creation.run(testCase.want)
			}

			creationOK(t, creation.journal.Close())
			req := signal.RegistrationRequest{DataDir: creation.dir.Path(), Number: createNumber}

			result, err := creation.service().Verify(t.Context(), req)
			if !errors.Is(err, testCase.want) || result.Action != testCase.action || len(creation.requests) != 1 {
				t.Fatal(result, err)
			}
		})
	}
}

func TestRegistrationSetupRevalidatesPrimary(t *testing.T) {
	t.Parallel()

	for _, phase := range []store.RegistrationPhase{store.PhasePublished, store.PhaseReady} {
		t.Run(string(phase), func(t *testing.T) {
			t.Parallel()
			creation := newCreationPeer(t)
			creation.run(nil)
			p := creation.load()
			creationOK(t, creation.service().RunPublish(t.Context(), creation.journal, p))

			p.Operation = store.OpSetup
			creationOK(t, creation.journal.Save(p))

			if phase == store.PhaseReady {
				p.Phase, p.Operation = phase, store.OpNone
				creationOK(t, creation.journal.Save(p))
			}

			opened, err := creation.journal.OpenPublication(t.Context(), p)
			creationOK(t, err)
			device, err := opened.Store.DeviceByACI(t.Context(), uuid.MustParse(createACI))
			creationOK(t, err)
			peer := &setupPeer{t: t, password: device.Password, failure: reg.ErrDenied}
			creationOK(t, device.PNIPreKeyStore.RemoveSignedPreKey(t.Context(), 1))
			creationOK(t, errors.Join(opened.Store.Close(), opened.Lock.Unlock(), creation.journal.Close()))

			req := signal.RegistrationRequest{DataDir: creation.dir.Path(), Number: createNumber}
			result, err := reg.NewTestService(peer, time.Now).Verify(t.Context(), req)

			creation.reopen()

			saved := creation.load()
			if !errors.Is(err, reg.ErrMaterial) || result.Action != signal.ActionPublished || peer.inventories != 0 ||
				saved == nil || saved.Phase != phase || saved.Operation != p.Operation {
				t.Fatal("missing signed prekey allowed setup or retirement", err)
			}
		})
	}
}
