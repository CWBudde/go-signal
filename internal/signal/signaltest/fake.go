// Package signaltest provides an in-memory signal.Client for tests. It needs no cgo.
package signaltest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
)

// LinkURI is the URI the fake passes to Link's onURI callback.
const LinkURI = "sgnl://linkdevice?uuid=fake&pub_key=fake"

// Fake is shared state behind the clients its Factory opens, so that e.g. a `link` followed by a
// `receive` in the same test see the same accounts. Like the real account lock, only one open
// client at a time can be connected per account (ErrAccountInUse). Set the exported fields before use.
//
// A remote unlink is simulated like the real client sees it: a signal.StateLoggedOut Connection
// in Incoming, or DevicesErr wrapping signal.ErrDeviceUnlinked, marks the account as unlinked in
// Linked (UnlinkedAt) and reports signal.UnlinkedError. Connect and Devices then fail with it
// right away, and Unlink skips the server as with LocalOnly.
type Fake struct {
	// Linked are the stored accounts, selected like the real client does (signal.SelectAccount).
	// Link adds LinkAs, replacing an entry with the same ACI.
	Linked []signal.Account
	// LinkAs is the account Link creates.
	LinkAs signal.Account
	// Incoming is delivered on Events after Connect, in order. Like the real client, Events is
	// unbuffered, so an event counts as delivered (Delivered) once the consumer has taken it.
	// A StateLoggedOut Connection marks the account as unlinked; its Err becomes UnlinkedError.
	// After Connect with signal.SendOnly nothing is delivered (the events stay "on the server"),
	// but a StateLoggedOut or StateFailed Connection makes Send fail with its error.
	Incoming []signal.Event
	// Devices is what Devices returns for any account.
	Devices []signal.Device
	// Directory are the users on Signal: Resolve finds them by Number or Username (with ACI set).
	// Like the real client, looking up a number needs Connect.
	Directory []signal.Recipient
	// Groups are the groups Send knows, by base64 group ID, with their members; our own ACI
	// among them is skipped like the real client does. Other groups fail with
	// signal.ErrUnknownGroup.
	Groups map[string][]signal.Recipient
	// SendFailures makes sending to the recipients (or group members) with these ACIs fail.
	SendFailures map[string]error
	// InUse simulates another process holding the account lock: Connect and Unlink fail.
	InUse bool
	// Stickers contains verified pack items, keyed by "<hex pack ID>:<decimal sticker ID>".
	Stickers map[string]signal.StickerData
	// StickerPackFixtures are complete downloadable packs, keyed by pack ID.
	StickerPackFixtures   map[string]signal.StickerPack
	InstallStickerPackErr error
	installedStickerPacks map[string][]signal.StickerPack
	// FetchStickerErr fails a valid fetch before returning fixture data.
	FetchStickerErr error
	fetchedStickers []signal.StickerReference
	// Attachments is the CDN for Download: content by RemoteAttachment.CDNKey. Other
	// attachments fail with signal.ErrAttachmentNotFound.
	Attachments map[string][]byte
	// DownloadErrs makes downloading the attachments with these CDN keys fail.
	DownloadErrs map[string]error

	// Identities are the stored identity keys of other users (Identities, SafetyNumber,
	// TrustIdentity; see SafetyNumberOf). Sending to a user whose key is signal.TrustUntrusted
	// fails with signal.UntrustedError. An *signal.IdentityChanged in Incoming changes the user's
	// key to its NewFingerprint and makes it untrusted when Connect runs, also with SendOnly, as
	// the real client does when it decrypts the message that carries the new key.
	Identities []signal.Identity
	// IdentitiesErr makes Identities, SafetyNumber and TrustIdentity fail.
	IdentitiesErr error

	// OpenErr, LinkErr, ConnectErr, UploadErr, SendErr and DevicesErr make the respective call
	// fail.
	OpenErr    error
	LinkErr    error
	ConnectErr error
	UploadErr  error
	SendErr    error
	// StorySyncErr rejects only the own-device story transcript after peer submissions.
	StorySyncErr error
	// StoryAudienceSnapshots holds complete audiences by selected account ACI.
	StoryAudienceSnapshots map[string]signal.StoryAudiences
	StoryAudiencesErr      error
	DevicesErr             error
	// UnlinkErr makes removing the device on the server fail; Unlink with LocalOnly ignores it.
	UnlinkErr error
	// ReceiptErr makes SendReceipt fail.
	ReceiptErr error
	// SyncResult and SyncErr are what Sync returns once connected, e.g. a partial result with an
	// error wrapping signal.ErrSyncIncomplete.
	SyncResult signal.SyncResult
	SyncErr    error
	// Contacts are the users in the store, for Contacts and Contact (our own account among them
	// is left out of Contacts, like the real client does). SetBlocked sets their Blocked flag
	// and adds the users it doesn't know.
	Contacts []signal.Contact
	// ContactsErr makes Contacts and Contact fail; SetBlockedErr makes SetBlocked fail.
	ContactsErr   error
	SetBlockedErr error
	// Profiles are own server profiles by account ACI; missing entries fail with ErrInvalidProfile.
	Profiles map[string]signal.Profile
	// OwnProfileErr makes profile reads (including update preflight) fail.
	OwnProfileErr error
	// UpdateProfileErr makes a changed update fail before acceptance, without changing state.
	UpdateProfileErr error
	// ProfileFollowUpErr fails a follow-up after acceptance. The result stays verified unless
	// ProfileVerificationFails is set, in which case only its ACI is returned.
	ProfileFollowUpErr error
	// ProfileVerificationFails simulates accepted writes whose raw read cannot be verified.
	// Without ProfileFollowUpErr, the error is ErrProfileVerification.
	ProfileVerificationFails bool
	// ResolveHangs makes Resolve wait until its context ends, like a lookup that stalls.
	ResolveHangs bool

	// GroupInfo are the groups on the server with their full state, by ID: Groups lists them,
	// and Group and LeaveGroup find them by ID (or master key, see GroupKeys). Membership and
	// Role are filled in for the connected account like the real client does. Send knows their
	// members too, unless Groups has an entry for the same ID.
	GroupInfo map[string]signal.Group
	// GroupTitleCache is the title cache that GroupTitles returns, by group ID. Like the real
	// client, Groups, Group and LeaveGroup record the groups they fetch in it (a fetch without a
	// title keeps the cached one); seed it for groups fetched in an earlier run.
	GroupTitleCache map[string]signal.CachedGroup
	// GroupTitlesErr makes GroupTitles fail.
	GroupTitlesErr error
	// GroupKeys maps base64 master keys to group IDs, as deriving the ID from a master key does.
	GroupKeys map[string]string
	// GroupErrs makes fetching these groups (by ID) fail. Groups lists a group failing with
	// signal.ErrNotAMember or signal.ErrUnknownGroup with Err set (also IDs missing from
	// GroupInfo); other errors fail the whole list.
	GroupErrs map[string]error
	// LeaveErr makes LeaveGroup fail after its checks.
	LeaveErr error
	// RenameErr makes RenameGroup fail after validation, before changing the group.
	RenameErr error
	// UpdateGroupErr makes a settings mutation fail before changing the group.
	UpdateGroupErr error
	// GroupAvatarUploadErr fails an avatar upload before applying the group update.
	GroupAvatarUploadErr error
	// GroupAvatarData contains accepted avatar bytes by group ID; stored bytes are cloned.
	GroupAvatarData map[string][]byte
	// GroupUpdateFollowUpErr fails verification after the settings were accepted.
	GroupUpdateFollowUpErr error
	// SetGroupMemberRoleErr rejects a validated role mutation before changing the group.
	SetGroupMemberRoleErr error
	// GroupLinkStates and GroupLinkPasswords hold separate invite-link server fixtures.
	// Passwords are standard base64 of sixteen bytes; missing state means disabled.
	GroupLinkStates      map[string]signal.GroupLinkState
	GroupLinkPasswords   map[string]string
	GroupLinkErr         error
	UpdateGroupLinkErr   error
	GroupLinkFollowUpErr error
	// GroupJoinServer holds independent server state keyed by standard-base64 master key.
	GroupJoinServer map[string]signal.Group
	// GroupJoinKnownKeys holds retained master keys per account ACI, mapping key to ID.
	GroupJoinKnownKeys map[string]map[string]string
	// GroupJoinTitleCache holds title/left metadata for join fixtures by account ACI then group ID.
	// The global GroupTitleCache is ignored for IDs belonging to GroupJoinServer.
	GroupJoinTitleCache map[string]map[string]signal.CachedGroup
	// JoinGroupErr rejects submission; ErrGroupUpdateUncertain models an uncertain write.
	JoinGroupErr error
	// GroupJoinFollowUpErr fails verification after acceptance.
	GroupJoinFollowUpErr error
	// AcceptGroupInvitationErr rejects acceptance before server mutation.
	AcceptGroupInvitationErr error
	// GroupAcceptFollowUpErr fails fresh verification after committed acceptance.
	GroupAcceptFollowUpErr error
	// CancelGroupJoinRequestErr rejects or makes a cancellation uncertain before mutation.
	CancelGroupJoinRequestErr error
	// GroupCancelRequestVerificationErr fails signed verification after committed HTTP acceptance.
	GroupCancelRequestVerificationErr error
	// SetGroupBannedErr rejects a validated ban change before mutation.
	SetGroupBannedErr error
	// GroupBanFollowUpErr fails the fetch after a committed ban change.
	GroupBanFollowUpErr error
	// GroupBanTime fixes the timestamp for new bans; zero uses time.Now.
	GroupBanTime time.Time
	// GroupRoleFollowUpErr fails verification after a role change was accepted.
	GroupRoleFollowUpErr error
	// RemoveGroupMembersErr makes removal fail after validation, before changing the group.
	RemoveGroupMembersErr error
	// AddGroupMembersErr makes addition fail before changing the group.
	AddGroupMembersErr error
	// GroupInvitees identifies additions whose profile credentials are unavailable.
	GroupInvitees map[string]bool
	// GroupInviteTime is the time of new invitations; zero means now.
	GroupInviteTime time.Time
	// CreateGroupErr makes CreateGroup fail before creating a group.
	CreateGroupErr error
	// LeaveTime is what LeaveGroup records as Group.LeftAt; zero means now.
	LeaveTime time.Time

	// PollProjectionErr injects durable poll persistence/read failure.
	PollProjectionErr error

	// InboxErr makes the inbox methods fail. The inbox itself is kept in memory (see Inbox).
	InboxErr error
	// PollCounterErr makes counter persistence fail before submission or event delivery.
	PollCounterErr error

	mu             sync.Mutex
	opened         []signal.Options
	sent           []signal.SendRequest
	uploaded       []signal.OutgoingAttachment
	connects       []string
	unlinks        []UnlinkCall
	receipts       []ReceiptCall
	syncs          []string
	delivered      int
	nextTS         uint64
	clients        []*client
	blocks         []BlockCall
	profileUpdates []ProfileUpdateCall
	leaves         []LeaveCall
	left           map[string]time.Time // groups left with LeaveGroup, by ID
	pollCounters   map[pollCounterKey]uint32
	pollEvidence   map[pollCounterKey]pollEvidence
	inbox          []signal.InboxEntry
	inboxID        int64
}

