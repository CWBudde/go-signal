//go:build linux && (cgo || libsignal_go)

package accountimport_test

import (
	"log/slog"
	"testing"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/accountimport"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

const (
	pniDataField = "pniAccountData"
	aciDataField = "aciAccountData"
)

func convertedStore(t *testing.T, tree snapshotTree, wantSuccess bool) (*store.Store, signal.AccountImportCounts) {
	t.Helper()
	ctx := t.Context()

	snap := must(accountimport.OpenSnapshotForTest(ctx, tree.options(), tree.testOptions()))(t)
	defer func() { check(t, snap.Close()) }()

	dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)
	target := must(dir.OpenAccount(ctx, snapshotACI, zerolog.Nop()))(t)
	counts, err := snap.ConvertForTest(ctx, target)
	check(t, target.Close())

	if wantSuccess {
		check(t, err)
	} else if err == nil || counts != (signal.AccountImportCounts{}) {
		t.Fatal("failed conversion returned success or counts")
	}

	reopened := must(dir.OpenAccount(ctx, snapshotACI, zerolog.Nop()))(t)
	t.Cleanup(func() { check(t, reopened.Close()) })

	device := must(reopened.Devices.DeviceByACI(ctx, uuid.MustParse(snapshotACI)))(t)
	if (device != nil) != wantSuccess {
		t.Fatal("partial device")
	}

	return reopened, counts
}

func TestAccountImportProtocol(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)

	data, c := convertedStore(t, tree, true)
	if c.Identities != 1 || c.Sessions != 1 || c.SenderKeys != 1 || c.PreKeys != 6 || c.SignedPreKeys != 2 ||
		c.KyberPreKeys != 4 || c.LastResortKyberPreKeys != 2 {
		t.Fatalf("counts %+v", c)
	}

	if len(must(data.PendingIdentitySync(t.Context(), snapshotACI))(t)) != 0 {
		t.Fatal("unexpected sync")
	}

	for name, query := range map[string]string{
		"pair":      "UPDATE pre_key SET private_key=zeroblob(32)",
		"signature": "UPDATE signed_pre_key SET signature=zeroblob(64)",
		"kyber":     "UPDATE kyber_pre_key SET serialized=X'0000'",
		"time":      "UPDATE kyber_pre_key SET timestamp=timestamp/1000",
		"identity":  "UPDATE identity SET identity_key=zeroblob(33)",
		"remote":    "UPDATE identity SET identity_key=(SELECT public_key FROM pre_key LIMIT 1)",
		"local":     "UPDATE session SET account_id_type=1",
		"sender":    "UPDATE sender_key SET record=X'00'",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			editSQLFixture(t, tree, query)
			convertedStore(t, tree, false)
		})
	}
}

func TestAccountImportAllocatorSeed(t *testing.T) {
	t.Parallel()

	for name, value := range map[string]int{
		"nextPreKeyId": 5, "nextSignedPreKeyId": 2, "nextKyberPreKeyId": 0x1000000,
		"activeSignedPreKeyId": -2, "activeLastResortKyberPreKeyId": 3,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			editSnapshotJSON(t, tree.account, func(v map[string]any) {
				identity, _ := v[pniDataField].(map[string]any)
				identity[name] = value
			})
			convertedStore(t, tree, false)
		})
	}

	tree := conversionTree(t)
	editSQLFixture(t, tree, "DELETE FROM signed_pre_key; DELETE FROM kyber_pre_key; DELETE FROM pre_key")
	editSnapshotJSON(t, tree.account, func(v map[string]any) {
		for _, key := range []string{aciDataField, pniDataField} {
			id, _ := v[key].(map[string]any)
			id["nextPreKeyId"] = 0xffffff
			id["activeSignedPreKeyId"] = -1
			delete(id, "activeLastResortKyberPreKeyId")
		}
	})
	data, _ := convertedStore(t, tree, true)
	device := must(data.Devices.DeviceByACI(t.Context(), uuid.MustParse(snapshotACI)))(t)

	state := must(device.PNIPreKeyStore.PreKeyAllocatorState(t.Context()))(t)
	if state.NextEC != 0xffffff || state.ActiveSigned != nil || state.ActiveLastResort != nil {
		t.Fatal("allocator state")
	}
}
