//go:build linux && (cgo || libsignal_go)

package accountimport_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/accountimport"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/google/uuid"
)

func TestAccountImportOfflineProcess(t *testing.T) {
	t.Parallel()

	mode := os.Getenv("GOSIGNAL_CONVERTER_TRACE")
	if mode == "" {
		t.Skip("run scripts/test-account-import-converter.sh")
	}

	tree := conversionTree(t)
	if mode == "refusal" {
		editSQLFixture(t, tree, "UPDATE signed_pre_key SET signature=zeroblob(64)")
	}

	before := snapshotFiles(t, tree.source)

	got, err := (accountimport.Importer{}).Import(t.Context(), tree.options())
	if mode == "refusal" {
		if !errors.Is(err, signal.ErrInvalidAccountImport) {
			t.Fatal("expected signature refusal", err)
		}
	} else {
		check(t, err)

		if got.Account.ACI != snapshotACI {
			t.Fatal("missing published result")
		}
	}

	if !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
		t.Fatal("source changed")
	}
}

func TestAccountImportConverterBackendStep(t *testing.T) {
	t.Parallel()

	root := os.Getenv("GOSIGNAL_CONVERTER_DIR")
	if root == "" {
		t.Skip("run scripts/test-account-import-converter.sh")
	}

	action := os.Getenv("GOSIGNAL_CONVERTER_ACTION")

	corpus := loadJavaCorpus(t)
	if len(corpus.Scenarios) != 12 {
		t.Fatal("scenario count")
	}

	for _, scenario := range corpus.Scenarios {
		t.Run(scenario.ID, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(root, scenario.ID)
			account := corpus.account(t, scenario.SourceAccountID)

			switch action {
			case "import":
				tree := materializeAccount(t, account)
				tree.destination = filepath.Join(dir, account.ID)
				before := snapshotFiles(t, tree.source)

				result := must((accountimport.Importer{}).Import(t.Context(), tree.options()))(t)
				if result.Account.ACI != account.ACI || !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
					t.Fatal("source or result")
				}

				restoreJavaAccount(t, dir, scenario.PeerAccountID)
				writeJSON(t, filepath.Join(dir, "exchange.json"), exchangeState{Pending: scenario.Queued[0]})
			case "verify":
				verifyConverted(t, dir, account, corpus)
				compatibilityStep(t, dir, scenario.ID, "advance")
			case "advance":
				compatibilityStep(t, dir, scenario.ID, "advance")
			default:
				t.Fatal("unknown converter step")
			}
		})
	}
}

// Only the independent peer is restored directly. Every source record goes
// through the reviewed SQL layout and the public importer.
func materializeAccount(t *testing.T, account javaAccount) snapshotTree {
	t.Helper()
	tree := conversionTree(t)
	editSnapshotJSON(t, filepath.Join(tree.data, "accounts.json"), func(doc map[string]any) {
		doc["accounts"] = []map[string]string{{
			snapshotNumberField: "+12025550111", "path": snapshotBasename,
			"environment": snapshotLive, "uuid": account.ACI,
		}}
	})
	editSnapshotJSON(t, tree.account, func(doc map[string]any) {
		doc["deviceId"] = account.DeviceID
		for kind, field := range map[string]string{namespaceACI: aciDataField, namespacePNI: pniDataField} {
			identity, _ := doc[field].(map[string]any)

			identity["serviceId"] = account.ACI
			if kind == namespacePNI {
				identity["serviceId"] = "PNI:" + account.PNI
			}

			identity["registrationId"] = account.Stores[kind].RegistrationID
			identity["identityPublicKey"] = account.SourceRows[kind].IdentityPublic
			identity["identityPrivateKey"] = account.SourceRows[kind].IdentityPrivate
		}
	})
	database := openSQLFixture(t, tree.database)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := database.ExecContext(t.Context(), query, args...)
		check(t, err)
	}
	exec("DELETE FROM pre_key; DELETE FROM signed_pre_key; DELETE FROM kyber_pre_key;" +
		"DELETE FROM identity; DELETE FROM session; DELETE FROM sender_key")

	for scope, kind := range []string{namespaceACI, namespacePNI} {
		insertCorpusRows(t, scope, account.SourceRows[kind], account.Stores[kind], exec)
	}

	check(t, database.Close())

	return tree
}