// Factory is a signal.Factory that opens clients on f.
func (f *Fake) Factory(_ context.Context, opts signal.Options) (signal.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.opened = append(f.opened, opts)

	if f.OpenErr != nil {
		return nil, f.OpenErr
	}

	cli := &client{
		fake: f, opts: opts, events: make(chan signal.Event), live: make(chan signal.Event), done: make(chan struct{}),
	}
	f.clients = append(f.clients, cli)

	return cli, nil
}

// Opened returns the options of every Factory call.
func (f *Fake) Opened() []signal.Options {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]signal.Options(nil), f.opened...)
}

// Sent returns every successful SendRequest.
func (f *Fake) Sent() []signal.SendRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := slices.Clone(f.sent)
	for i := range out {
		out[i] = clonePollRequest(out[i])

		out[i] = cloneStoryRequest(out[i])
		if out[i].Sticker != nil {
			sticker := *out[i].Sticker
			sticker.Reference.PackKey = slices.Clone(sticker.Reference.PackKey)
			out[i].Sticker = &sticker
		}
	}

	return out
}

// Uploaded returns the attachments of all successful Upload calls, in order.
func (f *Fake) Uploaded() []signal.OutgoingAttachment {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := slices.Clone(f.uploaded)
	for i := range out {
		out[i].Data = slices.Clone(out[i].Data)
	}

	return out
}

