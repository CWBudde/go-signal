//go:build linux && (cgo || libsignal_go)

package registration

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// publish never contacts Signal. Only a durable acceptance permits a fresh build.
func (*Service) publish(ctx context.Context, j *store.Registration, p *store.Pending) error {
	err := loadAcceptance(j, p)
	if err != nil {
		return err
	}

	m, err := DecodeMaterial(p.Material)
	if err != nil {
		return err
	}

	primary := primaryDevice{p, m}

	opened, err := j.OpenPublication(ctx, p)
	if errors.Is(err, store.ErrUnpublished) {
		err = primary.install(ctx, j)
		if err != nil {
			return err
		}

		opened, err = j.OpenPublication(ctx, p)
	}

	if err != nil {
		return fmt.Errorf("open primary: %w", err)
	}

	defer func() { _ = opened.Lock.Unlock() }()

	err = errors.Join(primary.check(ctx, opened.Store), opened.Store.Close())
	if err != nil {
		return store.ErrAccountChanged
	}

	next := *p
	next.Phase = store.PhasePublished

	err = j.Save(&next)
	if err != nil {
		return fmt.Errorf("checkpoint primary: %w", err)
	}

	*p = next

	return nil
}

type primaryDevice struct {
	pending  *store.Pending
	material *Material
}

func (primary primaryDevice) install(ctx context.Context, j *store.Registration) (result error) {
	im, err := j.BeginPublication()
	if err != nil {
		return fmt.Errorf("stage primary: %w", err)
	}
	defer func() { result = errors.Join(result, im.Close()) }()

	p := primary.pending

	err = im.BuildChecked(ctx, p.ACI, primary.build, primary.check, zerolog.Nop())
	if err != nil {
		return fmt.Errorf("build primary: %w", err)
	}

	p.PublicationToken = im.PublicationToken()

	err = j.Save(p)
	if err != nil {
		return fmt.Errorf("checkpoint primary generation: %w", err)
	}

	entry := store.AccountEntry{Number: p.Number, ACI: p.ACI, PNI: p.PNI, DeviceID: 1}

	err = im.PublishChecked(entry, ctx.Err)
	if err != nil {
		return fmt.Errorf("publish primary: %w", err)
	}

	return nil
}

func (primary primaryDevice) build(ctx context.Context, dataStore *store.Store) error {
	p, m := primary.pending, primary.material
	data := &mstore.DeviceData{
		ACI: uuid.MustParse(p.ACI), PNI: uuid.MustParse(p.PNI), DeviceID: 1, Number: p.Number, Password: m.Password,
		ACIRegistrationID: int(m.ACI.RegistrationID), PNIRegistrationID: int(m.PNI.RegistrationID),
		AccountEntropyPool: libsignalgo.AccountEntropyPool(m.EntropyPool), MasterKey: m.RecoveredMaster,
	}

	var keys mstore.ProvisioningPreKeys
	if !m.ACI.provision(&data.ACIIdentityKeyPair, &keys.ACISigned, &keys.ACILastResort) ||
		!m.PNI.provision(&data.PNIIdentityKeyPair, &keys.PNISigned, &keys.PNILastResort) {
		return ErrMaterial
	}
	// This replaces all protocol state and owns its transaction. Only call
	// on the freshly created private database, never on a registered account.
	device, err := dataStore.Devices.StoreProvisionedDevice(ctx, data, keys)
	if err != nil || device.RecipientStore.StoreProfileKey(ctx, data.ACI, libsignalgo.ProfileKey(m.ProfileKey)) != nil {
		return store.ErrRegistrationState
	}

	return nil
}

func (scope *KeyScope) provision(pair **libsignalgo.IdentityKeyPair, signed **libsignalgo.SignedPreKeyRecord,
	kyber **libsignalgo.KyberPreKeyRecord,
) bool {
	var err error

	*pair, err = libsignalgo.DeserializeIdentityKeyPair(scope.Identity)
	if err != nil {
		return false
	}

	*signed, err = libsignalgo.DeserializeSignedPreKeyRecord(scope.Signed)
	if err != nil {
		return false
	}

	*kyber, err = libsignalgo.DeserializeKyberPreKeyRecord(scope.Kyber)

	return err == nil
}

func (primary primaryDevice) check(ctx context.Context, dataStore *store.Store) error {
	_, err := primary.checkedDevice(ctx, dataStore)
	return err
}

