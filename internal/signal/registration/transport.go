//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/web"
	"google.golang.org/protobuf/proto"
)

type Transport interface {
	Do(ctx context.Context, req Request) (Response, error)
}

var (
	errUnsent    = errors.New("registration request not sent")
	ErrTransport = errors.New("registration connection failed")
	ErrUncertain = errors.New("registration outcome uncertain")
)

type chatTransport struct {
	origin    string
	tlsConfig *tls.Config
}

func NewTransport() Transport {
	return chatTransport{origin: "wss://" + web.APIHostname, tlsConfig: web.SignalTLSConfig}
}

// Do never reuses a connection. Once Write has started, even a write error
// cannot prove that the server did not commit the mutation.
func (chat chatTransport) Do(ctx context.Context, req Request) (Response, error) {
	const (
		timeout  = 30 * time.Second
		maxReply = 1 << 20
	)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	frame, err := req.frame()
	if err != nil {
		return Response{}, err
	}

	headers := http.Header{
		"User-Agent":               {web.UserAgent},
		"X-Signal-Agent":           {web.SignalAgent},
		"X-Signal-Receive-Stories": {"false"},
	}

	if req.authenticated() {
		auth := base64.StdEncoding.EncodeToString([]byte(req.Auth.Username + ":" + req.Auth.Password))

		headers.Set("Authorization", "Basic "+auth)
	}

	conn, resp, err := websocket.Dial(ctx, chat.origin+web.WebsocketPath, &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport:     &http.Transport{TLSClientConfig: chat.tlsConfig.Clone(), DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		HTTPHeader: headers,
	})
	if err != nil {
		failure := dialFailure(ctx, req, resp, err)
		if req.Operation == Create {
			failure = errors.Join(errUnsent, failure)
		}

		return Response{}, failure
	}
	defer func() { _ = conn.CloseNow() }()

	conn.SetReadLimit(maxReply)

	response, err := exchange(ctx, conn, req, frame)
	if req.Operation != Resume && req.Operation != Inventory &&
		(errors.Is(err, ErrTransport) || errors.Is(err, ErrMalformed)) {
		return Response{}, errors.Join(ErrUncertain, err)
	}

	return response, err
}

func exchange(ctx context.Context, conn *websocket.Conn, req Request, frame []byte) (Response, error) {
	err := conn.Write(ctx, websocket.MessageBinary, frame)
	if err != nil {
		return Response{}, connectionFailure(ctx, err)
	}

	// Authenticated connections may receive server pushes before the reply.
	// Never acknowledge messages or start a receive loop during registration.
	for range 64 {
		kind, reply, err := conn.Read(ctx)
		if err != nil {
			return Response{}, connectionFailure(ctx, err)
		}

		if kind != websocket.MessageBinary {
			return Response{}, ErrMalformed
		}

		if req.authenticated() {
			var msg signalpb.WebSocketMessage
			if proto.Unmarshal(reply, &msg) == nil && msg.GetType() == signalpb.WebSocketMessage_REQUEST &&
				msg.GetRequest() != nil && msg.GetResponse() == nil {
				continue
			}
		}

		return req.decode(reply)
	}

	return Response{}, ErrMalformed
}

// Never wrap websocket errors, response text, URLs, or caller cancellation causes.
func connectionFailure(ctx context.Context, err error) error {
	if errors.Is(err, websocket.ErrMessageTooBig) {
		return ErrMalformed
	}

	return errors.Join(ErrTransport, ctx.Err())
}

func dialFailure(ctx context.Context, req Request, resp *http.Response, err error) error {
	if resp != nil {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}

		if req.authenticated() && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			return ErrDenied
		}
	}

	return connectionFailure(ctx, err)
}
