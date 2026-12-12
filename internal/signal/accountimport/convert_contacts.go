//go:build linux && (cgo || libsignal_go)

package accountimport

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	mstore "github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/types"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

type contactImport struct {
	own        libsignalgo.ProfileKey
	self       bool
	cachedSelf []byte
	guards     []mstore.PrivacyGuard
	storageIDs map[uuid.UUID]bool
}

func (c *conversion) contacts(ctx context.Context, a sourceAccount) error {
	contacts := &contactImport{own: libsignalgo.ProfileKey(decoded(*a.ProfileKey)), storageIDs: make(map[uuid.UUID]bool)}
	if contacts.own.IsEmpty() {
		return importError("own profile key", signal.ErrInvalidAccountImport)
	}

	err := c.source.rows(ctx, sourceRecipientTable, func(row sourceRow) error {
		if !contacts.validCache(row) {
			return signal.ErrInvalidAccountImport
		}

		return c.recipient(ctx, row, contacts)
	})
	if err != nil {
		return conversionError(ctx, "recipient", err)
	}

	if !contacts.self {
		self := &types.Recipient{
			ACI: c.device.ACI, PNI: c.device.PNI, E164: c.device.Number,
			Profile: types.Profile{Key: contacts.own},
		}

		err = c.device.RecipientStore.StoreRecipient(ctx, self)
		if err != nil {
			return conversionError(ctx, "self", err)
		}

		c.counts.Recipients++
	}

	err = c.source.rows(ctx, sourceGroupTable, func(row sourceRow) error {
		if !contacts.validCache(row) {
			return signal.ErrInvalidAccountImport
		}

		return c.group(ctx, row)
	})
	if err != nil {
		return conversionError(ctx, "group", err)
	}

	err = c.settings(ctx, contacts)
	if err != nil {
		return conversionError(ctx, "privacy settings", err)
	}

	return nil
}

func (contacts *contactImport) validCache(row sourceRow) bool {
	if row.null("storage_id") {
		return row.null("storage_record")
	}

	key := uuid.UUID(row.blob("storage_id"))
	if contacts.storageIDs[key] {
		return false
	}

	contacts.storageIDs[key] = true

	return true
}

func sourceContact(row sourceRow) *types.Recipient {
	sharing := row.integer("profile_sharing") == 1

	nick := strings.TrimSpace(row.text("nick_name_given_name") + " " + row.text("nick_name_family_name"))
	if nick == "" {
		nick = row.text("nick_name")
	}

	rec := &types.Recipient{
		ACI: row.ids[sourceACIColumn].id, PNI: row.ids[sourcePNIColumn].id,
		E164: row.text("number"), ContactName: strings.TrimSpace(row.text("given_name") + " " + row.text("family_name")),
		Nickname: nick, Blocked: row.integer("blocked") == 1, Whitelisted: &sharing,
		NeedsPNISignature: row.integer("needs_pni_signature") == 1,
		Profile: types.Profile{
			Name:  strings.TrimSpace(row.text("profile_given_name") + " " + row.text("profile_family_name")),
			About: row.text("profile_about"), AboutEmoji: row.text("profile_about_emoji"),
		},
	}
	copy(rec.Profile.Key[:], row.blob("profile_key"))

	return rec
}

func (c *conversion) recipient(ctx context.Context, row sourceRow, contacts *contactImport) error {
	rec := sourceContact(row)
	if !row.null("profile_key") && rec.Profile.Key.IsEmpty() {
		return signal.ErrInvalidAccountImport
	}

	err := c.bindRecipient(row, contacts, rec)
	if err != nil {
		return err
	}

	if rec.ACI == uuid.Nil && rec.PNI == uuid.Nil && rec.E164 == "" {
		return nil
	}

	err = c.storeContact(ctx, rec)
	if err != nil {
		return err
	}

	c.counts.Recipients++
	contacts.protect(rec, c.source.manifestVersion)

	if rec.ACI != uuid.Nil {
		timer := store.ChatTimerRecord{
			ACI: rec.ACI.String(), Seconds: uint32(row.integer("expiration_time")),
			Version: uint32(row.integer("expiration_time_version")),
		}
		c.counts.ChatTimers++

		return protocolWrite(c.target.MergeChatTimers(ctx, []store.ChatTimerRecord{timer}))
	}

	return nil
}

