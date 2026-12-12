//go:build linux && (cgo || libsignal_go)

package accountimport_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"maps"
	"testing"

	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/events"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/types"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

const (
	masterField = "pinMasterKey"
	poolField   = "accountEntropyPool"
	peerNumber  = "+12025550112"
	contactRows = `INSERT INTO recipient(aci,pni,number,given_name,family_name,profile_given_name,profile_key,
 needs_pni_signature,blocked,profile_sharing,expiration_time,expiration_time_version)
 VALUES('` + snapshotOtherACI + `','PNI:` + snapshotOtherACI + `','` + peerNumber + `','Test','Contact','Peer',
 randomblob(32),
 1,1,1,4294967295,4294967295);
 INSERT INTO key_value(key,value) VALUES ('storage-manifest-version',7),('config-read-receipts',0);`
)

func conversionTree(t *testing.T) snapshotTree {
	t.Helper()
	tree := newSQLSnapshotTree(t)
	key := loadOverlayVectors(t).Cases[0].SelfProfileKey
	editSnapshotJSON(t, tree.account, func(v map[string]any) { v["profileKey"] = key })

	return tree
}

//nolint:cyclop // Compare the independent fields after reopening.
func TestAccountImportContactsGroups(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	master := libsignalgo.GroupMasterKey{1}
	group := must(master.GroupIdentifier())(t)
	editSQLFixture(t, tree, contactRows+fmt.Sprintf(`
 INSERT INTO recipient(number,given_name) VALUES('+12025550113','Number');
 INSERT INTO group_v2(group_id,master_key,distribution_id,profile_sharing,permission_denied)
 VALUES(X'%x',X'%x',randomblob(16),1,1)`, group[:], master[:]))

	data, counts := convertedStore(t, tree, true)
	if counts.Recipients != 3 || counts.Groups != 1 || counts.ChatTimers != 1 {
		t.Fatalf("counts %+v", counts)
	}

	ctx := t.Context()
	device := must(data.Devices.DeviceByACI(ctx, uuid.MustParse(snapshotACI)))(t)

	rec := must(device.RecipientStore.LoadRecipientByE164(ctx, peerNumber))(t)
	if rec == nil || rec.PNI != rec.ACI || !rec.Blocked || !rec.NeedsPNISignature ||
		rec.Whitelisted == nil || !*rec.Whitelisted ||
		rec.ContactName != "Test Contact" || rec.Profile.Name != "Peer" || rec.Profile.Key.IsEmpty() {
		t.Fatal("contact")
	}

	number := must(device.RecipientStore.LoadRecipientByE164(ctx, "+12025550113"))(t)
	if number == nil || number.ContactName != "Number" || number.ACI != uuid.Nil {
		t.Fatal("number-only")
	}

	timer, found, err := data.ChatTimer(ctx, snapshotOtherACI)
	check(t, err)

	if !found || timer.Seconds != 0xffffffff || timer.Version != 0xffffffff {
		t.Fatal("timer")
	}

	key := must(device.GroupStore.MasterKeyFromGroupIdentifier(ctx, types.BytesToGroupIdentifier(group)))(t)
	if string(key) != base64.StdEncoding.EncodeToString(master[:]) {
		t.Fatal("group")
	}
}

func TestAccountImportKeysPrivacy(t *testing.T) {
	t.Parallel()
	vectors := loadStorageKeyVectors(t)

	vector := vectors[0]
	for name, keys := range map[string]map[string]any{
		"derived": {"storageKey": vector.StorageKey}, "master": {masterField: vector.MasterKey},
		"pool":   {poolField: vector.AccountEntropyPool},
		"all":    {"storageKey": vector.StorageKey, masterField: vector.MasterKey, poolField: vector.AccountEntropyPool},
		"absent": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			overlay := loadOverlayVectors(t)
			editSnapshotJSON(t, tree.account, func(doc map[string]any) {
				maps.Copy(doc, keys)

				doc["mediaRootBackupKey"] = vector.StorageKey
			})
			editSQLFixture(t, tree, fmt.Sprintf(
				"INSERT INTO recipient(aci,storage_id,storage_record) VALUES('%s',randomblob(16),X'%x')",
				snapshotACI, overlay.CachedRecord))
			data, _ := convertedStore(t, tree, true)

			device := must(data.Devices.DeviceByACI(t.Context(), uuid.MustParse(snapshotACI)))(t)
			if name != "absent" {
				key := must(device.ResolveStorageServiceKey())(t)
				if !bytes.Equal(key[:], vector.StorageKey) {
					t.Fatal("resolved storage key")
				}
			}

			if device.MediaRootBackupKey == nil || !bytes.Equal(device.MediaRootBackupKey[:], vector.StorageKey) ||
				device.EphemeralBackupKey != nil {
				t.Fatal("backup")
			}

			expected := &signalpb.AccountRecord{}
			check(t, proto.Unmarshal(overlay.Cases[0].AccountRecord, expected))

			if !proto.Equal(expected, device.AccountRecord) {
				t.Fatal("account overlay")
			}
		})
	}
}

