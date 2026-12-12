//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/cwbudde/go-signal/internal/signal"
	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/libsignal-go/noise"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
)

func svrBytes(t *testing.T, data string) []byte {
	t.Helper()

	decoded, err := hex.DecodeString(data)
	creationOK(t, err)

	return decoded
}

func TestRegistrationSVR2Vectors(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{" ١२３𝟜 ": "1234", " é١ ": "e\u0301١", "  ": "", "\xff": ""} {
		if string(reg.NormalizePIN([]byte(raw))) != want {
			t.Fatal("normalization")
		}
	}
	// libsignal account-keys/src/hash.rs decrypt_known_ciphertext.
	key := [32]byte(svrBytes(t, "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"))

	data := svrBytes(t, "f27036915a60d704b04d452ef0d55a5d1668e7d91339daba9c950d985b7556471d13cc609e59eec62fb1ce27f5c5a342")
	if hex.EncodeToString(reg.DecodeMaster(key, data)) !=
		"202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f" {
		t.Fatal("master")
	}

	for _, offset := range []int{0, 47} {
		bad := bytes.Clone(data)

		bad[offset] ^= 1
		if reg.DecodeMaster(key, bad) != nil {
			t.Fatal("accepted modified ciphertext")
		}
	}
}

const (
	// Independent libargon2 + HMAC-SHA256 vector for 1234, svr-user, Q3 production group and master 0x2a.
	svrAccess  = "c124ffed07f8f3c1705dff90f6821297222f1f501ff3c81dafba1cf2449aaf06"
	svrSuccess = "123408011230d61640a1e1c48e2df8671f58904140add94a8ca63a75d009" +
		"80b48bc89aa3906396d320bf625002685cfb7f68c33e0e36"
)

type restorePeer struct {
	*creationPeer

	serviceUnderTest *reg.Service
	responseData     []byte
	restores         atomic.Int32
	reads            int
	challenge        *reg.LockChallenge
}

func newRestorePeer(t *testing.T, response string) *restorePeer {
	t.Helper()
	test := &restorePeer{creationPeer: newCreationPeer(t), responseData: svrBytes(t, response)}
	test.challenge = &reg.LockChallenge{
		TimeRemaining:   time.Minute,
		SVR2Credentials: &reg.Credentials{Username: "svr-user", Password: "svr-password"},
	}
	test.failure, test.response = reg.ErrLocked, reg.Response{Lock: test.challenge}
	test.run(nil)
	test.serviceUnderTest = test.service()
	server := httptest.NewTLSServer(http.HandlerFunc(test.serve))
	t.Cleanup(server.Close)

	transport, ok := server.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport")
	}

	tlsConfig := transport.TLSClientConfig
	test.serviceUnderTest.SetSVR("wss"+strings.TrimPrefix(server.URL, "https"), tlsConfig, response != "bad0")

	return test
}

func validUpgrade(r *http.Request) bool {
	user, pass, ok := r.BasicAuth()

	return ok && user == "svr-user" && pass == "svr-password" &&
		r.URL.Path == "/v1/fdbbacdc0c043d0d53fe1440f62728de0386f45ab0a275bd8f99e03a02af355e"
}

func (test *restorePeer) serve(writer http.ResponseWriter, request *http.Request) {
	if !validUpgrade(request) {
		test.t.Error("SVR endpoint or authentication")
		return
	}

	conn, err := websocket.Accept(writer, request, nil)
	if err != nil {
		test.t.Error("upgrade")
		return
	}

	defer func() { _ = conn.CloseNow() }()

	ctx := request.Context()

	static, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		test.t.Error(err)
		return
	}

	if conn.Write(ctx, websocket.MessageBinary, static.PublicKey().Bytes()) != nil {
		test.t.Error("start")
		return
	}

	_, initial, err := conn.Read(ctx)
	if bytes.Equal(test.responseData, []byte{0xba, 0xd0}) {
		if err == nil {
			test.t.Error("wrote after bad evidence")
		}

		return
	}

	if err != nil {
		test.t.Error("initial")
		return
	}

	test.finishHandshake(ctx, conn, static.Bytes(), initial)
}

