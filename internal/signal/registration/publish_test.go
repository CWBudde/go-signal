//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

func TestRegistrationPublication(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	peer.run(nil)
	p := peer.load()
	// An abandoned stage before intent leaves a stale expected token.
	old, err := peer.dir.BeginImport()
	creationOK(t, err)

	p.PublicationToken = old.PublicationToken()
	creationOK(t, peer.journal.Save(p))
	creationOK(t, old.Close())
	peer.reopen()
	creationOK(t, peer.service().RunPublish(t.Context(), peer.journal, p))

	if p.Phase != store.PhasePublished || p.PublicationToken == old.PublicationToken() || len(peer.requests) != 1 {
		t.Fatal("failed to publish accepted device locally")
	}

	accounts, err := peer.dir.Accounts()
	creationOK(t, err)

	want := store.AccountEntry{Number: createNumber, ACI: createACI, PNI: createPNI, DeviceID: 1}
	if len(accounts) != 1 || accounts[0] != want {
		t.Fatal("wrong registry entry")
	}

	peer.reopen()
	p = peer.load()

	opened, err := peer.journal.OpenPublication(t.Context(), p)
	creationOK(t, err)

	if opened == nil || !opened.Generation.MatchesPublication(p.PublicationToken) {
		t.Fatal("lost published account")
	}
	defer func() { creationOK(t, errors.Join(opened.Store.Close(), opened.Lock.Unlock())) }()

	device, err := opened.Store.Devices.DeviceByACI(t.Context(), uuid.MustParse(createACI))
	creationOK(t, err)
	checkPrimaryDevice(t, device, peer.material)
}

func checkPrimaryDevice(t *testing.T, device *mstore.Device, material []byte) {
	t.Helper()

	m, err := reg.DecodeMaterial(material)
	creationOK(t, err)
	profile, err := device.RecipientStore.MyProfileKey(t.Context())
	creationOK(t, err)
	master, err := m.MasterKey()
	creationOK(t, err)
	key, err := mstore.DeriveStorageServiceKey(master[:])
	creationOK(t, err)
	got, err := device.ResolveStorageServiceKey()
	creationOK(t, err)

	if device.Password != m.Password || device.DeviceID != 1 || device.PNI.String() != createPNI ||
		device.Number != createNumber ||
		profile == nil || !bytes.Equal(profile[:], m.ProfileKey) || key != got {
		t.Fatal("device credentials")
	}

	checkPublishedScope(t, device.ACIPreKeyStore, m.ACI)
	checkPublishedScope(t, device.PNIPreKeyStore, m.PNI)
}

func checkPublishedScope(t *testing.T, keys mstore.PreKeyStore, scope reg.KeyScope) {
	t.Helper()
	state, err := keys.PreKeyAllocatorState(t.Context())
	creationOK(t, err)
	signed, err := keys.LoadSignedPreKey(t.Context(), 1)
	creationOK(t, err)
	kyber, err := keys.LoadKyberPreKey(t.Context(), 1)
	creationOK(t, err)
	a, err := signed.Serialize()
	creationOK(t, err)
	b, err := kyber.Serialize()
	creationOK(t, err)

	if !bytes.Equal(a, scope.Signed) || !bytes.Equal(b, scope.Kyber) ||
		state.NextEC != 1 || state.NextKyber != 2 || state.NextSigned != 2 ||
		*state.ActiveSigned != 1 || *state.ActiveLastResort != 1 {
		t.Fatal("published prekeys")
	}
}

func TestRegistrationPublicationConflict(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	peer.run(nil)
	p := peer.load()
	foreign, err := peer.dir.BeginImport()
	creationOK(t, err)

	p.PublicationToken = foreign.PublicationToken()
	creationOK(t, peer.journal.Save(p))
	creationOK(t, foreign.Close())

	other, err := peer.dir.BeginImport()
	creationOK(t, err)
	err = other.Build(t.Context(), createACI, reg.BuildPrimary(p), zerolog.Nop())
	creationOK(t, err)

	entry := store.AccountEntry{Number: createNumber, ACI: createACI, PNI: createPNI, DeviceID: 1}
	creationOK(t, other.Publish(entry))
	creationOK(t, other.Close())

	lock := filepath.Join(peer.dir.AccountDir(createACI), "lock")

	for _, token := range []string{p.PublicationToken, ""} {
		p.PublicationToken = token
		creationOK(t, peer.journal.Save(p))

		if peer.service().RunPublish(t.Context(), peer.journal, p) == nil || peer.load().Phase != store.PhaseAccepted {
			t.Fatal("adopted foreign generation")
		}

		_, err = os.Stat(lock)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("touched foreign lock")
		}
	}

	p.PublicationToken = other.PublicationToken()
	creationOK(t, peer.journal.Save(p))
	// The matching intent finished while the journal still said accepted.
	peer.reopen()
	creationOK(t, peer.service().RunPublish(t.Context(), peer.journal, p))

	if p.PublicationToken != other.PublicationToken() || peer.load().Phase != store.PhasePublished ||
		len(peer.requests) != 1 {
		t.Fatal("recovery")
	}
}

func TestRegistrationPublicationRecovered(t *testing.T) {
	t.Parallel()
	peer := newCreationPeer(t)
	p := peer.load()
	m, err := reg.NewMaterial()
	creationOK(t, err)

	m.EntropyPool = ""
	m.RecoveredMaster = bytes.Repeat([]byte{42}, 32)
	p.Material, err = m.Encode()
	creationOK(t, err)

	p.Operation = store.OpCreate
	creationOK(t, peer.journal.Save(p))
	p.Phase, p.Operation = store.PhaseAccepted, store.OpNone
	p.ACI, p.PNI, p.DeviceID = createACI, createPNI, 1
	creationOK(t, peer.journal.Save(p))
	creationOK(t, peer.service().RunPublish(t.Context(), peer.journal, p))

	opened, err := peer.journal.OpenPublication(t.Context(), p)

	creationOK(t, err)
	defer func() { creationOK(t, errors.Join(opened.Store.Close(), opened.Lock.Unlock())) }()

	device, err := opened.Store.DeviceByACI(t.Context(), uuid.MustParse(createACI))
	creationOK(t, err)
	checkPrimaryDevice(t, device, p.Material)

	if device.AccountEntropyPool != "" || !bytes.Equal(device.MasterKey, m.RecoveredMaster) || len(peer.requests) != 0 {
		t.Fatal("lost recovered master or replayed creation")
	}
}