// Connects returns the ACI of the account each successful Connect used.
func (f *Fake) Connects() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.connects...)
}

// Delivered returns the number of Incoming events the consumers have taken from Events.
func (f *Fake) Delivered() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.delivered
}

// ReceiptCall records a successful SendReceipt.
type ReceiptCall struct {
	Sender     signal.Recipient
	Type       signal.ReceiptType
	Timestamps []uint64
}

// Receipts returns every successful SendReceipt, in order.
func (f *Fake) Receipts() []ReceiptCall {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]ReceiptCall(nil), f.receipts...)
}

// Syncs returns the ACI of the account each Sync that got past the connection checks used.
func (f *Fake) Syncs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.syncs...)
}

// UnlinkCall records a successful Unlink.
type UnlinkCall struct {
	ACI       string
	LocalOnly bool
}

// Unlinks returns every successful Unlink.
func (f *Fake) Unlinks() []UnlinkCall {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]UnlinkCall(nil), f.unlinks...)
}

// AllClosed reports whether every opened client has been closed.
func (f *Fake) AllClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, cli := range f.clients {
		if !cli.closed {
			return false
		}
	}

	return true
}

// account mirrors the real client's selection; the caller holds f.mu.
func (f *Fake) account(opts signal.Options) (signal.Account, error) {
	acc, err := signal.SelectAccount(f.Linked, opts.Account)
	if err != nil {
		return signal.Account{}, fmt.Errorf("fake: %w", err)
	}

	return acc, nil
}

