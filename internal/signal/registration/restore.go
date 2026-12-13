//go:build linux && (cgo || libsignal_go)

package registration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/libsignal-go/accountkeys"
	"github.com/cwbudde/libsignal-go/noise"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/web"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/protobuf/encoding/protowire"
)

var (
	ErrPINMismatch    = errors.New("incorrect registration PIN")
	ErrPINUnavailable = errors.New("PIN recovery unavailable, wait for the registration lock to expire")
	ErrPINUncertain   = errors.New("PIN recovery interrupted, an attempt may have been consumed")
)

type svrHandshake interface {
	InitialRequest() []byte
	Complete(reply []byte) (*noise.Transport, error)
}

type svrEndpoint struct {
	url       string
	tlsConfig *tls.Config
	verify    func([]byte, time.Time) (svrHandshake, error)
}

func (s *Service) endpoint() *svrEndpoint {
	if s.svr != nil {
		return s.svr
	}

	return &svrEndpoint{
		url: svrURL, tlsConfig: web.SignalTLSConfig,
		verify: func(start []byte, now time.Time) (svrHandshake, error) { return VerifySVR2(start, now) },
	}
}

func (endpoint *svrEndpoint) dial(ctx context.Context, creds Credentials) (*websocket.Conn, error) {
	auth := base64.StdEncoding.EncodeToString([]byte(creds.Username + ":" + creds.Password))
	config := endpoint.tlsConfig.Clone()
	config.MinVersion = tls.VersionTLS13

	conn, resp, err := websocket.Dial(ctx, endpoint.url, &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport:     &http.Transport{TLSClientConfig: config, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		HTTPHeader: http.Header{
			"Authorization": {"Basic " + auth},
			"User-Agent":    {web.UserAgent}, "X-Signal-Agent": {web.SignalAgent},
		},
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}

		return nil, connectionFailure(ctx, err)
	}

	conn.SetReadLimit(maxSVRFrame)

	return conn, nil
}

func (endpoint *svrEndpoint) handshake(ctx context.Context, conn *websocket.Conn,
	now func() time.Time,
) (*noise.Transport, error) {
	kind, start, err := conn.Read(ctx)
	if err != nil {
		return nil, connectionFailure(ctx, err)
	}

	if kind != websocket.MessageBinary {
		return nil, ErrAttestation
	}

	handshake, err := endpoint.verify(start, now())
	if err != nil {
		return nil, ErrAttestation
	}

	if conn.Write(ctx, websocket.MessageBinary, handshake.InitialRequest()) != nil {
		return nil, ErrTransport
	}

	kind, response, err := conn.Read(ctx)
	if err != nil {
		return nil, connectionFailure(ctx, err)
	}

	if kind != websocket.MessageBinary {
		return nil, ErrAttestation
	}

	channel, err := handshake.Complete(response)
	if err != nil {
		return nil, ErrAttestation
	}

	return channel, nil
}

// account-keys/src/hash.rs. Convert decimal digits only for entirely
// numeric PINs. Unicode decimal runs consist of consecutive sets of ten.
func normalizePIN(raw []byte) []byte {
	if !utf8.Valid(raw) {
		return nil
	}

	pin := bytes.TrimSpace(raw)

	digits := make([]byte, 0, len(pin))
	for _, digit := range string(pin) {
		if !unicode.IsDigit(digit) {
			// x/text inserts U+034F for stream safety after 30 non-starters.
			// Reject such changes before dialing SVR. Literal joiners belong to the PIN.
			normalized := norm.NFKD.Bytes(pin)

			joiner := []byte(norm.GraphemeJoiner)
			if bytes.Count(normalized, joiner) != bytes.Count(pin, joiner) {
				return nil
			}

			return normalized
		}

		first := digit
		for unicode.IsDigit(first - 1) {
			first--
		}

		digits = append(digits, byte('0'+(digit-first)%10))
	}

	return digits
}

func canRestore(p *store.Pending, c *LockChallenge) bool {
	if p.AttemptsLeft != nil && *p.AttemptsLeft == 0 || c == nil || c.SVR2Credentials == nil {
		return false
	}

	creds := c.SVR2Credentials

	return creds.Username != "" && !strings.Contains(creds.Username, ":") && creds.Password != ""
}

func (s *Service) restore(ctx context.Context, j *store.Registration, challenge *LockChallenge,
	req signal.RegistrationRequest,
) error {
	p, err := j.Load()
	if err != nil {
		return fmt.Errorf("load recovery: %w", err)
	}

	if p == nil || p.Number != req.Number || p.Phase != store.PhaseLocked || p.Operation != store.OpNone {
		return store.ErrRegistrationState
	}

	if !canRestore(p, challenge) {
		return ErrPINUnavailable
	}

	creds := *challenge.SVR2Credentials

	material, err := DecodeMaterial(p.Material)
	if err != nil {
		return err
	}

	if len(material.RecoveredMaster) > 0 {
		return ErrLocked
	}

	return s.restorePIN(ctx, j, p, material, creds, req)
}

