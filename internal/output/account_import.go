package output

import (
	"fmt"
	"strings"

	"github.com/cwbudde/go-signal/internal/signal"
)

type importDoc struct {
	Version       int        `json:"version"`
	AccountImport importJSON `json:"accountImport"`
}

type importJSON struct {
	Account      AccountJSON       `json:"account"`
	Counts       map[string]uint64 `json:"counts"`
	Excluded     []string          `json:"excluded"`
	SourceFormat map[string]int    `json:"sourceFormat"`
}

// AccountImport reports local publication without implying a successful connection.
func (p *Printer) AccountImport(result signal.AccountImportResult) error {
	counts, format, account := result.Counts, result.SourceFormat, result.Account
	if p.format == JSON {
		return p.writeJSON(importDoc{Version: SchemaVersion, AccountImport: importJSON{
			Account: NewAccountJSON(account), Excluded: result.Excluded,
			Counts: map[string]uint64{
				"identities": counts.Identities, "sessions": counts.Sessions, "preKeys": counts.PreKeys,
				"signedPreKeys": counts.SignedPreKeys, "kyberPreKeys": counts.KyberPreKeys,
				"lastResortKyberPreKeys": counts.LastResortKyberPreKeys, "senderKeys": counts.SenderKeys,
				"recipients": counts.Recipients, "groups": counts.Groups, "chatTimers": counts.ChatTimers,
			},
			SourceFormat: map[string]int{
				"registry":    format.Registry,
				"accountJSON": format.AccountJSON, "sqlite": format.SQLite,
			},
		}})
	}

	_, err := fmt.Fprintf(p.w, `Account published locally. Credentials and delivery remain unverified.
Number: %s
ACI: %s
PNI: %s
Device ID: %d
Source: registry %d, account JSON %d, SQLite %d
Identities: %d
Sessions: %d
Prekeys: %d
Signed prekeys: %d
Kyber prekeys: %d (including %d last-resort)
Sender keys: %d
Recipients: %d
Groups: %d
Chat timers: %d
Excluded: %s
`, account.Number, account.ACI, account.PNI, account.DeviceID, format.Registry, format.AccountJSON, format.SQLite,
		counts.Identities, counts.Sessions, counts.PreKeys, counts.SignedPreKeys, counts.KyberPreKeys,
		counts.LastResortKyberPreKeys, counts.SenderKeys, counts.Recipients, counts.Groups, counts.ChatTimers,
		strings.Join(result.Excluded, ", "))
	if err != nil {
		return fmt.Errorf("write import result: %w", err)
	}

	return nil
}