// markUnlinked mirrors the real client recording a logout in accounts.json and returns the
// error it reports; the caller holds f.mu.
func (f *Fake) markUnlinked(acc signal.Account) error {
	for i := range f.Linked {
		if f.Linked[i].ACI == acc.ACI && !f.Linked[i].Unlinked() {
			f.Linked[i].UnlinkedAt = time.Now().UTC().Truncate(time.Second)
		}
	}

	return unlinkedError(acc)
}

// unlinkedError is the error the real client reports for an unlinked acc.
func unlinkedError(acc signal.Account) error {
	return fmt.Errorf("%w (fake)", signal.UnlinkedError(acc))
}

// checkInUse mirrors the account lock; the caller holds f.mu.
func (f *Fake) checkInUse(aci string) error {
	if f.InUse {
		return fmt.Errorf("%w (fake)", signal.ErrAccountInUse)
	}

	for _, other := range f.clients {
		if other.connected == aci && !other.closed {
			return fmt.Errorf("%w (fake)", signal.ErrAccountInUse)
		}
	}

	return nil
}

type client struct {
	fake      *Fake
	opts      signal.Options
	events    chan signal.Event
	live      chan signal.Event // Push hands events to the feeder
	done      chan struct{}     // closed by Close; stops the feeder
	fed       chan struct{}     // closed when the feeder started by Connect exits
	connected string            // ACI of the connected account
	lost      error             // connection lost for good, in send-only mode
	uploads   []string          // IDs of the attachments Upload returned
	closed    bool
}

