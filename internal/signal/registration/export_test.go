//go:build linux && (cgo || libsignal_go)

package registration

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/libsignal-go/noise"
)

func NewTestService(transport Transport, now func() time.Time) *Service {
	return &Service{transport: transport, now: now, language: "de-DE"}
}

func (s *Service) RunSession(ctx context.Context, j *store.Registration, req signal.RegistrationRequest, verify bool) (
	*store.Pending, signal.RegistrationResult, error,
) {
	return s.session(ctx, j, req, verify)
}

func (s *Service) RunCreate(ctx context.Context, j *store.Registration, p *store.Pending) (*LockChallenge, error) {
	return s.create(ctx, j, p)
}

type (
	TestPolicy = svrPolicy
	TestRaft   = raftConfig
)

func NormalizePIN(data []byte) []byte               { return normalizePIN(data) }
func DecodeMaster(key [32]byte, data []byte) []byte { return decodeMaster(key, data) }
func (s *Service) RunRestore(ctx context.Context, j *store.Registration, c *LockChallenge,
	req signal.RegistrationRequest,
) error {
	return s.restore(ctx, j, c, req)
}

type peerHandshake struct {
	initial []byte
	state   *noise.HandshakeState
}

func (h *peerHandshake) InitialRequest() []byte { return h.initial }
func (h *peerHandshake) Complete(data []byte) (*noise.Transport, error) {
	msg, err := h.state.ReadMessage(data)
	if err != nil || len(msg) != 0 {
		return nil, ErrAttestation
	}

	channel, err := h.state.Transport()
	if err != nil {
		return nil, ErrAttestation
	}

	return channel, nil
}

func (s *Service) SetSVR(origin string, config *tls.Config, simulated bool) {
	s.svr = s.endpoint()
	s.svr.url = origin + "/v1/" + svrMeasurement

	s.svr.tlsConfig = config
	if simulated {
		s.svr.verify = func(start []byte, _ time.Time) (svrHandshake, error) {
			state, err := noise.NewInitiator(noise.NKhfs, start, bytes.NewReader(bytes.Repeat([]byte{8}, 4096)))
			if err != nil {
				return nil, ErrAttestation
			}

			initial, err := state.WriteMessage(nil)
			if err != nil {
				return nil, ErrAttestation
			}

			return &peerHandshake{state: state, initial: initial}, nil
		}
	}
}

func (s *Service) RunPublish(ctx context.Context, j *store.Registration, p *store.Pending) error {
	return s.publish(ctx, j, p)
}

func BuildPrimary(p *store.Pending) func(context.Context, *store.Store) error {
	m, err := DecodeMaterial(p.Material)
	if err != nil {
		panic(err)
	}

	return primaryDevice{p, m}.build
}

// Stop between generation and the creation intent.
func PrepareKeys(j *store.Registration, p *store.Pending) error {
	_, err := (&Service{now: time.Now}).prepareCreation(j, p)
	return err
}

// Install without recording PhasePublished, simulating a lost publication result.
func InstallPrimary(ctx context.Context, j *store.Registration, p *store.Pending) error {
	m, err := DecodeMaterial(p.Material)
	if err != nil {
		return err
	}

	return (primaryDevice{p, m}).install(ctx, j)
}

// Complete authenticated initialization but leave the ready record for the next process.
func (s *Service) BeforeRetirement(ctx context.Context, j *store.Registration, p *store.Pending) error {
	opened, err := j.OpenPublication(ctx, p)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}

	defer func() { _ = opened.Lock.Unlock() }()
	defer func() { _ = opened.Store.Close() }()

	device, err := setupDevice(ctx, opened.Store, p)
	if err != nil {
		return err
	}

	_, err = s.initialize(ctx, j, p, device)
	if err != nil {
		return err
	}

	p.Phase, p.Operation = store.PhaseReady, store.OpNone

	err = j.Save(p)
	if err != nil {
		return fmt.Errorf("ready: %w", err)
	}

	return nil
}
