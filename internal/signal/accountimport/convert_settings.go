//go:build linux && (cgo || libsignal_go)

package accountimport

import (
	"context"
	"errors"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"google.golang.org/protobuf/proto"
)

func validateStorageKeys(account sourceAccount) error {
	for _, key := range []*string{account.PINMasterKey, account.StorageKey, account.MediaRootBackupKey} {
		if key != nil && !validSourceKey(*key, mstore.StorageServiceKeyLen) {
			return signal.ErrInvalidAccountImport
		}
	}

	return nil
}

func storageKeys(data *mstore.DeviceData, account sourceAccount) error {
	err := validateStorageKeys(account)
	if err != nil {
		return err
	}

	if account.PINMasterKey != nil {
		data.MasterKey = decoded(*account.PINMasterKey)
	}

	if account.StorageKey != nil {
		data.DerivedStorageKey = decoded(*account.StorageKey)
	}

	if account.MediaRootBackupKey != nil {
		data.MediaRootBackupKey = (*libsignalgo.BackupKey)(decoded(*account.MediaRootBackupKey))
	}

	if account.AccountEntropyPool != nil {
		if *account.AccountEntropyPool == "" {
			return signal.ErrInvalidAccountImport
		}

		data.AccountEntropyPool = libsignalgo.AccountEntropyPool(*account.AccountEntropyPool)
	}

	_, err = data.ResolveStorageServiceKey()
	if err != nil && !errors.Is(err, mstore.ErrStorageServiceKeyUnknown) {
		return signal.ErrInvalidAccountImport
	}

	return nil
}

func (c *conversion) settings(ctx context.Context, contacts *contactImport) error {
	cached := &signalpb.AccountRecord{}

	err := proto.Unmarshal(contacts.cachedSelf, cached)
	if err != nil || len(cached.GetProfileKey()) != 0 && len(cached.GetProfileKey()) != sourceProfileKeyBytes {
		return signal.ErrInvalidAccountImport
	}

	effective, err := AccountOverlay(contacts.cachedSelf, c.source.config, contacts.own[:])
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	c.device.AccountRecord = effective

	err = c.target.Devices.PutDevice(ctx, &c.device.DeviceData)
	if err != nil {
		return signal.ErrInvalidAccountImport
	}

	err = c.device.RecipientStore.StoreProfileKey(ctx, c.device.ACI, contacts.own)
	if err != nil {
		return signal.ErrInvalidAccountImport
	}
	// No stopped local cache, even an equal value with a storage ID, proves
	// remote freshness. Seed once, without installing target manifest progress.
	guards := AccountGuards(cached, effective, c.source.config, c.source.manifestVersion, false)
	contacts.guards = append(contacts.guards, guards...)

	return protocolWrite(c.device.PrivacyGuardStore.SeedPrivacyGuards(ctx, contacts.guards))
}