func (c *client) Link(_ context.Context, _ string, onURI func(string)) (signal.Account, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	if c.fake.LinkErr != nil {
		return signal.Account{}, c.fake.LinkErr
	}

	onURI(LinkURI)

	acc := c.fake.LinkAs
	c.fake.Linked = slices.DeleteFunc(c.fake.Linked, func(old signal.Account) bool { return old.ACI == acc.ACI })
	c.fake.Linked = append(c.fake.Linked, acc)
	// Like the real client, stay on the new account.
	c.opts.Account = acc.ACI

	return acc, nil
}

func (c *client) Account(context.Context) (signal.Account, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	return c.fake.account(c.opts)
}

func (c *client) CheckLock(context.Context) error {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	if c.connected != "" && !c.closed {
		return nil
	}

	acc, err := c.fake.account(c.opts)
	if err != nil {
		return err
	}

	return c.fake.checkInUse(acc.ACI)
}

func (c *client) Connect(_ context.Context, opts ...signal.ConnectOption) error {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	if c.connected != "" {
		return signal.ErrAlreadyConnected
	}

	acc, err := c.fake.account(c.opts)
	if err != nil {
		return err
	}

	if acc.Unlinked() {
		return unlinkedError(acc)
	}

	if c.fake.ConnectErr != nil {
		return c.fake.ConnectErr
	}

	err = c.fake.checkInUse(acc.ACI)
	if err != nil {
		return err
	}

	c.connected = acc.ACI
	c.fake.connects = append(c.fake.connects, acc.ACI)

	incoming := c.fake.connectEvents(acc)

	if signal.NewConnectOptions(opts...).SendOnly {
		c.lost = lostError(incoming)

		return nil
	}

	c.fed = make(chan struct{})
	go c.feed(incoming)

	return nil
}

// connectEvents returns Incoming for acc, which connects: a logout marks acc as unlinked, and an
// identity change changes the stored key. The caller holds f.mu.
func (f *Fake) connectEvents(acc signal.Account) []signal.Event {
	incoming := make([]signal.Event, 0, len(f.Incoming))
	for _, evt := range f.Incoming {
		if conn, ok := evt.(*signal.Connection); ok && conn.State == signal.StateLoggedOut {
			evt = &signal.Connection{State: signal.StateLoggedOut, Err: f.markUnlinked(acc)}
		}

		if changed, ok := evt.(*signal.IdentityChanged); ok {
			f.changeIdentity(changed)
		}

		incoming = append(incoming, evt)
	}

	return incoming
}

func (c *client) Events() <-chan signal.Event {
	return c.events
}

func (c *client) Download(_ context.Context, att signal.Attachment) ([]byte, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	key := att.Remote.CDNKey

	err := c.fake.DownloadErrs[key]
	if err != nil {
		return nil, err
	}

	data, ok := c.fake.Attachments[key]
	if !ok || key == "" {
		return nil, fmt.Errorf("%w (fake)", signal.ErrAttachmentNotFound)
	}

	return slices.Clone(data), nil
}

func (c *client) Resolve(ctx context.Context, recipients []signal.Recipient) ([]signal.Recipient, error) {
	c.fake.mu.Lock()
	hangs := c.fake.ResolveHangs
	c.fake.mu.Unlock()

	if hangs {
		<-ctx.Done()

		return nil, fmt.Errorf("resolve: %w", ctx.Err())
	}

	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	if c.closed {
		return nil, signal.ErrClosed
	}

	out := slices.Clone(recipients)

	var errs []error

	for i, rcpt := range out {
		if rcpt.ACI != "" {
			continue
		}

		known, err := c.lookup(rcpt)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w (fake)", rcpt, err))

			continue
		}

		out[i] = known
	}

	err := errors.Join(errs...)
	if err != nil {
		return nil, err
	}

	return out, nil
}