func insertCorpusRows(t *testing.T, scope int, rows sourceRows, snap javaSnapshot, exec func(string, ...any)) {
	t.Helper()

	for _, key := range rows.PreKeys {
		exec("INSERT INTO pre_key(account_id_type,key_id,public_key,private_key) VALUES(?,?,?,?)",
			scope, key.ID, key.PublicKey, key.PrivateKey)
	}

	for _, key := range rows.SignedPreKeys {
		exec(`INSERT INTO signed_pre_key(account_id_type,key_id,public_key,private_key,signature,timestamp)
 VALUES(?,?,?,?,?,?)`, scope, key.ID, key.PublicKey, key.PrivateKey, key.Signature, key.TimestampMilliseconds)
	}

	for _, key := range rows.KyberPreKeys {
		exec(`INSERT INTO kyber_pre_key(account_id_type,key_id,serialized,is_last_resort,timestamp)
 VALUES(?,?,?,?,?)`, scope, key.ID, key.Serialized, key.LastResort, key.TimestampMilliseconds)
	}

	for peer, key := range snap.Identities {
		exec("INSERT INTO identity(address,identity_key,added_timestamp,trust_level) VALUES(?,?,0,1)", peer, key)
	}

	for peer, raw := range snap.Sessions {
		parts := strings.Split(peer, "/")
		exec("INSERT INTO session(account_id_type,address,device_id,record) VALUES(?,?,?,?)",
			scope, parts[0], parts[1], raw)
	}

	for peer, raw := range snap.SenderKeys {
		parts := strings.Split(peer, "/")
		dist := uuid.MustParse(parts[2])
		exec(`INSERT INTO sender_key(address,device_id,distribution_id,record,created_timestamp)
 VALUES(?,?,?,?,0)`, parts[0], parts[1], dist[:], raw)
	}
}

//nolint:cyclop // Check every retained record category before advancing ratchets.
func verifyConverted(t *testing.T, dir string, account javaAccount, corpus javaCorpus) {
	t.Helper()

	src := openJavaAccount(t, dir, account.ID)
	defer src.close(t)

	verifyRestored(t, src, account, corpus)

	ctx := t.Context()
	if len(must(src.device.PrivacyGuardStore.PrivacyGuards(ctx))(t)) != 7 {
		t.Fatal("missing account guards")
	}

	for kind, snap := range account.Stores {
		_, _, keys := src.scopes(kind)

		state := must(keys.PreKeyAllocatorState(ctx))(t)
		if state.NextEC != 100 || state.NextKyber != 100 || state.NextSigned != 100 ||
			*state.ActiveSigned != 2 || *state.ActiveLastResort != 4 {
			t.Fatal("allocator")
		}

		for _, key := range account.SourceRows[kind].PreKeys {
			record := must(keys.LoadPreKey(ctx, key.ID))(t)
			equal(t, must(record.Serialize())(t), snap.PreKeys[strconv.Itoa(int(key.ID))])
		}

		for _, key := range account.SourceRows[kind].SignedPreKeys {
			record := must(keys.LoadSignedPreKey(ctx, key.ID))(t)
			equal(t, must(record.Serialize())(t), snap.SignedPreKeys[strconv.Itoa(int(key.ID))])
		}

		for peer, key := range snap.Identities {
			identity := must(src.data.Identity(ctx, peer))(t)
			equal(t, identity.Key, key)

			if identity.Trust != "trusted-unverified" {
				t.Fatal("lost trust")
			}
		}

		for peer, raw := range snap.SenderKeys {
			parts := strings.Split(peer, "/")
			record := must(src.device.SenderKeyStore.LoadSenderKey(ctx, parseAddress(t, parts[0]+"/"+parts[1]),
				uuid.MustParse(parts[2])))(t)
			equal(t, must(record.Serialize())(t), raw)
		}
	}
}

// Build a stopped source with a local chain and prior sharing authorization.
// The other backend runs the fork's first-send path on the published database.
func TestAccountImportOutboundFixture(t *testing.T) {
	t.Parallel()

	dir := os.Getenv("GOSIGNAL_CONVERTER_DIR")
	if dir == "" {
		t.Skip("run scripts/test-account-import-converter.sh")
	}

	tree := conversionTree(t)
	tree.destination = filepath.Join(dir, "outbound")
	master := libsignalgo.GroupMasterKey{1}
	group := must(master.GroupIdentifier())(t)
	editSQLFixture(t, tree, fmt.Sprintf(`
 INSERT INTO group_v2(group_id,master_key,distribution_id,profile_sharing)
 SELECT X'%x',X'%x',distribution_id,1 FROM sender_key;
 INSERT INTO sender_key_shared(address,device_id,distribution_id,timestamp)
 SELECT address,device_id,distribution_id,0 FROM sender_key;
 UPDATE sender_key SET address='%s',device_id=2;`, group[:], master[:], snapshotACI))

	result := must((accountimport.Importer{}).Import(t.Context(), tree.options()))(t)
	if result.Counts.Groups != 1 || result.Counts.SenderKeys != 0 {
		t.Fatal("outbound state")
	}
}
