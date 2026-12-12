//go:build linux && (cgo || libsignal_go)

package accountimport

import (
	"bytes"
	"context"
	"crypto/subtle"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/libsignal-go/address"
	libpb "github.com/cwbudde/libsignal-go/proto"
	"github.com/cwbudde/libsignal-go/session"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

const (
	ecTable     = "pre_key"
	signedTable = "signed_pre_key"
	kyberTable  = "kyber_pre_key"
)

func (c *conversion) protocol(ctx context.Context, a sourceAccount) error {
	for _, table := range []string{
		sourceIdentityTable, ecTable, signedTable, kyberTable,
		sourceSessionTable, sourceSenderKeyTable,
	} {
		err := c.source.rows(ctx, table, func(row sourceRow) error { return c.protocolRecord(ctx, row) })
		if err != nil {
			return conversionError(ctx, table, err)
		}
	}

	for _, identity := range []*sourceIdentity{a.ACI, a.PNI} {
		state, err := allocator(identity)
		if err != nil {
			return err
		}

		sid, err := libsignalgo.ServiceIDFromString(*identity.ServiceID)
		if err != nil {
			return signal.ErrInvalidAccountImport
		}

		err = c.target.Devices.SeedPreKeyAllocator(ctx, c.device.ACI, sid, state)
		if err != nil {
			return conversionError(ctx, "prekey allocator", err)
		}
	}

	return nil
}

func allocator(identity *sourceIdentity) (mstore.PreKeyAllocatorState, error) {
	var state mstore.PreKeyAllocatorState

	for _, next := range []int64{*identity.NextPreKeyID, *identity.NextSignedPreKeyID, *identity.NextKyberPreKeyID} {
		if next < 0 || next > int64(mstore.PreKeyIDLimit) {
			return state, signal.ErrInvalidAccountImport
		}
	}

	state.NextEC = uint64(*identity.NextPreKeyID)
	state.NextSigned = uint64(*identity.NextSignedPreKeyID)

	state.NextKyber = uint64(*identity.NextKyberPreKeyID)
	for _, active := range []struct {
		ref  sourceReference
		dest **uint32
	}{
		{identity.ActiveSignedPreKeyID, &state.ActiveSigned}, {identity.ActiveLastResortKyberKeyID, &state.ActiveLastResort},
	} {
		ref, dest := active.ref, active.dest
		if ref.value == nil || *ref.value == -1 {
			continue
		}

		if *ref.value < 0 || *ref.value >= int64(mstore.PreKeyIDLimit) {
			return state, signal.ErrInvalidAccountImport
		}

		value := uint32(*ref.value)
		*dest = &value
	}

	return state, nil
}

func (c *conversion) protocolRecord(ctx context.Context, row sourceRow) error {
	remote := row.ids["address"].service()
	if row.table == sourceIdentityTable {
		key := row.blob("identity_key")

		_, err := libsignalgo.DeserializeIdentityKey(key)
		if err != nil {
			return signal.ErrInvalidAccountImport
		}

		trust := [...]string{"untrusted", "trusted-unverified", "trusted-verified"}[row.integer("trust_level")]
		c.counts.Identities++

		return protocolWrite(c.target.SeedImportedIdentity(ctx, c.device.ACI.String(), store.IdentityRecord{
			ServiceID: remote.String(), Key: key, Trust: trust,
		}))
	}

	local, pair, reg := c.device.ACIServiceID(), c.device.ACIIdentityKeyPair, c.device.ACIRegistrationID
	if row.integer("account_id_type") == 1 {
		local, pair, reg = c.device.PNIServiceID(), c.device.PNIIdentityKeyPair, c.device.PNIRegistrationID
	}

	if row.table != sourceSessionTable && row.table != sourceSenderKeyTable {
		return c.preKey(ctx, row, c.device.PreKeyStore(local), pair.GetPublicKey())
	}

	return c.addressed(ctx, row, local, pair, reg)
}

func (c *conversion) addressed(ctx context.Context, row sourceRow, local libsignalgo.ServiceID,
	pair *libsignalgo.IdentityKeyPair, reg int,
) error {
	remote := row.ids["address"].service()

	device := row.integer("device_id")
	if device < 1 || device > address.MaxValidDeviceID {
		return signal.ErrInvalidAccountImport
	}

	addr, err := remote.Address(uint(device))
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	if row.table == sourceSenderKeyTable {
		if (remote == c.device.ACIServiceID() || remote == c.device.PNIServiceID()) && device == int64(c.device.DeviceID) {
			return nil
		}

		return c.sender(ctx, row, addr)
	}

	return c.sessionRecord(ctx, row, addr, local, pair, reg)
}

func (c *conversion) sessionRecord(ctx context.Context, row sourceRow, addr *libsignalgo.Address,
	local libsignalgo.ServiceID, pair *libsignalgo.IdentityKeyPair, reg int,
) error {
	remote := row.ids["address"].service()

	public, err := pair.GetPublicKey().Serialize()
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	raw := row.blob("record")

	inspected, err := libsignalgo.InspectSessionRecord(raw)
	if err != nil || !boundSession(inspected, public, reg) {
		return signal.ErrInvalidAccountImport
	}

	if inspected.Current != nil {
		identity, err := c.target.Identity(ctx, remote.String())
		if err != nil || !currentKeyMatches(identity, inspected.Current.RemoteIdentityPublic) {
			return signal.ErrInvalidAccountImport
		}
	}

	record, err := libsignalgo.DeserializeSessionRecord(raw)
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	stored, err := record.Serialize()
	if err != nil || !bytes.Equal(stored, raw) {
		return signal.ErrInvalidAccountImport
	}

	c.counts.Sessions++

	return protocolWrite(c.device.SessionStore(local).StoreSession(ctx, addr, record))
}

func currentKeyMatches(rec *store.IdentityRecord, key []byte) bool {
	return rec != nil && bytes.Equal(rec.Key, key)
}

func boundSession(record libsignalgo.SessionRecordInspection, public []byte, reg int) bool {
	matches := func(state libsignalgo.SessionStateInspection) bool {
		// Pending creation uses Unix seconds. Reject values beyond year 9999
		// (including contemporary millisecond timestamps), without an age check.
		const maxUnixSeconds = 253402300799
		if state.PendingPreKey != nil && state.PendingPreKey.TimestampSeconds > maxUnixSeconds {
			return false
		}

		return int(state.LocalRegistrationID) == reg && bytes.Equal(state.LocalIdentityPublic, public)
	}
	if record.Current != nil && !matches(*record.Current) {
		return false
	}

	for _, state := range record.Archived {
		if !matches(state) {
			return false
		}
	}

	return record.Current != nil || len(record.Archived) != 0
}

func (c *conversion) sender(ctx context.Context, row sourceRow, addr *libsignalgo.Address) error {
	raw := row.blob("record")

	if !validIncomingSender(raw) {
		return signal.ErrInvalidAccountImport
	}

	record, err := libsignalgo.DeserializeSenderKeyRecord(raw)
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	stored, err := record.Serialize()
	if err != nil || !bytes.Equal(stored, raw) {
		return signal.ErrInvalidAccountImport
	}

	c.counts.SenderKeys++

	return protocolWrite(c.device.SenderKeyStore.StoreSenderKey(ctx, addr, uuid.UUID(row.blob("distribution_id")), record))
}

func (c *conversion) preKey(ctx context.Context, row sourceRow, keys mstore.PreKeyStore,
	identity *libsignalgo.PublicKey,
) error {
	keyID := uint32(row.integer("key_id"))
	if row.table == kyberTable {
		return c.kyber(ctx, row, keys, identity, keyID)
	}

	pub, priv, err := ecPair(row.blob("public_key"), row.blob("private_key"))
	if err != nil {
		return err
	}

	if row.table == signedTable {
		signature := row.blob("signature")

		verified, err := identity.Verify(row.blob("public_key"), signature)
		if err != nil || !verified || row.integer("timestamp") < 0 {
			return signal.ErrInvalidAccountImport
		}

		record, err := libsignalgo.NewSignedPreKeyRecord(keyID,
			time.UnixMilli(row.integer("timestamp")), pub, priv, signature)
		if err != nil {
			return signal.ErrInvalidAccountImport
		}

		c.counts.SignedPreKeys++

		return protocolWrite(keys.StoreSignedPreKey(ctx, keyID, record))
	}

	record, err := libsignalgo.NewPreKeyRecord(keyID, pub, priv)
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	c.counts.PreKeys++

	return protocolWrite(keys.StorePreKey(ctx, keyID, record))
}

//nolint:cyclop // Validate each independent metadata binding before storing either key class.
func (c *conversion) kyber(ctx context.Context, row sourceRow, keys mstore.PreKeyStore,
	identity *libsignalgo.PublicKey, keyID uint32,
) error {
	raw := row.blob("serialized")
	if !validKyberPair(raw, identity) {
		return signal.ErrInvalidAccountImport
	}

	record, err := libsignalgo.DeserializeKyberPreKeyRecord(raw)
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	stored, err := record.Serialize()
	if err != nil || !bytes.Equal(stored, raw) {
		return signal.ErrInvalidAccountImport
	}

	got, err := record.GetID()
	if err != nil || got != keyID {
		return signal.ErrInvalidAccountImport
	}

	ts, err := record.GetTimestamp()
	if err != nil || ts.UnixMilli() != row.integer("timestamp") || ts.UnixMilli() < 0 {
		return signal.ErrInvalidAccountImport
	}

	c.counts.KyberPreKeys++
	if row.integer("is_last_resort") == 1 {
		c.counts.LastResortKyberPreKeys++
		return protocolWrite(keys.StoreLastResortKyberPreKey(ctx, keyID, record))
	}

	return protocolWrite(keys.StoreKyberPreKey(ctx, keyID, record))
}

func validKyberPair(raw []byte, identity *libsignalgo.PublicKey) bool {
	record, err := session.DeserializeKyberPreKeyRecord(raw)
	if err != nil {
		return false
	}

	pub, err := record.PublicKey()
	if err != nil {
		return false
	}

	priv, err := record.SecretKey()
	if err != nil {
		return false
	}

	verified, err := identity.Verify(pub.Serialize(), record.Signature())
	if err != nil || !verified {
		return false
	}

	shared, ciphertext, err := pub.Encapsulate()
	if err != nil {
		return false
	}

	recovered, err := priv.Decapsulate(ciphertext)

	return err == nil && subtle.ConstantTimeCompare(shared, recovered) == 1
}

func validIncomingSender(raw []byte) bool {
	var record libpb.SenderKeyRecordStructure

	err := proto.Unmarshal(raw, &record)
	if err != nil || len(record.GetSenderKeyStates()) == 0 || len(record.GetSenderKeyStates()) > 5 {
		return false
	}

	for _, state := range record.GetSenderKeyStates() {
		signing := state.GetSenderSigningKey()
		if len(signing.GetPrivate()) != 0 || !senderPublic(signing.GetPublic()) ||
			len(state.GetSenderChainKey().GetSeed()) != 32 {
			return false
		}

		for _, key := range state.GetSenderMessageKeys() {
			if len(key.GetSeed()) != sourcePrivateKeyBytes {
				return false
			}
		}
	}

	return true
}

// Source record diagnostics cannot leave the converter.
func protocolWrite(err error) error {
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	return nil
}

func senderPublic(key []byte) bool { return len(key) == sourcePublicKeyBytes && key[0] == 5 }