func (c *client) Upload(
	_ context.Context, attachments []signal.OutgoingAttachment,
) ([]signal.UploadedAttachment, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	switch {
	case c.closed:
		return nil, signal.ErrClosed
	case c.connected == "":
		return nil, signal.ErrNotConnected
	case c.lost != nil:
		return nil, fmt.Errorf("upload: %w", c.lost)
	case c.fake.UploadErr != nil:
		return nil, c.fake.UploadErr
	}

	out := make([]signal.UploadedAttachment, 0, len(attachments))

	for _, att := range attachments {
		id := fmt.Sprintf("upload-%d", len(c.fake.uploaded)+1)
		att.Data = slices.Clone(att.Data)
		c.fake.uploaded = append(c.fake.uploaded, att)
		c.uploads = append(c.uploads, id)
		out = append(out, signal.UploadedAttachment{
			ID:          id,
			ContentType: att.ContentType,
			Filename:    att.Filename,
			Size:        uint32(len(att.Data)), //nolint:gosec // test data
		})
	}

	return out, nil
}

func (c *client) Send(_ context.Context, req signal.SendRequest) (signal.SendResult, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	err := c.checkSend(req)
	if err != nil {
		return signal.SendResult{}, err
	}

	recipients, err := c.sendTo(req)
	if err != nil {
		return signal.SendResult{}, err
	}

	if req.Sticker != nil {
		copySticker := *req.Sticker
		copySticker.Reference.PackKey = slices.Clone(req.Sticker.Reference.PackKey)
		req.Sticker = &copySticker
	}

	c.fake.sent = append(c.fake.sent, cloneStoryRequest(clonePollRequest(req)))

	res := signal.SendResult{Timestamp: req.Timestamp}
	if req.Story != nil {
		res.SyncErr = c.fake.StorySyncErr
	}

	if res.Timestamp == 0 {
		c.fake.nextTS++
		res.Timestamp = c.fake.nextTS
	}

	for _, rcpt := range recipients {
		result := signal.RecipientResult{Recipient: rcpt, Err: c.fake.SendFailures[rcpt.ACI]}
		if result.Err == nil && c.fake.untrusted(rcpt.ACI) {
			result.Err = signal.UntrustedError(rcpt)
		}

		// Sealed sender, except for the sync transcript of a note-to-self.
		result.Unidentified = result.Err == nil && rcpt.ACI != c.connected
		res.Results = append(res.Results, result)
	}

	return res, nil
}

func (c *client) SendReceipt(
	_ context.Context, sender signal.Recipient, typ signal.ReceiptType, timestamps []uint64,
) error {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	switch {
	case c.closed:
		return signal.ErrClosed
	case c.connected == "":
		return signal.ErrNotConnected
	case typ < signal.ReceiptDelivery || typ > signal.ReceiptViewed || len(timestamps) == 0:
		return fmt.Errorf("%w (fake)", signal.ErrInvalidReceipt)
	case sender.ACI == "":
		return fmt.Errorf("%s: %w (fake)", sender, signal.ErrUnresolvable)
	case c.lost != nil:
		return fmt.Errorf("receipt: %w", c.lost)
	case c.fake.ReceiptErr != nil:
		return c.fake.ReceiptErr
	}

	c.fake.receipts = append(c.fake.receipts, ReceiptCall{
		Sender: sender, Type: typ, Timestamps: slices.Clone(timestamps),
	})

	return nil
}

func (c *client) Sync(_ context.Context, opts signal.SyncOptions) (signal.SyncResult, error) {
	c.fake.mu.Lock()

	switch {
	case c.closed:
		c.fake.mu.Unlock()

		return signal.SyncResult{}, signal.ErrClosed
	case c.connected == "":
		c.fake.mu.Unlock()

		return signal.SyncResult{}, signal.ErrNotConnected
	case c.lost != nil:
		c.fake.mu.Unlock()

		return signal.SyncResult{}, fmt.Errorf("sync: %w", c.lost)
	}

	c.fake.syncs = append(c.fake.syncs, c.connected)
	res, err := c.fake.SyncResult, c.fake.SyncErr
	c.fake.mu.Unlock()

	// Outside the lock, in case Progress calls back into the fake. The storage key is always
	// known.
	for _, stage := range []signal.SyncStage{
		signal.SyncRequestingContacts, signal.SyncFetchingStorage, signal.SyncWaitingForContacts, signal.SyncDone,
	} {
		opts.Report(stage)
	}

	return res, err
}

