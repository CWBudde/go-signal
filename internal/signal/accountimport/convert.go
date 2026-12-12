//go:build linux && (cgo || libsignal_go)

package accountimport

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/libsignal-go/address"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
)

// Only fixed categories cross the boundary. Neither SQLite nor protocol
// parser diagnostics are safe to include in a command error.
func conversionError(ctx context.Context, category string, err error) error {
	cause := signal.ErrInvalidAccountImport
	if ctx.Err() != nil {
		cause = ctx.Err()
	} else if errors.Is(err, signal.ErrUnsupportedAccountImport) {
		cause = signal.ErrUnsupportedAccountImport
	}

	return importError(category, cause)
}

type conversion struct {
	target *store.Store
	source *sourceDB
	device *mstore.Device
	counts signal.AccountImportCounts
}

func convert(ctx context.Context, target *store.Store, source *sourceDB,
	snap *snapshot,
) (signal.AccountImportCounts, error) {
	conv := conversion{target: target, source: source}

	err := target.ImportTransaction(ctx, func(txn context.Context) error {
		data, err := deviceData(snap.account)
		if err != nil {
			return conversionError(txn, "device keys", err)
		}

		err = storageKeys(data, snap.account)
		if err != nil {
			return conversionError(txn, "storage keys", err)
		}

		err = target.Devices.PutDevice(txn, data)
		if err != nil {
			return conversionError(txn, "device", err)
		}

		conv.device, err = target.Devices.DeviceByACI(txn, data.ACI)
		if err != nil || conv.device == nil {
			return conversionError(txn, "device read", err)
		}

		err = conv.protocol(txn, snap.account)
		if err != nil {
			return err
		}

		return conv.contacts(txn, snap.account)
	})
	if err != nil {
		return signal.AccountImportCounts{}, fmt.Errorf("offline conversion: %w", err)
	}

	return conv.counts, nil
}

func deviceData(a sourceAccount) (*mstore.DeviceData, error) {
	aci, err := localPair(a.ACI)
	if err != nil {
		return nil, err
	}

	pni, err := localPair(a.PNI)
	if err != nil {
		return nil, err
	}

	if *a.DeviceID > address.MaxValidDeviceID {
		return nil, signal.ErrInvalidAccountImport
	}

	aid, err := parseSourceServiceID(*a.ACI.ServiceID)
	if err != nil {
		return nil, err
	}

	pid, err := parseSourceServiceID(*a.PNI.ServiceID)
	if err != nil {
		return nil, err
	}

	return &mstore.DeviceData{
		ACI: aid.id, PNI: pid.id, DeviceID: int(*a.DeviceID), Number: *a.Number, Password: *a.Password,
		ACIIdentityKeyPair: aci, PNIIdentityKeyPair: pni,
		ACIRegistrationID: int(*a.ACI.RegistrationID), PNIRegistrationID: int(*a.PNI.RegistrationID),
	}, nil
}

func localPair(id *sourceIdentity) (*libsignalgo.IdentityKeyPair, error) {
	pub, priv, err := ecPair(decoded(*id.IdentityPublicKey), decoded(*id.IdentityPrivateKey))
	if err != nil {
		return nil, err
	}

	pair, err := libsignalgo.NewIdentityKeyPair(pub, priv)
	if err != nil {
		return nil, signal.ErrInvalidAccountImport
	}

	return pair, nil
}

// decoded is only used after validSourceKey has checked canonical base64.
func decoded(value string) []byte {
	data, _ := base64.StdEncoding.DecodeString(value)
	return data
}

func ecPair(public, private []byte) (*libsignalgo.PublicKey, *libsignalgo.PrivateKey, error) {
	if len(public) != sourcePublicKeyBytes || len(private) != sourcePrivateKeyBytes {
		return nil, nil, signal.ErrInvalidAccountImport
	}

	priv, err := libsignalgo.DeserializePrivateKey(private)
	if err != nil {
		return nil, nil, signal.ErrInvalidAccountImport
	}

	pub, err := priv.GetPublicKey()
	if err != nil {
		return nil, nil, signal.ErrInvalidAccountImport
	}

	raw, err := pub.Serialize()
	if err != nil || !bytes.Equal(raw, public) {
		return nil, nil, signal.ErrInvalidAccountImport
	}

	return pub, priv, nil
}

func (id sourceServiceID) service() libsignalgo.ServiceID {
	if id.pni {
		return libsignalgo.NewPNIServiceID(id.id)
	}

	return libsignalgo.NewACIServiceID(id.id)
}
