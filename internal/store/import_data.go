//go:build cgo || libsignal_go

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.mau.fi/util/dbutil"
)

var errImportIdentity = errors.New("invalid imported identity or transaction")

// ImportTransaction binds both stores to one transaction on the private database.
func (s *Store) ImportTransaction(ctx context.Context, write func(context.Context) error) error {
	err := s.db.DoTxn(ctx, nil, func(txn context.Context) error {
		err := write(txn)
		if err != nil {
			return err
		}

		return txn.Err()
	})
	if err != nil {
		return fmt.Errorf("convert account: %w", err)
	}

	return nil
}

// SeedImportedIdentity inserts both trust copies without inventing history or
// queueing verification. The enclosing conversion must abort on any failure.
func (s *Store) SeedImportedIdentity(ctx context.Context, account string, rec IdentityRecord) error {
	_, inTxn := s.db.Execable(ctx).(dbutil.Transaction)
	bare, pni := strings.CutPrefix(rec.ServiceID, "PNI:")

	trust := map[string]string{
		"untrusted": "UNTRUSTED", "trusted-unverified": "TRUSTED_UNVERIFIED",
		"trusted-verified": "TRUSTED_VERIFIED",
	}[rec.Trust]
	if !inTxn || trust == "" || !canonicalImportID(account) || !canonicalImportID(bare) || !validSeed(rec) {
		return errImportIdentity
	}

	_, err := s.db.Exec(ctx, `INSERT INTO signalmeow_identity_keys (account_id,their_service_id,key,trust_level)
 VALUES ($1,$2,$3,$4)`, account, rec.ServiceID, rec.Key, trust)
	if err != nil {
		return fmt.Errorf("seed protocol identity: %w", err)
	}

	_, err = s.own.Exec(ctx, `INSERT INTO gosignal_identities (service_id,identity_key,trust)
 VALUES ($1,$2,$3)`, rec.ServiceID, rec.Key, rec.Trust)
	if err != nil {
		return fmt.Errorf("seed identity: %w", err)
	}

	if !pni {
		_, err = s.own.Exec(ctx, `INSERT INTO gosignal_storage_identities (service_id,local_key,local_trust,dirty)
 VALUES ($1,$2,$3,true)`, rec.ServiceID, rec.Key, rec.Trust)
		if err != nil {
			return fmt.Errorf("protect imported trust: %w", err)
		}
	}

	return nil
}

func canonicalImportID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func validSeed(rec IdentityRecord) bool {
	return len(rec.Key) == 33 && rec.Key[0] == 5 && rec.FirstSeen.IsZero() && rec.ChangedAt.IsZero() &&
		rec.PreviousKey == nil && !rec.PendingEvent
}
