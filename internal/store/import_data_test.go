//go:build cgo || libsignal_go

package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/cwbudde/go-signal/internal/store"
	"github.com/google/uuid"
)

func importedIdentity(trust string) store.IdentityRecord {
	return store.IdentityRecord{
		ServiceID: uuid.NewString(), Key: append([]byte{5}, bytes.Repeat([]byte{1}, 32)...),
		Trust: trust,
	}
}

func TestImportDataTransaction(t *testing.T) {
	t.Parallel()
	data := verificationStore(t)
	rec := importedIdentity(verificationVerified)

	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		err := data.ImportTransaction(ctx, func(tx context.Context) error {
			err := data.SeedImportedIdentity(tx, testACI, rec)
			if err != nil {
				return fmt.Errorf("seed: %w", err)
			}

			if cancelled {
				cancel()
				return nil
			}

			return errVerificationRollback
		})

		cancel()

		if !errors.Is(err, errVerificationRollback) && !errors.Is(err, context.Canceled) {
			t.Fatalf("rollback: %v", err)
		}

		got, err := data.Identity(t.Context(), rec.ServiceID)
		if err != nil || got != nil {
			t.Fatal("identity survived rollback", err)
		}

		obs, err := data.StorageIdentity(t.Context(), rec.ServiceID)
		if err != nil || obs != nil {
			t.Fatal("observation survived rollback", err)
		}
	}
}

func TestSeedImportedIdentity(t *testing.T) {
	t.Parallel()
	data := verificationStore(t)
	ctx := t.Context()

	for trust, protocol := range map[string]string{
		verificationVerified:   "TRUSTED_VERIFIED",
		verificationUnverified: "TRUSTED_UNVERIFIED", verificationUntrusted: "UNTRUSTED",
	} {
		rec := importedIdentity(trust)
		if data.SeedImportedIdentity(ctx, testACI, rec) == nil {
			t.Fatal("outside transaction")
		}

		for _, prefix := range []string{"", "PNI:"} {
			rec.ServiceID = prefix + rec.ServiceID

			seed := func(tx context.Context) error { return data.SeedImportedIdentity(tx, testACI, rec) }

			err := data.ImportTransaction(ctx, seed)
			if err != nil {
				t.Fatal(err)
			}

			if data.ImportTransaction(ctx, seed) == nil {
				t.Fatal("overwritten")
			}

			verifySeed(t, data, rec, protocol, prefix == "")
		}
	}

	queued, err := data.PendingIdentitySync(ctx, testACI)
	if err != nil || len(queued) != 0 {
		t.Fatal("outbox", err)
	}
}

func verifySeed(t *testing.T, data *store.Store, rec store.IdentityRecord, protocol string, aci bool) {
	t.Helper()
	ctx := t.Context()

	got, err := data.Identity(ctx, rec.ServiceID)
	if err != nil || !reflect.DeepEqual(got, &rec) {
		t.Fatal("wrong history", err)
	}

	var want *store.StorageIdentity
	if aci {
		want = &store.StorageIdentity{ServiceID: rec.ServiceID, LocalKey: rec.Key, LocalTrust: rec.Trust, Dirty: true}
	}

	obs, err := data.StorageIdentity(ctx, rec.ServiceID)
	if err != nil || !reflect.DeepEqual(obs, want) {
		t.Fatal("wrong observation", err)
	}

	level, err := data.ProtocolTrustForTest(ctx, testACI, rec)
	if err != nil || level != protocol {
		t.Fatal("wrong protocol trust", err)
	}
}
