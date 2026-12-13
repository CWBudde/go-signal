//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/web"
	"google.golang.org/protobuf/proto"
)

const (
	wireCanary  = "canary"
	number      = "+12025550111"
	sessionID   = "canary!_"
	sessionPath = "/v1/verification/session"
	jsonHeader  = "content-type: application/json"
	sessionBody = `{"id":"canary!_","verified":false,"allowedToRequestCode":true,"nextSms":0,` +
		`"nextVerificationAttempt":123}`
)

func peer(t *testing.T, respond func(*websocket.Conn, []byte)) registration.Transport {
	t.Helper()

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.RequestURI() != web.WebsocketPath || req.UserAgent() != web.UserAgent ||
			req.Header.Get("Authorization") != "" || req.Header.Get("X-Signal-Agent") != web.SignalAgent {
			t.Error("wrong handshake")
		}

		conn, err := websocket.Accept(writer, req, nil)
		if err != nil {
			t.Error("upgrade")
			return
		}
		defer func() { _ = conn.CloseNow() }()

		kind, data, err := conn.Read(req.Context())
		if err != nil || kind != websocket.MessageBinary {
			t.Error("expected binary")
			return
		}

		respond(conn, data)
	}))
	t.Cleanup(server.Close)

	return serverTransport(t, server)
}

func TestRegistrationWire(t *testing.T) { //nolint:paralleltest // Captures global logs.
	var (
		writes atomic.Int32
		logs   bytes.Buffer
	)

	old := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	transport := peer(t, func(_ *websocket.Conn, frame []byte) {
		writes.Add(1)

		want := &signalpb.WebSocketMessage{
			Type: signalpb.WebSocketMessage_REQUEST.Enum(),
			Request: &signalpb.WebSocketRequestMessage{
				Id: proto.Uint64(1), Verb: new("PUT"), Path: new(sessionPath + "/canary%21_/code"),
				Headers: []string{jsonHeader}, Body: []byte(`{"code":"canary-code"}`),
			},
		}

		wantFrame, err := proto.Marshal(want)
		if err != nil || !bytes.Equal(frame, wantFrame) {
			t.Error("wire contract")
		}
	})

	_, err := transport.Do(t.Context(), registration.Request{
		Operation: registration.Verify,
		SessionID: sessionID, Code: "canary-code",
	})
	if writes.Load() != 1 || !errors.Is(err, registration.ErrUncertain) {
		t.Fatal("missing or repeated request")
	}

	if strings.Contains(logs.String(), wireCanary) {
		t.Fatal("log leak")
	}
}

func serverTransport(t *testing.T, server *httptest.Server) registration.Transport {
	t.Helper()

	client, ok := server.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("missing TLS test transport")
	}

	return registration.NewTestTransport("wss"+strings.TrimPrefix(server.URL, "https"), client.TLSClientConfig)
}

func TestRegistrationWireConnection(t *testing.T) {
	t.Parallel()

	var redirects atomic.Int32

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path != web.WebsocketPath {
			redirects.Add(1)
			return
		}

		http.Redirect(writer, req, "/canary", http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	req := registration.Request{Operation: registration.Start, Number: number}
	_, err := serverTransport(t, server).Do(t.Context(), req)
	checkError(t, err, registration.ErrTransport)

	if redirects.Load() != 0 {
		t.Fatal("followed redirect")
	}

	origin := "wss" + strings.TrimPrefix(server.URL, "https")
	_, err = registration.NewTestTransport(origin, &tls.Config{ServerName: "canary.invalid"}).Do(t.Context(), req)
	checkError(t, err, registration.ErrTransport)
}

func checkError(t *testing.T, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Fatalf("expected %v", want)
	}

	checkChain(t, err)
}

func checkChain(t *testing.T, err error) {
	t.Helper()

	if err == nil {
		return
	}

	if strings.Contains(err.Error(), wireCanary) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatal("error leak")
	}

	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range multi.Unwrap() {
			checkChain(t, child)
		}
	}

	checkChain(t, errors.Unwrap(err))
}

