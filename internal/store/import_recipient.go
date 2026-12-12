//go:build cgo || libsignal_go

package store

import (
	"context"
	"fmt"

	"go.mau.fi/util/dbutil"
)

// ImportedContact contains fields omitted by the fork's PNI-only writer.
// A number-only contact has no protocol identity or trust association.
type ImportedContact struct {
	Account, PNI, Number, ContactName, Nickname string
	ProfileName, About, AboutEmoji              string
	ProfileKey                                  []byte
	NeedsPNISignature, Sharing                  bool
}

// SeedUnscopedContact preserves representable contact data when no ACI exists.
// Typed PNI rows have already been created by the recipient store.
func (s *Store) SeedUnscopedContact(ctx context.Context, rec ImportedContact) error {
	_, inTxn := s.db.Execable(ctx).(dbutil.Transaction)
	if !inTxn || !canonicalImportID(rec.Account) {
		return errImportIdentity
	}

	if rec.PNI == "" {
		if rec.Number == "" {
			return errImportIdentity
		}

		_, err := s.db.Exec(ctx, `INSERT INTO signalmeow_recipients
 (account_id,e164_number,contact_name,nickname,profile_name,profile_key,profile_about,
 profile_about_emoji,needs_pni_signature,whitelisted) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			rec.Account, rec.Number, rec.ContactName, rec.Nickname, rec.ProfileName, rec.ProfileKey, rec.About,
			rec.AboutEmoji, rec.NeedsPNISignature, rec.Sharing)
		if err != nil {
			return fmt.Errorf("seed number contact: %w", err)
		}

		return nil
	}

	result, err := s.db.Exec(ctx, `UPDATE signalmeow_recipients SET nickname=$3,profile_name=$4,
 profile_key=$5,profile_about=$6,profile_about_emoji=$7,needs_pni_signature=$8
 WHERE account_id=$1 AND pni_uuid=$2 AND aci_uuid IS NULL`,
		rec.Account, rec.PNI, rec.Nickname, rec.ProfileName, rec.ProfileKey, rec.About, rec.AboutEmoji, rec.NeedsPNISignature)
	if err != nil {
		return fmt.Errorf("seed PNI contact: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errImportIdentity
	}

	return nil
}