func TestAccountImportFirstStorageFetch(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	editSQLFixture(t, tree, contactRows)
	data, _ := convertedStore(t, tree, true)
	ctx := t.Context()

	device := must(data.Devices.DeviceByACI(ctx, uuid.MustParse(snapshotACI)))(t)
	if must(device.PrivacyGuardStore.StorageManifestVersion(ctx))(t) != 0 {
		t.Fatal("imported highwater")
	}

	for _, step := range []struct {
		version         uint64
		match, expected bool
	}{
		{5, false, true},
		{6, false, true},
		{7, true, true},
		{7, false, true},
		{8, false, true},
		{9, true, true},
		{10, false, false},
	} {
		client := signalmeow.NewClient(device, zerolog.Nop(), func(events.SignalEvent) bool { return true })
		contact := &signalpb.ContactRecord{
			Aci: snapshotOtherACI, Pni: snapshotOtherACI,
			Blocked: step.match, Whitelisted: step.match,
		}

		account := &signalpb.AccountRecord{ReadReceipts: !step.match, ProfileKey: bytes.Repeat([]byte{7}, 32)}
		if step.match {
			account.ProfileKey = loadOverlayVectors(t).Cases[0].SelfProfileKey
		}

		update := &signalmeow.StorageUpdate{Version: step.version, NewRecords: []*signalmeow.DecryptedStorageRecord{
			{StorageRecord: &signalpb.StorageRecord{Record: &signalpb.StorageRecord_Account{Account: account}}},
			{StorageRecord: &signalpb.StorageRecord{Record: &signalpb.StorageRecord_Contact{Contact: contact}}},
		}}
		if step.version == 5 {
			update.NewRecords = nil
		}

		check(t, client.ApplyStorage(ctx, update))
		device = must(data.Devices.DeviceByACI(ctx, uuid.MustParse(snapshotACI)))(t)

		peer := uuid.MustParse(snapshotOtherACI)
		if device.AccountRecord.GetReadReceipts() == step.expected ||
			must(device.RecipientStore.IsBlocked(ctx, libsignalgo.NewPNIServiceID(peer)))(t) != step.expected ||
			must(device.RecipientStore.IsBlocked(ctx, libsignalgo.NewACIServiceID(peer)))(t) != step.expected {
			t.Fatalf("version %d", step.version)
		}
	}
}

func TestAccountImportRefuseContactData(t *testing.T) {
	t.Parallel()

	for name, query := range map[string]string{
		"empty-profile": "INSERT INTO recipient(aci,profile_key) VALUES('" + snapshotOtherACI + "',zeroblob(32))",
		"self":          "INSERT INTO recipient(aci,profile_key) VALUES('" + snapshotACI + "',randomblob(32))",
		"group": "INSERT INTO group_v2(group_id,master_key,distribution_id,profile_sharing) " +
			"VALUES(randomblob(32),randomblob(32),randomblob(16),1)",
		"record": "INSERT INTO recipient(aci,storage_id,storage_record) VALUES('" + snapshotOtherACI +
			"',randomblob(16),X'00')",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			editSQLFixture(t, tree, query)
			convertedStore(t, tree, false)
		})
	}

	vector := loadStorageKeyVectors(t)[0]
	for name, value := range map[string]any{
		"profileKey": make([]byte, 32), masterField: make([]byte, 32), poolField: "",
		"mediaRootBackupKey": "malformed",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			editSnapshotJSON(t, tree.account, func(v map[string]any) { v["storageKey"] = vector.StorageKey; v[name] = value })
			convertedStore(t, tree, false)
		})
	}
}

func TestAccountImportContactsGroupsPNIOnly(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	editSQLFixture(t, tree, `INSERT INTO recipient(pni,number,given_name,profile_given_name,profile_key,
 needs_pni_signature,profile_sharing,nick_name) VALUES('PNI:`+snapshotOtherACI+`','`+peerNumber+`','Contact',
 'Profile',randomblob(32),1,1,'Nickname')`)
	data, _ := convertedStore(t, tree, true)
	ctx := t.Context()
	device := must(data.Devices.DeviceByACI(ctx, uuid.MustParse(snapshotACI)))(t)

	rec := must(device.RecipientStore.LoadRecipientByE164(ctx, peerNumber))(t)
	if rec == nil || rec.ACI != uuid.Nil || rec.PNI.String() != snapshotOtherACI || !rec.NeedsPNISignature ||
		rec.Profile.Key.IsEmpty() || rec.Profile.Name != "Profile" || rec.Nickname != "Nickname" ||
		rec.Whitelisted == nil || !*rec.Whitelisted {
		t.Fatal("lost PNI-only fields")
	}
}

func TestAccountImportCachedContactIDs(t *testing.T) {
	t.Parallel()

	peerID := uuid.MustParse(snapshotOtherACI)
	for _, testCase := range []struct {
		name   string
		cached *signalpb.ContactRecord
		valid  bool
	}{
		{"empty", &signalpb.ContactRecord{}, false},
		{"missing PNI", &signalpb.ContactRecord{Aci: snapshotOtherACI}, false},
		{"missing ACI", &signalpb.ContactRecord{PniBinary: peerID[:]}, false},
		{"conflicting", &signalpb.ContactRecord{Aci: snapshotOtherACI, AciBinary: uuid.Nil[:], Pni: snapshotOtherACI}, false},
		{"mixed", &signalpb.ContactRecord{Aci: snapshotOtherACI, PniBinary: peerID[:]}, true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			raw := must(proto.Marshal(testCase.cached))(t)
			editSQLFixture(t, tree, contactRows+fmt.Sprintf(
				"UPDATE recipient SET storage_id=randomblob(16), storage_record=X'%x'", raw))
			convertedStore(t, tree, testCase.valid)
		})
	}
}
