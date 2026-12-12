//go:build linux && (cgo || libsignal_go)

package signal_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/accountimport"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/events"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"github.com/google/uuid"
)

func importedValue[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T { t.Helper(); importedOK(t, err); return value }
}

func importedOK(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func importedStorageAccount(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	data := filepath.Join(source, "data")

	const base = "synthetic-linked"

	path := filepath.Join(data, base+".d")
	importedOK(t, os.MkdirAll(path, 0o700))

	read := func(name string) []byte {
		t.Helper()
		return importedValue(os.ReadFile(filepath.Join("accountimport", "testdata", "java-0.103.0", name)))(t)
	}
	doc := bytes.Replace(read("account.json"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
		[]byte("ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="), 1)
	importedOK(t, os.WriteFile(filepath.Join(data, base), doc, 0o600))
	importedOK(t, os.WriteFile(filepath.Join(data, "accounts.json"), read("accounts.json"), 0o600))

	driver := "sqlite"
	if slices.Contains(sql.Drivers(), "sqlite3") {
		driver = "sqlite3"
	}

	database := importedValue(sql.Open(driver, filepath.Join(path, "account.db")))(t)
	for _, statement := range []string{
		string(read("schema.sql")), string(read("rows.sql")),
		`INSERT INTO key_value(key,value) VALUES ('retry-failed-messages',0),('config-read-receipts',0),
 ('storage-manifest-version',7);
 INSERT INTO recipient(aci,pni,blocked,profile_sharing) SELECT address,'PNI:'||address,1,1 FROM identity;
 INSERT INTO identity(address,identity_key,added_timestamp,trust_level)
 SELECT 'PNI:'||address,identity_key,0,0 FROM identity;`,
	} {
		_, err := database.ExecContext(t.Context(), statement)
		importedOK(t, err)
	}

	importedOK(t, database.Close())
	dest := t.TempDir()
	_, err := (accountimport.Importer{}).Import(t.Context(), signal.AccountImportOptions{SourceDir: source, DataDir: dest})
	importedOK(t, err)

	return dest
}

// Use the facade's registered storage handler and a newly opened account for
// each fetch so neither the block cache nor the trust cache can mask data loss.
func TestAccountImportFirstStorageFetchFacade(t *testing.T) {
	t.Parallel()

	dir := importedStorageAccount(t)
	for _, step := range []struct {
		version                  uint64
		match, rollback, changed bool
	}{
		{8, false, false, false},
		{9, true, true, false},
		{10, false, false, false},
		{11, true, false, false},
		{12, false, false, true},
	} {
		client := openSeeded(t, dir)
		applyImportedStorage(t, client, step.version, step.match, step.rollback)
		verifyImportedStorage(t, client, step.changed, step.match && !step.rollback)
		importedOK(t, client.Close())
		reopened := openSeeded(t, dir)
		verifyImportedStorage(t, reopened, step.changed, step.match && !step.rollback)
		importedOK(t, reopened.Close())
	}
}

func applyImportedStorage(t *testing.T, client signal.Client, version uint64, match, rollback bool) {
	t.Helper()
	ctx := t.Context()
	cli := signal.StorageProtocolClient(ctx, client)
	cli.EventHandler = func(events.SignalEvent) bool { return true }
	peer := importedValue(client.Identities(ctx, nil))(t)
	contact := &signalpb.ContactRecord{Whitelisted: true, IdentityState: signalpb.ContactRecord_VERIFIED}

	for _, identity := range peer {
		if identity.Recipient.ACI != "" {
			contact.Aci = identity.Recipient.ACI
			contact.Pni = identity.Recipient.ACI
			contact.IdentityKey = importedValue(hex.DecodeString(identity.Fingerprint))(t)
		}
	}

	account := &signalpb.AccountRecord{ReadReceipts: true, ProfileKey: bytes.Repeat([]byte{7}, 32)}

	if match {
		contact.Blocked = true
		contact.IdentityState = signalpb.ContactRecord_DEFAULT
		account.ReadReceipts = false
		account.ProfileKey = bytes.Clone(cli.Store.AccountRecord.GetProfileKey())
	}

	update := storageUpdate(version,
		&signalmeow.DecryptedStorageRecord{StorageRecord: &signalpb.StorageRecord{
			Record: &signalpb.StorageRecord_Account{Account: account},
		}},
		&signalmeow.DecryptedStorageRecord{StorageRecord: &signalpb.StorageRecord{
			Record: &signalpb.StorageRecord_Contact{Contact: contact},
		}})
	if rollback {
		update.MissingRecords = []string{"missing-import-record"}
	}

	err := cli.ApplyStorage(ctx, update)
	if rollback {
		if !errors.Is(err, signal.ErrStorageNotStored) {
			t.Fatal("expected rollback", err)
		}
	} else {
		importedOK(t, err)
	}

	if cli.Store.AccountRecord.GetReadReceipts() != (version == 12) {
		t.Fatal("live settings")
	}

	if contact.GetBlocked() != match || account.GetReadReceipts() == match {
		t.Fatal("raw storage changed")
	}
}

func verifyImportedStorage(t *testing.T, client signal.Client, changed, matched bool) {
	t.Helper()
	ctx := t.Context()

	want := signal.TrustUnverified
	if changed {
		want = signal.TrustVerified
	}

	identities := importedValue(client.Identities(ctx, nil))(t)
	if len(identities) != 2 {
		t.Fatal("lost typed trust")
	}

	var peer string

	for _, identity := range identities {
		if identity.Recipient.ACI != "" {
			peer = identity.Recipient.ACI
			if identity.Trust != want {
				t.Fatal("ACI trust")
			}
		} else if identity.Trust != signal.TrustUntrusted {
			t.Fatal("PNI trust")
		}
	}

	verifyImportedPrivacy(t, client, peer, changed, matched)
}

func verifyImportedPrivacy(t *testing.T, client signal.Client, peer string, changed, matched bool) {
	t.Helper()
	ctx := t.Context()
	device := signal.StorageProtocolClient(ctx, client).Store

	id := uuid.MustParse(peer)
	for _, sid := range []libsignalgo.ServiceID{libsignalgo.NewACIServiceID(id), libsignalgo.NewPNIServiceID(id)} {
		if importedValue(device.RecipientStore.IsBlocked(ctx, sid))(t) == changed {
			t.Fatal("blocking")
		}
	}

	if device.AccountRecord.GetReadReceipts() != changed {
		t.Fatal("receipt setting")
	}

	key := importedValue(device.RecipientStore.MyProfileKey(ctx))(t)
	if key == nil || bytes.Equal(key[:], bytes.Repeat([]byte{7}, 32)) != changed {
		t.Fatal("profile key")
	}

	raw := contactRecord(peer, matched)
	raw.StorageRecord.GetContact().Whitelisted = true
	fetch := func(context.Context) (*signalmeow.StorageUpdate, error) {
		return storageUpdate(14, raw, audienceRecord(signal.MyStoryID, "My Story", true)), nil
	}

	audiences := importedValue(signal.FetchStoryAudiences(ctx, client, fetch))(t)
	if (len(audiences.Audiences[0].Recipients) == 1) != changed {
		t.Fatal("story viewers")
	}
}
