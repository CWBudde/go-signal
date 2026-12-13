//go:build linux && (cgo || libsignal_go)

package registration

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"time"

	"github.com/cwbudde/libsignal-go/accountkeys"
	"github.com/cwbudde/libsignal-go/curve"
	"github.com/cwbudde/libsignal-go/kem"
	records "github.com/cwbudde/libsignal-go/proto"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"google.golang.org/protobuf/proto"
)

const (
	materialVersion       = 1
	maxRegistrationID     = 16383
	nextAfterProvisioning = 2
)

var ErrMaterial = errors.New("invalid registration key material")

// Material belongs only in the private pending record. A recovered master key
// replaces the provisional entropy pool, never coexists with it.
type Material struct {
	Version         int
	Password        string
	ProfileKey      []byte
	EntropyPool     string
	RecoveredMaster []byte
	ACI, PNI        KeyScope
}

// KeyScope keeps the exact backend serializations, including signed timestamps.
type KeyScope struct {
	Namespace                     string
	RegistrationID                uint16
	Identity, Signed, Kyber       []byte
	SignedID, KyberID             uint32
	NextEC, NextSigned, NextKyber uint32
}

func NewMaterial() (*Material, error) {
	pool, err := accountkeys.GenerateAccountEntropyPool()
	if err != nil {
		return nil, ErrMaterial
	}

	var password [16]byte
	rand.Read(password[:])
	m := &Material{
		Version: materialVersion, Password: base64.RawStdEncoding.EncodeToString(password[:]),
		ProfileKey: make([]byte, libsignalgo.ProfileKeyLength), EntropyPool: pool.String(),
	}
	rand.Read(m.ProfileKey)

	m.ACI, err = newScope("ACI", 0)
	if err != nil {
		return nil, err
	}

	m.PNI, err = newScope("PNI", m.ACI.RegistrationID)
	if err != nil {
		return nil, err
	}

	return m, nil
}

func newScope(namespace string, exclude uint16) (KeyScope, error) {
	scope := KeyScope{
		Namespace: namespace, SignedID: 1, KyberID: 1, NextEC: 1,
		NextSigned: nextAfterProvisioning, NextKyber: nextAfterProvisioning,
	}
	for scope.RegistrationID == 0 || scope.RegistrationID == exclude {
		id, err := rand.Int(rand.Reader, big.NewInt(maxRegistrationID))
		if err != nil {
			return KeyScope{}, ErrMaterial
		}

		scope.RegistrationID = uint16(id.Uint64() + 1)
	}

	identity, err := libsignalgo.GenerateIdentityKeyPair()
	if err != nil {
		return KeyScope{}, ErrMaterial
	}

	scope.Identity, err = identity.Serialize()
	if err != nil {
		return KeyScope{}, ErrMaterial
	}

	scope.Signed, err = newSignedRecord(identity.GetPrivateKey(), scope.SignedID)
	if err != nil {
		return KeyScope{}, err
	}

	scope.Kyber, err = newKyberRecord(identity.GetPrivateKey(), scope.KyberID)
	if err != nil {
		return KeyScope{}, err
	}

	return scope, nil
}

func newSignedRecord(identity *libsignalgo.PrivateKey, keyID uint32) ([]byte, error) {
	private, err := libsignalgo.GeneratePrivateKey()
	if err != nil {
		return nil, ErrMaterial
	}

	public, err := private.GetPublicKey()
	if err != nil {
		return nil, ErrMaterial
	}

	data, err := public.Serialize()
	if err != nil {
		return nil, ErrMaterial
	}

	signature, err := identity.Sign(data)
	if err != nil {
		return nil, ErrMaterial
	}

	record, err := libsignalgo.NewSignedPreKeyRecord(keyID, time.Now(), public, private, signature)
	if err != nil {
		return nil, ErrMaterial
	}

	encoded, err := record.Serialize()
	if err != nil {
		return nil, ErrMaterial
	}

	return encoded, nil
}