func (s *Service) restorePIN(ctx context.Context, j *store.Registration, p *store.Pending,
	material *Material, creds Credentials, req signal.RegistrationRequest,
) error {
	if req.Read == nil {
		return ErrLocked
	}

	raw, err := req.Read(ctx, signal.SecretPIN)
	defer clear(raw)

	if err != nil {
		return ErrLocked
	}

	pin := normalizePIN(raw)
	defer clear(pin)

	if len(pin) == 0 {
		return ErrLocked
	}

	const timeout = 30 * time.Second

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := s.endpoint()

	conn, err := endpoint.dial(ctx, creds)
	if err != nil {
		return err
	}

	defer func() { _ = conn.CloseNow() }()

	channel, err := endpoint.handshake(ctx, conn, s.now)
	if err != nil {
		return err
	}

	hash := accountkeys.CreatePinHash(pin, accountkeys.MakePINSalt(creds.Username, svrGroup))

	data, err := exchangeRestore(ctx, j, p, conn, channel, hash.AccessKey)
	if err != nil {
		return err
	}

	return resolveRestore(j, p, material, data, hash.EncryptionKey)
}

func exchangeRestore(ctx context.Context, j *store.Registration, p *store.Pending, conn *websocket.Conn,
	channel *noise.Transport, access [32]byte,
) ([]byte, error) {
	// Request.restore (3) contains RestoreRequest.pin (1).
	frame, err := channel.Send(protowire.AppendBytes([]byte{0x1a}, protowire.AppendBytes([]byte{0x0a}, access[:])))
	if err != nil || ctx.Err() != nil {
		return nil, ErrTransport
	}

	p.Operation, p.AttemptsLeft = store.OpRestore, nil

	err = j.Save(p)
	if err != nil {
		return nil, fmt.Errorf("checkpoint recovery: %w", err)
	}

	if conn.Write(ctx, websocket.MessageBinary, frame) != nil {
		return nil, ErrPINUncertain
	}

	kind, reply, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageBinary {
		return nil, ErrPINUncertain
	}

	data, err := channel.Recv(reply)
	if err != nil {
		return nil, ErrPINUncertain
	}

	return data, nil
}

func resolveRestore(j *store.Registration, p *store.Pending, m *Material, data []byte, key [32]byte) error {
	// Response.restore (2) is the sole allowed oneof member.
	outer, ok := svrFields(data, protowire.BytesType, protowire.BytesType)
	if !ok || outer[1].present || !outer[2].present {
		return ErrPINUncertain
	}

	fields, ok := svrFields(outer[2].data, protowire.VarintType, protowire.BytesType, protowire.VarintType)
	if !ok || fields[3].value > 255 {
		return ErrPINUncertain
	}

	return checkpointRestore(j, p, m, fields, key)
}

func checkpointRestore(j *store.Registration, p *store.Pending, m *Material, fields []svrField, key [32]byte) error {
	const (
		success  = 1
		missing  = 2
		mismatch = 3
	)
	if fields[1].value != success && fields[2].present {
		return ErrPINUncertain
	}

	var result error

	switch fields[1].value {
	case success:
		m.RecoveredMaster = decodeMaster(key, fields[2].data)
		if m.RecoveredMaster == nil {
			return ErrPINUncertain
		}

		m.EntropyPool = ""

		encoded, err := m.Encode()
		if err != nil {
			return ErrPINUncertain
		}

		p.Phase, p.Material = store.PhaseRecovered, encoded
	case missing:
		result = ErrPINUnavailable
	case mismatch:
		p.AttemptsLeft = new(int(fields[3].value))
		result = ErrPINMismatch
	default:
		return ErrPINUncertain
	}

	p.Operation = store.OpNone

	err := j.Save(p)
	if err != nil {
		return errors.Join(ErrPINUncertain, err)
	}

	return result
}

func mac256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)

	return mac.Sum(nil)
}

// Fixed-length HMAC-SHA256-SIV from libsignal account-keys/src/hash.rs.
func decodeMaster(key [32]byte, data []byte) []byte {
	const ciphertextSize = 48
	if len(data) != ciphertextSize {
		return nil
	}

	const ivSize = 16

	syntheticIV := data[:ivSize]

	master := mac256(mac256(key[:], []byte("enc")), syntheticIV)
	for i, b := range data[ivSize:] {
		master[i] ^= b
	}

	expected := mac256(mac256(key[:], []byte("auth")), master)
	if !hmac.Equal(syntheticIV, expected[:ivSize]) {
		clear(master)
		return nil
	}

	return master
}
