//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/cwbudde/go-signal/internal/signal/registration"
	records "github.com/cwbudde/libsignal-go/proto"
	"google.golang.org/protobuf/proto"
)

func TestRegistrationMaterial(t *testing.T) {
	t.Parallel()

	m, err := registration.NewMaterial()
	if err != nil {
		t.Fatal(err)
	}

	checkAllocators(t, m)

	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}

	restored, err := registration.DecodeMaterial(data)
	if err != nil || !reflect.DeepEqual(restored, m) {
		t.Fatal("material changed on reopen")
	}

	payload, err := restored.Payload("session")
	if err != nil {
		t.Fatal(err)
	}

	checkAttributes(t, m, payload)
	checkPrivate(t, m, payload)

	data[len(data)/2] ^= 1

	_, err = registration.DecodeMaterial(data)
	if err == nil {
		t.Fatal("accepted corrupt checkpoint")
	}
}

func checkAllocators(t *testing.T, m *registration.Material) {
	t.Helper()

	for _, scope := range []registration.KeyScope{m.ACI, m.PNI} {
		if scope.SignedID != 1 || scope.KyberID != 1 || scope.NextEC != 1 || scope.NextSigned != 2 || scope.NextKyber != 2 {
			t.Fatal("allocator")
		}
	}
}

func checkAttributes(t *testing.T, m *registration.Material, payload registration.RegistrationPayload) {
	t.Helper()

	attrs := payload.AccountAttributes
	if !attrs.FetchesMessages || attrs.DiscoverableByPhoneNumber || attrs.UnrestrictedUnidentifiedAccess ||
		!payload.SkipDeviceTransfer || payload.Password != m.Password || attrs.RegistrationLock != "" {
		t.Fatal("registration policy")
	}

	checkIDs(t, m, payload)
	checkScope(t, m.ACI, payload.ACIIdentityKey, payload.ACISignedPreKey, payload.ACIPQLastResortPreKey)
	checkScope(t, m.PNI, payload.PNIIdentityKey, payload.PNISignedPreKey, payload.PNIPQLastResortPreKey)

	if !reflect.DeepEqual(attrs.Capabilities, map[string]bool{"spqr": true}) {
		t.Fatal("primary registration attributes")
	}
}

func checkIDs(t *testing.T, m *registration.Material, payload registration.RegistrationPayload) {
	t.Helper()

	attrs := payload.AccountAttributes
	if attrs.RegistrationID != m.ACI.RegistrationID || attrs.PNIRegistrationID != m.PNI.RegistrationID ||
		attrs.RegistrationID == attrs.PNIRegistrationID || bytes.Equal(payload.ACIIdentityKey, payload.PNIIdentityKey) {
		t.Fatal("scope registration IDs")
	}
}

func checkScope(t *testing.T, scope registration.KeyScope, identity []byte, signed, kyber registration.SignedPreKey) {
	t.Helper()

	var pair records.IdentityKeyPairStructure
	if proto.Unmarshal(scope.Identity, &pair) != nil || !bytes.Equal(identity, pair.GetPublicKey()) {
		t.Fatal("identity mismatch")
	}

	checkPreKey(t, scope.Signed, signed)
	checkPreKey(t, scope.Kyber, kyber)
}

func checkPreKey(t *testing.T, data []byte, wire registration.SignedPreKey) {
	t.Helper()

	var key records.SignedPreKeyRecordStructure
	if proto.Unmarshal(data, &key) != nil || key.GetId() != wire.KeyID || key.GetTimestamp() == 0 ||
		!bytes.Equal(key.GetPublicKey(), wire.PublicKey) || !bytes.Equal(key.GetSignature(), wire.Signature) {
		t.Fatal("prekey mismatch")
	}
}

