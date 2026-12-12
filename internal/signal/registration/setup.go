//go:build linux && (cgo || libsignal_go)

package registration

import (
	"context"
	"errors"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"github.com/google/uuid"
)

func (s *Service) setup(ctx context.Context, j *store.Registration, p *store.Pending) (
	signal.RegistrationResult, error,
) {
	result := signal.RegistrationResult{
		Action: signal.ActionPublished, Next: "verify " + p.Number,
		Account: &signal.Account{Number: p.Number, ACI: p.ACI, PNI: p.PNI, DeviceID: p.DeviceID},
	}

	opened, err := j.OpenPublication(ctx, p)
	if err != nil {
		return result, publicError(err)
	}

	defer func() { _ = opened.Lock.Unlock() }()
	defer func() { _ = opened.Store.Close() }()

	device, err := setupDevice(ctx, opened.Store, p)
	if err != nil {
		return result, err
	}

	if p.Phase != store.PhaseReady {
		result.RetryAfter, err = s.initialize(ctx, j, p, device)
		if err != nil {
			return result, err
		}

		p.Phase, p.Operation = store.PhaseReady, store.OpNone
		if j.Save(p) != nil {
			return result, store.ErrRegistrationState
		}
	}

	if j.Retire() != nil {
		return result, store.ErrRegistrationState
	}

	result.Action, result.Next = signal.ActionReady, ""

	return result, nil
}

func setupDevice(ctx context.Context, data *store.Store, p *store.Pending) (*mstore.Device, error) {
	m, err := DecodeMaterial(p.Material)
	if err != nil {
		return nil, err
	}

	device, err := data.DeviceByACI(ctx, uuid.MustParse(p.ACI))

	primary := primaryDevice{p, m}
	if err != nil || device == nil || !primary.credentialsMatch(device) ||
		device.ACIIdentityKeyPair == nil || device.PNIIdentityKeyPair == nil ||
		!sameRecord(device.ACIIdentityKeyPair, m.ACI.Identity) || !sameRecord(device.PNIIdentityKeyPair, m.PNI.Identity) {
		return nil, ErrMaterial
	}

	return device, nil
}

type keyScope struct {
	name     string
	keys     mstore.PreKeyStore
	identity *libsignalgo.IdentityKeyPair
	counts   Counts
}

func (s *Service) initialize(ctx context.Context, j *store.Registration, p *store.Pending, device *mstore.Device,
) (*int, error) {
	if p.RetryAt != nil && s.now().Before(*p.RetryAt) {
		return remaining(s.now(), p.RetryAt), ErrRateLimited
	}

	p.Operation, p.RetryAt = store.OpSetup, nil
	if j.Save(p) != nil {
		return nil, store.ErrRegistrationState
	}

	var auth Credentials

	auth.Username, auth.Password = device.BasicAuthCreds()

	scopes := []keyScope{
		{name: "aci", keys: device.ACIPreKeyStore, identity: device.ACIIdentityKeyPair},
		{name: "pni", keys: device.PNIPreKeyStore, identity: device.PNIIdentityKeyPair},
	}
	for i := range scopes {
		reply, err := s.transport.Do(ctx, Request{Operation: Inventory, Auth: auth, PNI: i == 1})
		if err != nil {
			return s.setupFailure(j, p, reply, err, false)
		}

		if reply.Inventory == nil {
			return nil, ErrMalformed
		}

		scopes[i].counts = *reply.Inventory
	}

	err := reconcile(ctx, j, p, scopes)
	if err != nil {
		return nil, err
	}

	return s.refill(ctx, j, p, device, auth, scopes)
}

func reconcile(ctx context.Context, j *store.Registration, p *store.Pending, scopes []keyScope) error {
	// Resolve an interrupted PUT before even preparing the other scope.
	for _, scope := range scopes {
		if p.UploadScope == scope.name {
			if !scope.sufficient(ctx) {
				return ErrUncertain
			}

			p.UploadScope = ""
			if j.Save(p) != nil {
				return store.ErrRegistrationState
			}
		}
	}

	return nil
}