// lostError returns the error of the first event in incoming that ends the connection for good.
func lostError(incoming []signal.Event) error {
	for _, evt := range incoming {
		conn, ok := evt.(*signal.Connection)
		if !ok {
			continue
		}

		switch conn.State {
		case signal.StateLoggedOut, signal.StateFailed:
			if conn.Err != nil {
				return conn.Err
			}

			return signal.ErrConnectionFailed
		case signal.StateConnected, signal.StateDisconnected, signal.StateError:
		}
	}

	return nil
}

func (c *client) Devices(context.Context) ([]signal.Device, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	acc, err := c.fake.account(c.opts)
	if err != nil {
		return nil, err
	}

	if acc.Unlinked() {
		return nil, unlinkedError(acc)
	}

	if errors.Is(c.fake.DevicesErr, signal.ErrDeviceUnlinked) {
		return nil, c.fake.markUnlinked(acc)
	}

	if c.fake.DevicesErr != nil {
		return nil, c.fake.DevicesErr
	}

	return append([]signal.Device(nil), c.fake.Devices...), nil
}

func (c *client) Unlink(_ context.Context, opts signal.UnlinkOptions) (signal.Account, error) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()

	acc, err := c.fake.account(c.opts)
	if err != nil {
		return signal.Account{}, err
	}

	err = c.fake.checkInUse(acc.ACI)
	if err != nil {
		return signal.Account{}, err
	}

	if acc.DeviceID == 1 {
		return signal.Account{}, signal.ErrPrimaryUnlink
	}

	// The server already removed a device marked as unlinked.
	opts.LocalOnly = opts.LocalOnly || acc.Unlinked()

	if !opts.LocalOnly && c.fake.UnlinkErr != nil {
		return signal.Account{}, c.fake.UnlinkErr
	}

	c.fake.Linked = slices.DeleteFunc(c.fake.Linked, func(old signal.Account) bool { return old.ACI == acc.ACI })
	delete(c.fake.installedStickerPacks, acc.ACI)

	for key := range c.fake.pollEvidence {
		if key.account == acc.ACI {
			delete(c.fake.pollEvidence, key)
		}
	}

	c.fake.unlinks = append(c.fake.unlinks, UnlinkCall{ACI: acc.ACI, LocalOnly: opts.LocalOnly})

	return acc, nil
}

func (c *client) Close() error {
	c.fake.mu.Lock()
	if c.closed {
		c.fake.mu.Unlock()

		return nil
	}

	c.closed = true
	fed := c.fed
	c.fake.mu.Unlock()

	close(c.done)

	if fed != nil {
		<-fed
	}

	close(c.events)

	return nil
}

// checkSend fails like the real client for a send it can't make.
func (c *client) checkSend(req signal.SendRequest) error {
	switch {
	case c.closed:
		return signal.ErrClosed
	case c.connected == "":
		return signal.ErrNotConnected
	case (req.GroupID == "") == (len(req.Recipients) == 0):
		return signal.ErrInvalidSendRequest
	case c.lost != nil:
		return fmt.Errorf("send: %w", c.lost)
	case c.fake.SendErr != nil:
		return c.fake.SendErr
	}

	return c.checkContent(req)
}