func (test *restorePeer) finishHandshake(ctx context.Context, conn *websocket.Conn, key, initial []byte) {
	server, err := noise.NewResponder(noise.NKhfs, key, bytes.NewReader(bytes.Repeat([]byte{9}, 4096)))
	if err != nil {
		test.t.Error(err)
		return
	}

	msg, err := server.ReadMessage(initial)
	if err != nil || len(msg) != 0 {
		test.t.Error("handshake payload")
		return
	}

	reply, err := server.WriteMessage(nil)
	if err != nil || conn.Write(ctx, websocket.MessageBinary, reply) != nil {
		test.t.Error("reply")
		return
	}

	channel, err := server.Transport()
	if err != nil {
		test.t.Error(err)
		return
	}

	test.respond(ctx, conn, channel)
}

func (test *restorePeer) respond(ctx context.Context, conn *websocket.Conn, channel *noise.Transport) {
	kind, data, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageBinary {
		test.t.Error("read")
		return
	}

	test.restores.Add(1)

	request, err := channel.Recv(data)
	if err != nil || hex.EncodeToString(request) != "1a220a20"+svrAccess {
		test.t.Error("access key or framing")
		return
	}

	pending, err := test.journal.Load()
	if err != nil || pending.Operation != store.OpRestore {
		test.t.Error("missing durable intent")
		return
	}

	if len(test.responseData) == 0 {
		return
	}

	encrypted, err := channel.Send(test.responseData)
	if err != nil || conn.Write(ctx, websocket.MessageBinary, encrypted) != nil {
		test.t.Error("restore response")
	}
}

func (test *restorePeer) restore(want error) {
	test.t.Helper()

	err := test.serviceUnderTest.RunRestore(test.t.Context(), test.journal, test.challenge, signal.RegistrationRequest{
		Number: createNumber, Read: func(_ context.Context, kind signal.SecretKind) ([]byte, error) {
			if kind != signal.SecretPIN {
				test.t.Fatal("wrong prompt")
			}

			test.reads++

			return []byte(" ١२３𝟜 "), nil
		},
	})
	if !errors.Is(err, want) {
		test.t.Fatalf("restore got %v want %v", err, want)
	}

	saved, err := json.Marshal(test.load())
	creationOK(test.t, err)

	if bytes.Contains(saved, []byte("svr-")) || bytes.Contains(saved, []byte("١२３𝟜")) || len(test.requests) != 1 {
		test.t.Fatal("saved credentials or fallback POST")
	}
}

func TestRegistrationSVR2Limits(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name, data string
		want       error
		attempts   int
	}{
		{"mismatch", "120408031804", reg.ErrPINMismatch, 4},
		{"exhausted", "12020803", reg.ErrPINMismatch, 0},
		{"missing", "12020802", reg.ErrPINUnavailable, -1},
		{"disconnect", "", reg.ErrPINUncertain, -1},
		{"corrupt", svrSuccess[:len(svrSuccess)-2] + "ff", reg.ErrPINUncertain, -1},
		{"wrong response", "0a020801", reg.ErrPINUncertain, -1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			test := newRestorePeer(t, scenario.data)
			test.restore(scenario.want)
			test.reopen()

			p := test.load()
			if scenario.attempts >= 0 && (p.AttemptsLeft == nil || *p.AttemptsLeft != scenario.attempts) {
				t.Fatal("attempt count")
			}

			if scenario.attempts == 0 {
				test.restore(reg.ErrPINUnavailable)
			}

			test.checkRestart(t, p, scenario.want)

			if test.restores.Load() != 1 || test.reads != 1 || len(test.requests) != 1 {
				t.Fatal("retried")
			}
		})
	}
}

func TestRegistrationSVR2Refusal(t *testing.T) {
	t.Parallel()
	test := newRestorePeer(t, "bad0")
	creds := test.challenge.SVR2Credentials
	test.challenge.SVR2Credentials = nil
	test.restore(reg.ErrPINUnavailable)

	if test.reads != 0 || test.load().LockUntil.Unix() != 160 {
		t.Fatal("missing wait guidance")
	}

	test.challenge.SVR2Credentials = creds
	test.restore(reg.ErrAttestation)

	if test.restores.Load() != 0 || test.load().Operation != store.OpNone {
		t.Fatal("bad evidence")
	}
}

