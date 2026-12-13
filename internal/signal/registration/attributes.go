//go:build linux && (cgo || libsignal_go)

package registration

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"

	"github.com/cwbudde/libsignal-go/accountkeys"
	"github.com/cwbudde/libsignal-go/curve"
	records "github.com/cwbudde/libsignal-go/proto"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
)

func (m *Material) MasterKey() ([32]byte, error) {
	if len(m.RecoveredMaster) > 0 {
		if m.EntropyPool != "" || len(m.RecoveredMaster) != 32 || [32]byte(m.RecoveredMaster) == [32]byte{} {
			return [32]byte{}, ErrMaterial
		}

		return [32]byte(m.RecoveredMaster), nil
	}

	pool, err := accountkeys.ParseAccountEntropyPool(m.EntropyPool)
	if err != nil {
		return [32]byte{}, ErrMaterial
	}

	return pool.DeriveSVRKey(), nil
}

type publicScope struct {
	identity      []byte
	signed, kyber SignedPreKey
}

func (s *KeyScope) validIDs(namespace string) bool {
	return s.Namespace == namespace && s.RegistrationID > 0 && s.RegistrationID <= maxRegistrationID &&
		s.SignedID == 1 && s.KyberID == 1 && s.NextEC == 1 &&
		s.NextSigned == nextAfterProvisioning && s.NextKyber == nextAfterProvisioning
}

func (s *KeyScope) publicKeys(namespace string) (publicScope, error) {
	if !s.validIDs(namespace) {
		return publicScope{}, ErrMaterial
	}

	var pair records.IdentityKeyPairStructure
	if !canonicalRecord(s.Identity, &pair) || !validEC(pair.GetPublicKey(), pair.GetPrivateKey()) {
		return publicScope{}, ErrMaterial
	}

	identity, err := curve.DeserializePublicKey(pair.GetPublicKey())
	if err != nil {
		return publicScope{}, ErrMaterial
	}

	signed, err := checkedPreKey(s.Signed, s.SignedID, identity, validEC)
	if err != nil {
		return publicScope{}, err
	}

	kyber, err := checkedPreKey(s.Kyber, s.KyberID, identity, validKyber)
	if err != nil {
		return publicScope{}, err
	}

	return publicScope{identity: pair.GetPublicKey(), signed: signed, kyber: kyber}, nil
}

func validPassword(value string) bool {
	password, err := base64.RawStdEncoding.Strict().DecodeString(value)
	return err == nil && len(password) == 16 && len(value) == 22
}

func (p publicScope) overlaps(other publicScope) bool {
	return bytes.Equal(p.identity, other.identity) || bytes.Equal(p.signed.PublicKey, other.signed.PublicKey) ||
		bytes.Equal(p.kyber.PublicKey, other.kyber.PublicKey)
}

func (m *Material) validatedKeys() (RegistrationPayload, error) {
	if m == nil || m.Version != materialVersion || !validPassword(m.Password) ||
		m.ACI.RegistrationID == m.PNI.RegistrationID {
		return RegistrationPayload{}, ErrMaterial
	}

	aci, err := m.ACI.publicKeys("ACI")
	if err != nil {
		return RegistrationPayload{}, err
	}

	pni, err := m.PNI.publicKeys("PNI")
	if err != nil || aci.overlaps(pni) {
		return RegistrationPayload{}, ErrMaterial
	}

	attrs, err := m.attributes()
	if err != nil {
		return RegistrationPayload{}, err
	}

	return RegistrationPayload{
		Password: m.Password, AccountAttributes: attrs, SkipDeviceTransfer: true,
		ACIIdentityKey: aci.identity, PNIIdentityKey: pni.identity, ACISignedPreKey: aci.signed, PNISignedPreKey: pni.signed,
		ACIPQLastResortPreKey: aci.kyber, PNIPQLastResortPreKey: pni.kyber,
	}, nil
}

func (m *Material) attributes() (AccountAttributes, error) {
	master, err := m.MasterKey()
	if err != nil {
		return AccountAttributes{}, err
	}

	recovery := hmac.New(sha256.New, master[:])
	recovery.Write([]byte("Registration Recovery"))

	profile, err := libsignalgo.DeserializeProfileKey(m.ProfileKey)
	if err != nil || profile == nil || profile.IsEmpty() {
		return AccountAttributes{}, ErrMaterial
	}

	access, err := profile.DeriveAccessKey()
	if err != nil {
		return AccountAttributes{}, ErrMaterial
	}

	return AccountAttributes{
		FetchesMessages: true,
		RegistrationID:  m.ACI.RegistrationID, PNIRegistrationID: m.PNI.RegistrationID,
		RecoveryPassword: recovery.Sum(nil), UnidentifiedAccessKey: *access, DiscoverableByPhoneNumber: false,
		UnrestrictedUnidentifiedAccess: false, Capabilities: map[string]bool{"spqr": true},
	}, nil
}

func (m *Material) Payload(sessionID string) (RegistrationPayload, error) {
	if !validID(sessionID) {
		return RegistrationPayload{}, ErrInvalidRequest
	}

	payload, err := m.validatedKeys()
	if err != nil {
		return RegistrationPayload{}, err
	}

	payload.SessionID = sessionID

	return payload, nil
}