// checkContent fails like signal.SendRequest.Check, for attachments this client didn't upload
// and for a quote author or mentioned user without ACI.
func (c *client) checkContent(req signal.SendRequest) error {
	err := req.Check()
	if err != nil {
		return fmt.Errorf("%w (fake)", err)
	}

	if req.Story != nil {
		return c.checkStory(req)
	}

	if req.Sticker != nil && !slices.Contains(c.uploads, req.Sticker.Image.ID) {
		return signal.ErrUnknownAttachment
	}

	for _, att := range req.Attachments {
		if !slices.Contains(c.uploads, att.ID) {
			return fmt.Errorf("%w: %s", signal.ErrUnknownAttachment, att.Filename)
		}
	}

	err = checkQuote(req.Quote)
	if err != nil {
		return err
	}

	for _, mention := range req.Mentions {
		if mention.Recipient.ACI == "" {
			return fmt.Errorf("mention: %w", signal.ErrUnresolvable)
		}
	}

	return nil
}

// feed delivers incoming and then the events passed to Push on Events until Close.
func (c *client) feed(incoming []signal.Event) {
	defer close(c.fed)

	for _, evt := range incoming {
		if !c.deliver(evt) {
			return
		}
	}

	for {
		select {
		case evt := <-c.live:
			if !c.deliver(evt) {
				return
			}
		case <-c.done:
			return
		}
	}
}

// deliver hands evt to the consumer of Events; false means that Close came first.
func (c *client) deliver(evt signal.Event) bool {
	c.fake.mu.Lock()

	req, ok := signal.OwnPollVoteCounter(evt, c.connected)
	if ok {
		_, err := c.fake.reservePollVote(c.connected, req)
		if err != nil {
			c.fake.mu.Unlock()
			return false
		}
	}

	err := c.fake.observePoll(c.connected, evt)
	if err != nil {
		c.fake.mu.Unlock()
		return false
	}
	c.fake.mu.Unlock()

	select {
	case c.events <- evt:
		c.fake.mu.Lock()
		c.fake.delivered++
		c.fake.mu.Unlock()

		return true
	case <-c.done:
		return false
	}
}

// sendTo returns the recipients of req: its Recipients, or the members of its group without us
// (like signalmeow); the caller holds c.fake.mu.
func (c *client) sendTo(req signal.SendRequest) ([]signal.Recipient, error) {
	if req.GroupID == "" {
		return req.Recipients, nil
	}

	members, ok := c.fake.Groups[req.GroupID]
	if !ok {
		members, ok = c.fake.groupMembers(req.GroupID)
	}

	if !ok {
		return nil, fmt.Errorf("%w %s (fake)", signal.ErrUnknownGroup, req.GroupID)
	}

	return slices.DeleteFunc(slices.Clone(members), func(m signal.Recipient) bool { return m.ACI == c.connected }), nil
}

// lookup finds rcpt in the Directory; the caller holds c.fake.mu.
func (c *client) lookup(rcpt signal.Recipient) (signal.Recipient, error) {
	var match func(signal.Recipient) bool

	switch {
	case rcpt.Number != "":
		if c.connected == "" {
			return signal.Recipient{}, signal.ErrNotConnected
		}

		match = func(known signal.Recipient) bool { return known.Number == rcpt.Number }
	case rcpt.Username != "":
		match = func(known signal.Recipient) bool { return strings.EqualFold(known.Username, rcpt.Username) }
	default:
		return signal.Recipient{}, signal.ErrUnresolvable
	}

	i := slices.IndexFunc(c.fake.Directory, match)
	if i < 0 {
		return signal.Recipient{}, signal.ErrNotOnSignal
	}

	known := c.fake.Directory[i]
	// Keep what the caller asked for, like the real client does.
	known.Number, known.Username = rcpt.Number, rcpt.Username

	return known, nil
}

func checkQuote(quote *signal.Quote) error {
	if quote == nil {
		return nil
	}

	if quote.Author.ACI == "" {
		return fmt.Errorf("quote: %w", signal.ErrUnresolvable)
	}

	for _, mention := range quote.Mentions {
		if mention.Recipient.ACI == "" {
			return fmt.Errorf("quote mention: %w", signal.ErrUnresolvable)
		}
	}

	return nil
}