func TestRegistrationSVR2(t *testing.T) {
	t.Parallel()
	test := newRestorePeer(t, svrSuccess)
	test.restore(nil)
	test.reopen()
	p := test.load()
	m, err := reg.DecodeMaterial(p.Material)
	creationOK(t, err)

	if p.Phase != store.PhaseRecovered || m.EntropyPool != "" ||
		!bytes.Equal(m.RecoveredMaster, bytes.Repeat([]byte{42}, 32)) {
		t.Fatal("lost recovery")
	}

	storageKey, err := mstore.DeriveStorageServiceKey(m.RecoveredMaster)
	creationOK(t, err)

	if hex.EncodeToString(storageKey[:]) != "3f31b618172a9f8ad45e290788e6176736e6161d4ea0e8050f8553521f59c200" {
		t.Fatal("storage key")
	}

	test.material = nil // The recovered master replaces provisional entropy.
	test.run(reg.ErrLocked)

	attrs := test.requests[1].Payload.AccountAttributes
	if attrs.RegistrationLock != "3a40e25812e6c20cca76a602451dd2bc7484553514438cade320c2aef54e10d1" ||
		hex.EncodeToString(attrs.RecoveryPassword) != "91f959cfee39676dedd028bc8bbbd1e91ffa6a42c57754d095fe8abe7f0d4f56" {
		t.Fatal("wrong lock or recovery password")
	}

	test.run(reg.ErrLocked)

	if len(test.requests) != 2 || test.restores.Load() != 1 {
		t.Fatal("repeated proof or recovery")
	}
}

func (test *restorePeer) checkRestart(t *testing.T, p *store.Pending, want error) {
	t.Helper()

	if p.Phase != store.PhaseLocked || !bytes.Equal(p.Material, test.material) {
		t.Fatal("lost lock")
	}

	if errors.Is(want, reg.ErrPINUncertain) {
		if p.Operation != store.OpRestore {
			t.Fatal("lost uncertainty")
		}

		test.run(reg.ErrPINUncertain)

		if test.load().Operation != store.OpNone {
			t.Fatal("uncertainty not acknowledged")
		}
	}
}

func TestRegistrationSVR2Accepted(t *testing.T) {
	t.Parallel()
	test := newRestorePeer(t, svrSuccess)
	before, err := reg.DecodeMaterial(test.material)
	creationOK(t, err)
	test.restore(nil)
	test.reopen()
	test.material = nil
	test.failure = nil
	test.response = reg.Response{Acceptance: &reg.Acceptance{
		ACI: createACI, PNI: createPNI, Number: createNumber, DeviceID: 1,
	}}
	test.run(nil)
	p := test.load()
	after, err := reg.DecodeMaterial(p.Material)
	creationOK(t, err)

	if p.Phase != store.PhaseAccepted || test.restores.Load() != 1 || len(test.requests) != 2 ||
		!bytes.Equal(before.ACI.Identity, after.ACI.Identity) || !bytes.Equal(before.PNI.Identity, after.PNI.Identity) ||
		before.Password != after.Password || len(after.RecoveredMaster) != 32 {
		t.Fatal("incorrect acceptance after restore")
	}
}

func TestRegistrationSVR2StreamSafePIN(t *testing.T) {
	t.Parallel()

	const joiner = "\u034f"

	marks := strings.Repeat("\u0301", 30)

	literal := "a" + marks + joiner + "\u0301"
	if string(reg.NormalizePIN([]byte(literal))) != literal {
		t.Fatal("lost literal grapheme joiner")
	}

	for _, pin := range []string{"a" + marks + "\u0301", literal + marks} {
		if len(reg.NormalizePIN([]byte(pin))) != 0 {
			t.Fatal("accepted a PIN changed by stream-safe normalization")
		}
	}

	test := newRestorePeer(t, "bad0")

	err := test.serviceUnderTest.RunRestore(t.Context(), test.journal, test.challenge, signal.RegistrationRequest{
		Number: createNumber,
		Read:   func(context.Context, signal.SecretKind) ([]byte, error) { return []byte("a" + marks + "\u0301"), nil },
	})
	if !errors.Is(err, reg.ErrLocked) || test.load().Operation != store.OpNone {
		t.Fatal("started recovery with an altered PIN")
	}
}