func checkPrivate(t *testing.T, m *registration.Material, payload registration.RegistrationPayload) {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(body, []byte(m.Password)) || bytes.Contains(body, []byte(m.EntropyPool)) {
		t.Fatal("secret in request body")
	}

	for _, key := range [][]byte{
		m.ProfileKey, m.ACI.Identity, m.PNI.Identity,
		m.ACI.Signed, m.PNI.Signed, m.ACI.Kyber, m.PNI.Kyber,
	} {
		if bytes.Contains(body, []byte(base64.StdEncoding.EncodeToString(key))) {
			t.Fatal("private key in request body")
		}
	}
}

func TestRegistrationMaterialVectors(t *testing.T) {
	t.Parallel()

	m, err := registration.NewMaterial()
	if err != nil {
		t.Fatal(err)
	}
	// Rust zkgroup access_key_kat and account-keys derive_registration_recovery_password_known_answer.
	m.ProfileKey, err = hex.DecodeString("b95042a2c2d9e5b3bb09300ee408a172facd96e91b504e043a5a023dc4cff359")
	if err != nil {
		t.Fatal(err)
	}

	m.EntropyPool = ""
	m.RecoveredMaster = bytes.Repeat([]byte{0x2a}, 32)

	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}

	restored, err := registration.DecodeMaterial(data)
	if err != nil {
		t.Fatal(err)
	}

	payload, err := restored.Payload("session")
	if err != nil {
		t.Fatal(err)
	}

	attrs := payload.AccountAttributes
	if hex.EncodeToString(attrs.UnidentifiedAccessKey[:]) != "24fb96d4a5e333e9d4451205b9e2faed" ||
		hex.EncodeToString(attrs.RecoveryPassword) != "91f959cfee39676dedd028bc8bbbd1e91ffa6a42c57754d095fe8abe7f0d4f56" {
		t.Fatal("derivation mismatch")
	}
}

func TestRegistrationMaterialInvalid(t *testing.T) {
	t.Parallel()

	original, err := registration.NewMaterial()
	if err != nil {
		t.Fatal(err)
	}

	signed := swapSecret(t, original.ACI.Signed, original.PNI.Signed)

	kyber := swapSecret(t, original.PNI.Kyber, original.ACI.Kyber)
	for name, mutate := range map[string]func(*registration.Material){
		"swap":           func(m *registration.Material) { m.ACI, m.PNI = m.PNI, m.ACI },
		"identity":       func(m *registration.Material) { m.PNI.Identity = m.ACI.Identity },
		"signed":         func(m *registration.Material) { m.ACI.Signed = m.PNI.Signed },
		"kyber":          func(m *registration.Material) { m.ACI.Kyber = m.PNI.Kyber },
		"allocator":      func(m *registration.Material) { m.PNI.NextKyber = 1 },
		"registration":   func(m *registration.Material) { m.PNI.RegistrationID = m.ACI.RegistrationID },
		"conflict":       func(m *registration.Material) { m.RecoveredMaster = bytes.Repeat([]byte{1}, 32) },
		"signed private": func(m *registration.Material) { m.ACI.Signed = signed },
		"kyber private":  func(m *registration.Material) { m.PNI.Kyber = kyber },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := *original
			mutate(&m)

			// Check validation independently of the accidental corruption checksum.
			body, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}

			sum := sha256.Sum256(body)

			_, err = registration.DecodeMaterial(append(sum[:], body...))
			if err == nil {
				t.Fatal("reopened invalid material")
			}

			_, err = m.Encode()
			if err == nil {
				t.Fatal("saved invalid material")
			}

			_, err = m.Payload("session")
			if err == nil {
				t.Fatal("prepared request with invalid material")
			}
		})
	}
}

func swapSecret(t *testing.T, first, second []byte) []byte {
	t.Helper()

	var rec, other records.SignedPreKeyRecordStructure
	if proto.Unmarshal(first, &rec) != nil || proto.Unmarshal(second, &other) != nil {
		t.Fatal("invalid record")
	}

	rec.PrivateKey = other.GetPrivateKey()

	data, err := proto.Marshal(&rec)
	if err != nil {
		t.Fatal(err)
	}

	return data
}