func (primary primaryDevice) checkedDevice(ctx context.Context, dataStore *store.Store) (*mstore.Device, error) {
	p, m := primary.pending, primary.material
	started := p.Operation == store.OpSetup || p.Phase == store.PhaseReady

	device, err := dataStore.DeviceByACI(ctx, uuid.MustParse(p.ACI))
	if err != nil || device == nil || !primary.credentialsMatch(device) || !m.storageMatches(ctx, device) ||
		!m.ACI.matches(ctx, device.ACIIdentityKeyPair, device.ACIPreKeyStore, started) ||
		!m.PNI.matches(ctx, device.PNIIdentityKeyPair, device.PNIPreKeyStore, started) {
		return nil, ErrMaterial
	}

	return device, nil
}

func (m *Material) storageMatches(ctx context.Context, device *mstore.Device) bool {
	profile, err := device.RecipientStore.MyProfileKey(ctx)
	if err != nil || profile == nil || !bytes.Equal(profile[:], m.ProfileKey) ||
		string(device.AccountEntropyPool) != m.EntropyPool || !bytes.Equal(device.MasterKey, m.RecoveredMaster) {
		return false
	}

	master, err := m.MasterKey()
	if err != nil {
		return false
	}

	expected, err := mstore.DeriveStorageServiceKey(master[:])
	if err != nil {
		return false
	}

	actual, err := device.ResolveStorageServiceKey()

	return err == nil && actual == expected
}

func (scope *KeyScope) matches(ctx context.Context, pair *libsignalgo.IdentityKeyPair, keys mstore.PreKeyStore,
	started bool,
) bool {
	state, err := keys.PreKeyAllocatorState(ctx)
	if err != nil || !scope.allocatorMatches(state) || !scope.positionsMatch(ctx, keys, state, started) {
		return false
	}

	return pair != nil && sameRecord(pair, scope.Identity) && scope.prekeysMatch(ctx, keys)
}

func (scope *KeyScope) prekeysMatch(ctx context.Context, keys mstore.PreKeyStore) bool {
	signed, err := keys.LoadSignedPreKey(ctx, scope.SignedID)
	if err != nil || signed == nil {
		return false
	}

	kyber, err := keys.LoadKyberPreKey(ctx, scope.KyberID)
	if err != nil || kyber == nil {
		return false
	}

	lastResort, err := keys.IsKyberPreKeyLastResort(ctx, scope.KyberID)

	return err == nil && lastResort && sameRecord(kyber, scope.Kyber) && sameRecord(signed, scope.Signed)
}

func sameRecord(record interface{ Serialize() ([]byte, error) }, want []byte) bool {
	got, err := record.Serialize()
	return err == nil && bytes.Equal(got, want)
}

func loadAcceptance(j *store.Registration, p *store.Pending) error {
	saved, err := j.Load()
	if err != nil || saved == nil || p == nil || saved.AttemptID != p.AttemptID || saved.Phase != store.PhaseAccepted {
		return store.ErrRegistrationState
	}

	*p = *saved

	return nil
}

func (primary primaryDevice) credentialsMatch(device *mstore.Device) bool {
	p, m := primary.pending, primary.material

	return device.ACI.String() == p.ACI && device.PNI.String() == p.PNI && device.Number == p.Number &&
		device.DeviceID == 1 && device.Password == m.Password && device.ACIRegistrationID == int(m.ACI.RegistrationID) &&
		device.PNIRegistrationID == int(m.PNI.RegistrationID)
}

func (scope *KeyScope) allocatorMatches(state mstore.PreKeyAllocatorState) bool {
	return state.NextSigned == uint64(scope.NextSigned) && state.ActiveSigned != nil &&
		*state.ActiveSigned == scope.SignedID && state.ActiveLastResort != nil && *state.ActiveLastResort == scope.KyberID
}

// Setup reserves ordinary batches before storing individual keys. Interrupted
// writes can leave gaps, but the counters must cover every stored batch.
func (scope *KeyScope) positionsMatch(ctx context.Context, keys mstore.PreKeyStore,
	state mstore.PreKeyAllocatorState, started bool,
) bool {
	if !started {
		return state.NextEC == uint64(scope.NextEC) && state.NextKyber == uint64(scope.NextKyber)
	}

	ordinaryEC, ordinaryPQ, err := keys.PreKeyCounts(ctx)

	return err == nil && state.NextEC >= uint64(scope.NextEC)+uint64(ordinaryEC) && state.NextEC <= mstore.PreKeyIDLimit &&
		state.NextKyber >= uint64(scope.NextKyber)+uint64(ordinaryPQ) && state.NextKyber <= mstore.PreKeyIDLimit
}