func validCachedContact(row sourceRow, rec *types.Recipient) bool {
	if row.null("storage_record") {
		return true
	}

	cached := &signalpb.ContactRecord{}

	err := proto.Unmarshal(row.blob("storage_record"), cached)
	if err != nil {
		return false
	}

	return cachedID(rec.ACI, cached.GetAci(), cached.GetAciBinary()) &&
		cachedID(rec.PNI, cached.GetPni(), cached.GetPniBinary())
}

func cachedID(local uuid.UUID, text string, raw []byte) bool {
	if text == "" && len(raw) == 0 {
		return local == uuid.Nil
	}

	if text != "" && !strings.EqualFold(text, local.String()) {
		return false
	}

	return len(raw) == 0 || bytes.Equal(raw, local[:])
}

func (c *conversion) storeContact(ctx context.Context, rec *types.Recipient) error {
	if rec.ACI != uuid.Nil || rec.PNI != uuid.Nil {
		err := c.device.RecipientStore.StoreRecipient(ctx, rec)
		if err != nil {
			return signal.ErrInvalidAccountImport
		}
	}

	if rec.ACI != uuid.Nil {
		return nil
	}

	extra := store.ImportedContact{
		Account: c.device.ACI.String(), Number: rec.E164, ContactName: rec.ContactName,
		Nickname: rec.Nickname, ProfileName: rec.Profile.Name, About: rec.Profile.About, AboutEmoji: rec.Profile.AboutEmoji,
		ProfileKey: rec.Profile.Key.Slice(), NeedsPNISignature: rec.NeedsPNISignature, Sharing: *rec.Whitelisted,
	}
	if rec.PNI != uuid.Nil {
		extra.PNI = rec.PNI.String()
	}

	return protocolWrite(c.target.SeedUnscopedContact(ctx, extra))
}

func (contacts *contactImport) protect(rec *types.Recipient, version uint64) {
	for kind, entity := range map[mstore.PrivacyEntityKind]uuid.UUID{
		mstore.PrivacyEntityACI: rec.ACI, mstore.PrivacyEntityPNI: rec.PNI,
	} {
		if entity == uuid.Nil {
			continue
		}

		for field, value := range map[mstore.PrivacyField]bool{
			mstore.PrivacyFieldBlocked: rec.Blocked, mstore.PrivacyFieldWhitelisted: *rec.Whitelisted,
		} {
			contacts.guards = append(contacts.guards, mstore.PrivacyGuard{
				Kind: kind, ID: entity, Field: field,
				LocalPresent: true, Protected: true, Value: mstore.PrivacyBool(value), ArmedVersion: version,
			})
		}
	}
}

func (c *conversion) group(ctx context.Context, row sourceRow) error {
	master := libsignalgo.GroupMasterKey(row.blob("master_key"))

	group, err := master.GroupIdentifier()
	if err != nil || !bytes.Equal(group[:], row.blob("group_id")) {
		return signal.ErrInvalidAccountImport
	}

	if !row.null("storage_record") {
		cached := &signalpb.GroupV2Record{}

		err = proto.Unmarshal(row.blob("storage_record"), cached)
		if err != nil || !bytes.Equal(cached.GetMasterKey(), master[:]) {
			return signal.ErrInvalidAccountImport
		}
	}

	key := types.SerializedGroupMasterKey(base64.StdEncoding.EncodeToString(master[:]))
	c.counts.Groups++

	return protocolWrite(c.device.GroupStore.StoreMasterKey(ctx, types.BytesToGroupIdentifier(group), key))
}

func (c *conversion) bindRecipient(row sourceRow, contacts *contactImport, rec *types.Recipient) error {
	if rec.ACI == c.device.ACI || rec.PNI == c.device.PNI || rec.E164 == c.device.Number {
		if contacts.self || !row.null("profile_key") && rec.Profile.Key != contacts.own {
			return signal.ErrInvalidAccountImport
		}

		contacts.self = true
		contacts.cachedSelf = row.blob("storage_record")
		rec.ACI, rec.PNI, rec.E164, rec.Profile.Key = c.device.ACI, c.device.PNI, c.device.Number, contacts.own
	} else if !validCachedContact(row, rec) {
		return signal.ErrInvalidAccountImport
	}

	return nil
}