func (s *Service) refill(ctx context.Context, j *store.Registration, p *store.Pending, device *mstore.Device,
	auth Credentials, scopes []keyScope,
) (*int, error) {
	for _, scope := range scopes {
		batch, err := scope.prepare(ctx, device)
		if err != nil {
			return nil, err
		}

		if batch == nil {
			continue
		}

		if ctx.Err() != nil {
			return nil, publicError(ctx.Err())
		}

		p.UploadScope = scope.name
		if j.Save(p) != nil {
			return nil, store.ErrRegistrationState
		}

		reply, err := s.transport.Do(ctx, Request{Operation: Upload, Auth: auth, PNI: scope.name == "pni", Keys: batch})
		if err != nil {
			return s.setupFailure(j, p, reply, err, true)
		}

		p.UploadScope = ""
		if j.Save(p) != nil {
			return nil, store.ErrRegistrationState
		}
	}

	return nil, nil //nolint:nilnil // No delay after successful setup.
}

func (s *Service) setupFailure(j *store.Registration, p *store.Pending, reply Response, err error,
	upload bool,
) (*int, error) {
	if !errors.Is(err, ErrUncertain) &&
		(errors.Is(err, ErrRateLimited) || errors.Is(err, ErrDenied) || errors.Is(err, ErrTransport)) {
		// The transport marks every failure after starting a write uncertain,
		// except a definite server rejection.
		if upload {
			p.UploadScope = ""
		}

		p.RetryAt = deadline(s.now(), reply.RetryAfter)
		if j.Save(p) != nil {
			return nil, store.ErrRegistrationState
		}
	}

	return reply.RetryAfter, err
}

func (scope keyScope) sufficient(ctx context.Context) bool {
	const minimum = signalmeow.PREKEY_BATCH_SIZE / 2

	ecKeys, pqKeys, err := scope.keys.PreKeyCounts(ctx)

	return err == nil && scope.counts.EC >= minimum && scope.counts.PQ >= minimum &&
		uint64(scope.counts.EC) <= uint64(ecKeys) && uint64(scope.counts.PQ) <= uint64(pqKeys)
}

func (scope keyScope) prepare(ctx context.Context, device *mstore.Device) (*KeyBatch, error) {
	client := signalmeow.Client{Store: device}

	uploadEC, err := client.GenerateAndSaveNextPreKeyBatch(ctx, scope.keys, scope.counts.EC)
	if err != nil {
		return nil, ErrMaterial
	}

	uploadPQ, err := client.GenerateAndSaveNextKyberPreKeyBatch(ctx, scope.keys, scope.counts.PQ)
	if err != nil {
		return nil, ErrMaterial
	}

	if !uploadEC && !uploadPQ {
		return nil, nil //nolint:nilnil // No refill needed.
	}

	return scope.encode(ctx)
}

func (scope keyScope) encode(ctx context.Context) (*KeyBatch, error) {
	identity, err := scope.identity.GetPublicKey().Serialize()
	if err != nil {
		return nil, ErrMaterial
	}

	ecKeys, err := scope.keys.AllPreKeys(ctx)
	if err != nil || len(ecKeys) == 0 {
		return nil, ErrMaterial
	}

	pqKeys, err := scope.keys.AllNormalKyberPreKeys(ctx)
	if err != nil || len(pqKeys) == 0 {
		return nil, ErrMaterial
	}

	batch := &KeyBatch{Identity: identity}

	for _, record := range ecKeys {
		key, err := signalmeow.PreKeyToJSON(record)
		if err != nil {
			return nil, ErrMaterial
		}

		batch.EC = append(batch.EC, key)
	}

	for _, record := range pqKeys {
		key, err := signalmeow.KyberPreKeyToJSON(record)
		if err != nil {
			return nil, ErrMaterial
		}

		batch.PQ = append(batch.PQ, key)
	}

	return batch, nil
}