func TestRegistrationWireDeadline(t *testing.T) {
	t.Parallel()

	for _, timeout := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		transport := peer(t, func(conn *websocket.Conn, _ []byte) {
			if !timeout {
				cancel()
			}

			_, _, _ = conn.Read(t.Context())
		})
		_, err := transport.Do(ctx, registration.Request{Operation: registration.Start, Number: number})

		cancel()
		checkError(t, err, registration.ErrUncertain)

		if timeout {
			checkError(t, err, context.DeadlineExceeded)
		} else {
			checkError(t, err, context.Canceled)
		}
	}
}

func replyFrame(t *testing.T, msgID uint64, status uint32, body string) []byte {
	t.Helper()

	frame, err := proto.Marshal(&signalpb.WebSocketMessage{
		Type: signalpb.WebSocketMessage_RESPONSE.Enum(),
		Response: &signalpb.WebSocketResponseMessage{
			Id: &msgID, Status: &status, Body: []byte(body),
			Headers: []string{jsonHeader, "Retry-After: 0"}, Message: new(wireCanary),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	return frame
}

func TestRegistrationWireInvalid(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"", ".", "..", "a/b", "a%2fb", "x?y", "x#y", "x\r\n", "💬"} {
		_, err := registration.NewTestTransport("invalid", nil).Do(t.Context(),
			registration.Request{Operation: registration.Resume, SessionID: id})
		checkError(t, err, registration.ErrInvalidRequest)
	}

	for _, frame := range [][]byte{
		replyFrame(t, 2, 200, sessionBody), replyFrame(t, 1, 200, "null"), replyFrame(t, 1, 200, `{"id":"other"}`),
		replyFrame(t, 1, 200, `{"id":"canary!_","verified":null}`),
		replyFrame(t, 1, 200, `{"id":"canary!_","allowedToRequestCode":null}`),
		replyFrame(t, 1, 200, `{"id":"canary!_","requestedInformation":null}`),
		replyFrame(t, 1, 200, `{"id":"canary!_","requestedInformation":[null]}`),
		replyFrame(t, 1, 200, `{"id":"canary!_","nextSms":-1}`), replyFrame(t, 1, 200, wireCanary),
		[]byte(wireCanary),
		{},
		make([]byte, 1<<20+1),
	} {
		transport := peer(t, func(conn *websocket.Conn, _ []byte) {
			_ = conn.Write(t.Context(), websocket.MessageBinary, frame)
		})
		_, err := transport.Do(t.Context(), registration.Request{
			Operation: registration.Verify,
			SessionID: sessionID, Code: "123",
		})
		checkError(t, err, registration.ErrMalformed)
		checkError(t, err, registration.ErrUncertain)
	}
}

func createRequest() registration.Request {
	key := registration.SignedPreKey{KeyID: 1, PublicKey: []byte{2}, Signature: []byte{3}}

	return registration.Request{Operation: registration.Create, Number: number, Payload: registration.RegistrationPayload{
		SessionID: sessionID, Password: wireCanary, SkipDeviceTransfer: true,
		AccountAttributes: registration.AccountAttributes{
			FetchesMessages: true, RegistrationID: 1, PNIRegistrationID: 2, RecoveryPassword: []byte{4},
			Capabilities: map[string]bool{"foo": true},
		},
		ACIIdentityKey: []byte{1}, PNIIdentityKey: []byte{2},
		ACISignedPreKey: key, PNISignedPreKey: key, ACIPQLastResortPreKey: key, PNIPQLastResortPreKey: key,
	}}
}

const (
	acceptedBody = `{"uuid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","pni":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"}`
	keyJSON      = `{"keyId":1,"publicKey":"Ag==","signature":"Aw=="}`
	payloadJSON  = `{"sessionId":"canary!_","accountAttributes":{"fetchesMessages":true,"pniRegistrationId":2,` +
		`"recoveryPassword":"BA==","registrationId":1,"unidentifiedAccessKey":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],` +
		`"unrestrictedUnidentifiedAccess":false,"capabilities":{"foo":true},"discoverableByPhoneNumber":false},` +
		`"skipDeviceTransfer":true,"aciIdentityKey":"AQ==","pniIdentityKey":"Ag==","aciSignedPreKey":` + keyJSON +
		`,"pniSignedPreKey":` + keyJSON + `,"aciPqLastResortPreKey":` + keyJSON + `,"pniPqLastResortPreKey":` + keyJSON + `}`
)

type wireCase struct {
	req                registration.Request
	method, path, body string
	headers            []string
}

func wireCases() []wireCase {
	const path = sessionPath + "/canary%21_"

	jsonHeaders := []string{jsonHeader}

	return []wireCase{
		{
			registration.Request{Operation: registration.Start, Number: number},
			http.MethodPost, sessionPath, `{"number":"+12025550111"}`, jsonHeaders,
		},
		{
			registration.Request{Operation: registration.Resume, SessionID: sessionID},
			"GET", path, "", nil,
		},
		{
			registration.Request{Operation: registration.Captcha, SessionID: sessionID, Captcha: wireCanary},
			"PATCH", path, `{"captcha":"canary"}`, jsonHeaders,
		},
		{
			registration.Request{Operation: registration.Deliver, SessionID: sessionID, Delivery: "sms", Language: "de-DE"},
			http.MethodPost, path + "/code", `{"client":"MAU","transport":"sms"}`,
			[]string{"accept-language: de-DE", jsonHeader},
		},
		{
			registration.Request{Operation: registration.Deliver, SessionID: sessionID, Delivery: "voice"},
			http.MethodPost, path + "/code", `{"client":"MAU","transport":"voice"}`, jsonHeaders,
		},
		{
			registration.Request{Operation: registration.Verify, SessionID: sessionID, Code: wireCanary},
			"PUT", path + "/code", `{"code":"canary"}`, jsonHeaders,
		},
		{
			createRequest(), http.MethodPost, "/v1/registration", payloadJSON,
			[]string{jsonHeader, "authorization: Basic KzEyMDI1NTUwMTExOmNhbmFyeQ=="},
		},
	}
}

func TestRegistrationWireOperations(t *testing.T) {
	t.Parallel()

	for _, test := range wireCases() {
		body := sessionBody
		if test.req.Operation == registration.Create {
			body = acceptedBody
		}

		reply := replyFrame(t, 1, 200, body)
		transport := peer(t, func(conn *websocket.Conn, data []byte) {
			want := &signalpb.WebSocketMessage{
				Type: signalpb.WebSocketMessage_REQUEST.Enum(),
				Request: &signalpb.WebSocketRequestMessage{
					Verb: &test.method, Path: &test.path,
					Id: proto.Uint64(1), Headers: test.headers,
				},
			}
			if test.body != "" {
				want.Request.Body = []byte(test.body)
			}

			var got signalpb.WebSocketMessage
			if proto.Unmarshal(data, &got) != nil || !proto.Equal(want, &got) {
				t.Errorf("operation %d wire contract", test.req.Operation)
			}

			_ = conn.Write(t.Context(), websocket.MessageBinary, reply)
		})
		result, err := transport.Do(t.Context(), test.req)
		checkError(t, err, nil)

		checkSuccess(t, test.req.Operation, result)
	}
}

func checkSuccess(t *testing.T, operation registration.Operation, result registration.Response) {
	t.Helper()

	if operation == registration.Create {
		if result.Acceptance == nil || result.Acceptance.DeviceID != 1 {
			t.Fatal("primary")
		}
	} else if state := result.Session; state == nil || state.NextSMS == nil || *state.NextSMS != 0 ||
		state.NextCall != nil {
		t.Fatal("session cooldowns")
	}
}

func TestRegistrationWireRejection(t *testing.T) {
	t.Parallel()

	deliver := registration.Request{Operation: registration.Deliver, SessionID: sessionID, Delivery: "voice"}

	const lock = `{"timeRemaining":1500,"svr2Credentials":{"username":"canary","password":"canary"}}`
	for _, test := range []struct {
		req    registration.Request
		status uint32
		body   string
		want   error
	}{
		{createRequest(), 403, wireCanary, registration.ErrDenied},
		{createRequest(), 409, wireCanary, registration.ErrTransfer},
		{createRequest(), 423, lock, registration.ErrLocked},
		{createRequest(), 423, `{"timeRemaining":1500}`, registration.ErrLocked},
		{createRequest(), 423, "null", registration.ErrMalformed},
		{createRequest(), 200, `{}`, registration.ErrUncertain},
		{createRequest(), 200, `{"deviceId":2,"deviceId":1,` + acceptedBody[1:], registration.ErrUncertain},
		{createRequest(), 200, acceptedBody[:len(acceptedBody)-1] + `,"deviceId":null}`, registration.ErrMalformed},
		{createRequest(), 200, acceptedBody[:len(acceptedBody)-1] + `,"deviceId":2}`, registration.ErrUncertain},
		{createRequest(), 200, acceptedBody[:len(acceptedBody)-1] + `,"number":"+12025550112"}`, registration.ErrUncertain},
		{createRequest(), 502, wireCanary, registration.ErrUncertain},
		{deliver, 404, "", registration.ErrExpired},
		{deliver, 409, sessionBody, registration.ErrNotReady},
		{deliver, 418, sessionBody, registration.ErrUnavailable},
		{deliver, 440, `{"reason":"canary","permanentFailure":true}`, registration.ErrUnavailable},
		{deliver, 440, `{}`, registration.ErrUnavailable},
		{deliver, 440, wireCanary, registration.ErrMalformed},
		{deliver, 440, "null", registration.ErrMalformed},
		{deliver, 440, `[]`, registration.ErrMalformed},
		{deliver, 440, `{"reason":null}`, registration.ErrMalformed},
		{deliver, 440, `{"reason":false}`, registration.ErrMalformed},
		{deliver, 440, `{"permanentFailure":null}`, registration.ErrMalformed},
		{deliver, 440, `{"permanentFailure":"true"}`, registration.ErrMalformed},
		{deliver, 200, `{"id":"canary!_","nextSms":null,"nextCall":null,"nextVerificationAttempt":null}`, nil},
		{deliver, 429, sessionBody, registration.ErrRateLimited},
	} {
		reply := replyFrame(t, 1, test.status, test.body)
		transport := peer(t, func(conn *websocket.Conn, _ []byte) {
			_ = conn.Write(t.Context(), websocket.MessageBinary, reply)
		})
		result, err := transport.Do(t.Context(), test.req)
		checkError(t, err, test.want)

		if test.status == 429 && (result.RetryAfter == nil || *result.RetryAfter != 0 || result.Session == nil) {
			t.Fatal("retry")
		}

		if errors.Is(err, registration.ErrLocked) {
			if result.Lock == nil || result.Lock.TimeRemaining != 1500*time.Millisecond {
				t.Fatal("wait")
			}
			if (result.Lock.SVR2Credentials != nil) != (test.body == lock) {
				t.Fatal("credentials")
			}
		}
	}
}

func TestRegistrationWireDuplicateKeys(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		req    registration.Request
		status uint32
		body   string
	}{
		{createRequest(), 200, `{"deviceId":2,"deviceId":1,` + acceptedBody[1:]},
		{createRequest(), 200, `{"deviceId":null,"device\u0049d":1,` + acceptedBody[1:]},
		{createRequest(), 423, `{"timeRemaining":1,"svr2Credentials":{"username":"x","Username":"y","password":"z"}}`},
		{registration.Request{Operation: registration.Inventory}, 200, `{"count":-1,"COUNT":2,"pqCount":3}`},
		{registration.Request{Operation: registration.Start}, 200, `{"id":"a","verified":false,"verified":true}`},
		{registration.Request{Operation: registration.Start}, 200, `{"id":"a","extra":[{"k":0,"K":1}]}`},
	} {
		_, err := registration.DecodeReply(test.req, replyFrame(t, 1, test.status, test.body))
		if !errors.Is(err, registration.ErrMalformed) {
			t.Errorf("accepted duplicate in %s", test.body)
		}
	}
}