func newKyberRecord(identity *libsignalgo.PrivateKey, keyID uint32) ([]byte, error) {
	pair, err := libsignalgo.KyberKeyPairGenerate()
	if err != nil {
		return nil, ErrMaterial
	}

	public, err := pair.GetPublicKey()
	if err != nil {
		return nil, ErrMaterial
	}

	data, err := public.Serialize()
	if err != nil {
		return nil, ErrMaterial
	}

	signature, err := identity.Sign(data)
	if err != nil {
		return nil, ErrMaterial
	}

	record, err := libsignalgo.NewKyberPreKeyRecord(keyID, time.Now(), pair, signature)
	if err != nil {
		return nil, ErrMaterial
	}

	encoded, err := record.Serialize()
	if err != nil {
		return nil, ErrMaterial
	}

	return encoded, nil
}

// Encode prefixes canonical JSON with a checksum to detect accidental changes
// even to otherwise valid secrets such as the password.
func (m *Material) Encode() ([]byte, error) {
	_, err := m.validatedKeys()
	if err != nil {
		return nil, err
	}

	data, err := json.Marshal(m)
	if err != nil {
		return nil, ErrMaterial
	}

	sum := sha256.Sum256(data)

	return append(sum[:], data...), nil
}

func DecodeMaterial(data []byte) (*Material, error) {
	if len(data) <= sha256.Size || len(data) > 32<<10 {
		return nil, ErrMaterial
	}

	body := data[sha256.Size:]

	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], data[:sha256.Size]) {
		return nil, ErrMaterial
	}

	var m Material
	if json.Unmarshal(body, &m) != nil {
		return nil, ErrMaterial
	}

	canonical, err := m.Encode()
	if err != nil || !bytes.Equal(canonical, data) {
		return nil, ErrMaterial
	}

	return &m, nil
}

func canonicalRecord(data []byte, record proto.Message) bool {
	if proto.Unmarshal(data, record) != nil || len(record.ProtoReflect().GetUnknown()) != 0 {
		return false
	}

	encoded, err := proto.Marshal(record)

	return err == nil && bytes.Equal(encoded, data)
}

func validEC(public, private []byte) bool {
	key, err := curve.DeserializePrivateKey(private)
	if err != nil || !bytes.Equal(key.Serialize(), private) {
		return false
	}

	derived, err := key.PublicKey()

	return err == nil && bytes.Equal(derived.Serialize(), public)
}

// The native wrapper cannot export a Kyber secret. Check the persisted pair
// using the common Signal record format and an actual KEM round trip.
func validKyber(public, private []byte) bool {
	pair, err := kem.KeyPairFromPublicAndSecret(public, private)
	if err != nil || pair.PublicKey.KeyType() != kem.KeyTypeKyber1024 {
		return false
	}

	secret, ciphertext, err := pair.PublicKey.Encapsulate()
	if err != nil {
		return false
	}

	recovered, err := pair.SecretKey.Decapsulate(ciphertext)

	return err == nil && subtle.ConstantTimeCompare(secret, recovered) == 1
}

func checkedPreKey(data []byte, keyID uint32, identity curve.PublicKey,
	validPair func([]byte, []byte) bool,
) (SignedPreKey, error) {
	var key records.SignedPreKeyRecordStructure
	if !canonicalRecord(data, &key) || key.GetId() != keyID ||
		key.GetTimestamp() == 0 || key.GetTimestamp() > math.MaxInt64 ||
		!identity.VerifySignature(key.GetSignature(), key.GetPublicKey()) ||
		!validPair(key.GetPublicKey(), key.GetPrivateKey()) {
		return SignedPreKey{}, ErrMaterial
	}

	return SignedPreKey{KeyID: keyID, PublicKey: key.GetPublicKey(), Signature: key.GetSignature()}, nil
}
