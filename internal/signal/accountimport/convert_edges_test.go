//go:build linux && (cgo || libsignal_go)

package accountimport_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/cwbudde/go-signal/internal/store"
	libpb "github.com/cwbudde/libsignal-go/proto"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

func TestAccountImportProtocolArchive(t *testing.T) {
	t.Parallel()

	account := loadJavaCorpus(t).account(t, "aci-archived-current-source")
	for name, edit := range map[string]func(*libpb.SessionStructure){
		"historical": func(s *libpb.SessionStructure) { s.RemoteIdentityPublic = s.GetLocalIdentityPublic() },
		"milliseconds": func(s *libpb.SessionStructure) {
			s.PendingPreKey = &libpb.SessionStructure_PendingPreKey{
				BaseKey: s.GetLocalIdentityPublic(), Timestamp: 1700000000000,
			}
		},
		"local-key":          func(s *libpb.SessionStructure) { s.LocalIdentityPublic = s.GetRemoteIdentityPublic() },
		"local-registration": func(s *libpb.SessionStructure) { s.LocalRegistrationId++ },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := materializeAccount(t, account)
			database := openSQLFixture(t, tree.database)

			var raw []byte
			check(t, database.QueryRowContext(t.Context(), "SELECT record FROM session").Scan(&raw))

			record := &libpb.RecordStructure{}
			check(t, proto.Unmarshal(raw, record))

			archived := &libpb.SessionStructure{}
			check(t, proto.Unmarshal(record.GetPreviousSessions()[0], archived))
			edit(archived)
			record.PreviousSessions[0] = must(proto.Marshal(archived))(t)
			_, err := database.ExecContext(t.Context(), "UPDATE session SET record=?", must(proto.Marshal(record))(t))
			check(t, err)
			check(t, database.Close())
			convertedStore(t, tree, name == "historical")
		})
	}
}

func TestAccountImportProtocolKyberPair(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	database := openSQLFixture(t, tree.database)
	read := func(kind int) *libpb.SignedPreKeyRecordStructure {
		t.Helper()

		var raw []byte
		check(t, database.QueryRowContext(t.Context(),
			"SELECT serialized FROM kyber_pre_key WHERE account_id_type=? AND key_id=3", kind).Scan(&raw))

		record := &libpb.SignedPreKeyRecordStructure{}
		check(t, proto.Unmarshal(raw, record))

		return record
	}
	record := read(0)
	record.PrivateKey = read(1).GetPrivateKey()
	_, err := database.ExecContext(t.Context(),
		"UPDATE kyber_pre_key SET serialized=? WHERE account_id_type=0 AND key_id=3",
		must(proto.Marshal(record))(t))
	check(t, err)
	check(t, database.Close())
	convertedStore(t, tree, false)
}

func TestAccountImportAllocatorSeedZero(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	editSQLFixture(t, tree, `INSERT INTO signed_pre_key(account_id_type,key_id,public_key,private_key,signature,timestamp)
 SELECT account_id_type,0,public_key,private_key,signature,timestamp FROM signed_pre_key;
 UPDATE kyber_pre_key SET is_last_resort=1;
 INSERT INTO sender_key(address,device_id,distribution_id,record,created_timestamp)
 SELECT '`+snapshotACI+`',2,distribution_id,record,created_timestamp FROM sender_key`)
	editSnapshotJSON(t, tree.account, func(doc map[string]any) {
		snapshotJSONObject(t, doc[pniDataField])["serviceId"] = "PNI:" + snapshotACI
		snapshotJSONObject(t, doc[pniDataField])["activeSignedPreKeyId"] = 0
	})
	data, counts := convertedStore(t, tree, true)
	device := must(data.Devices.DeviceByACI(t.Context(), uuid.MustParse(snapshotACI)))(t)

	state := must(device.PNIPreKeyStore.PreKeyAllocatorState(t.Context()))(t)
	if counts.SignedPreKeys != 4 || counts.LastResortKyberPreKeys != 4 || counts.SenderKeys != 1 ||
		state.ActiveSigned == nil || *state.ActiveSigned != 0 {
		t.Fatal("retained records or active ID")
	}
}

func TestAccountImportProtocolRollback(t *testing.T) {
	t.Parallel()

	tables := []string{
		"device", "identity_keys", "sessions", "pre_keys", "kyber_pre_keys", "sender_keys",
		"prekey_allocators", "recipients", "privacy_guards",
	}
	for _, table := range tables {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)
			target := must(dir.OpenAccount(t.Context(), snapshotACI, zerolog.Nop()))(t)
			check(t, target.Close())
			database := openSQLFixture(t, filepath.Join(dir.AccountDir(snapshotACI), "account.db"))
			_, err := database.ExecContext(t.Context(), "CREATE TRIGGER reject BEFORE INSERT ON signalmeow_"+table+
				" BEGIN SELECT RAISE(ABORT,'reject'); END")
			check(t, err)
			convertedStore(t, tree, false)

			for _, other := range tables {
				var count int
				check(t, database.QueryRowContext(t.Context(), "SELECT count(*) FROM signalmeow_"+other).Scan(&count))

				if count != 0 {
					t.Fatal("partial conversion", other)
				}
			}
		})
	}
}
