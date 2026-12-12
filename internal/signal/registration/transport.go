//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/web"
)

type Transport interface {
	Do(ctx context.Context, req Request) (Response, error)
}

var (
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

	conn, resp, err := websocket.Dial(ctx, chat.origin+web.WebsocketPath, &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport:     &http.Transport{TLSClientConfig: chat.tlsConfig.Clone(), DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		HTTPHeader: http.Header{
			"User-Agent":               {web.UserAgent},
			"X-Signal-Agent":           {web.SignalAgent},
			"X-Signal-Receive-Stories": {"false"},
		},
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}

		return Response{}, connectionFailure(ctx, err)
	}
	defer func() { _ = conn.CloseNow() }()

	conn.SetReadLimit(maxReply)

	response, err := exchange(ctx, conn, req, frame)
	if req.Operation != Resume && (errors.Is(err, ErrTransport) || errors.Is(err, ErrMalformed)) {
		return Response{}, errors.Join(ErrUncertain, err)
	}

	return response, err
}

func exchange(ctx context.Context, conn *websocket.Conn, req Request, frame []byte) (Response, error) {
	err := conn.Write(ctx, websocket.MessageBinary, frame)
	if err != nil {
		return Response{}, connectionFailure(ctx, err)
	}

	kind, reply, err := conn.Read(ctx)
	if err != nil {
		return Response{}, connectionFailure(ctx, err)
	}

	if kind != websocket.MessageBinary {
		return Response{}, ErrMalformed
	}

	return req.decode(reply)
}

// Never wrap websocket errors, response text, URLs, or caller cancellation causes.
func connectionFailure(ctx context.Context, err error) error {
	if errors.Is(err, websocket.ErrMessageTooBig) {
		return ErrMalformed
	}

	return errors.Join(ErrTransport, ctx.Err())
}
