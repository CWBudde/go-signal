# go-signal — Open work

Start with [Phase 11.1](#111-link-account-and-core-messaging). Use a
[disposable account](docs/dev.md#test-account-setup), a consenting peer and dedicated test
groups. Run phone checks on both cgo and pure Go. Record results for each backend, restore
test state and remove temporary devices. Keep an item open until all its checks pass.

## 11.1 Link, account and core messaging

Follow the [integration tests](docs/dev.md#integration-tests) and
[phone checklist](docs/dev.md#core-messaging-live-check). Cover automatable cases in
`just test-integration`.

### First session

- [ ] **Remote unlink** — Remove a temporary device on the phone. Verify that `receive`
      exits with code 3 and a cleanup hint. Run `TestIntegrationRemoteUnlink` and
      `TestIntegrationReceiveUnlinked` against the same directory for each backend.
- [ ] **Initial sync** — Run `TestIntegrationLink` with a known peer and group. Confirm
      that both appear in the local store after linking.
- [ ] **Network recovery** — Interrupt connectivity during `receive --follow`. Send two
      messages while offline. Verify automatic reconnection, delivery exactly once and
      no redelivery on the next `receive`.

### Messages and contacts

- [ ] Check attachments, quotes and mentions on the phone. Compare received images byte
      for byte and target replies and reactions with timestamps from plain `receive`.
- [ ] Check text, media and quote edits on the peer’s phone.
- [ ] Verify reactions and remote deletes in direct and group chats.
- [ ] Verify that the phone applies `contacts block` and `unblock` without losing other blocks.
- [ ] Run `groups list`, `show` and `leave` on phone-created groups. Leave a disposable group last.
- [ ] Trigger an identity change. Verify reporting and refusal to send until trusted.

## Phase 12 — Messaging and linking

Check each case on the phone and confirm unit tests, golden files and documentation cover it.

- [ ] [Refresh an expired linking QR code](docs/dev.md#link-qr-refresh-live-check).
- [ ] [Disappearing messages](docs/dev.md#disappearing-messages-live-check).
- [ ] [Mentions and quotes](docs/dev.md#mention-and-quote-live-check).
- [ ] [Text styles](docs/dev.md#text-style-live-check).
- [ ] [Viewed receipts](docs/dev.md#viewed-receipt-live-check).
- [ ] [Read-receipt settings](docs/dev.md#read-receipt-setting-live-check).

## Phase 15 — Identity verification

- [ ] Verify [trust changes in both directions](docs/maintenance.md#outgoing-identity-verification)
      between the CLI and the linked phone. Check [storage reconciliation](docs/maintenance.md#contact-storage-identity-reconciliation)
      and confirm that ACI verification leaves PNI trust unchanged.

## 11.2 Groups and profile

Observe each change on the peer’s phone. Use separate groups for destructive cases.

- [ ] Create a group through the public API and confirm a pending invitation and acceptance.
- [ ] Add members, invite pending members, approve requests and check permission failures.
- [ ] [Settings](docs/dev.md#group-settings-live-check) — Combined edits, omitted and cleared
      fields, no-ops, permissions and peer updates.
- [ ] [Avatars](docs/dev.md#group-avatar-live-check) — PNG/JPEG rendering, combined edits,
      repeated sets and clearing.
- [ ] [Roles](docs/dev.md#group-role-live-check) — Duplicates, no-ops, permissions,
      self-demotion and last-admin refusal.
- [ ] [Invite links](docs/dev.md#group-link-live-check) — Enable, disable, re-enable, require
      approval, reset and reject old links.
- [ ] [Joining](docs/dev.md#group-join-live-check) — Open and approval links, repeats and
      refusals for disabled links, reset links and banned users.
- [ ] [Invitations](docs/dev.md#group-invitation-live-check) — Accept ACI and PNI invitations,
      check no-ops and reject revoked or foreign invitations.
- [ ] [Cancel join requests](docs/dev.md#group-join-request-cancellation-live-check) and
      check repeats, approval races and admin visibility.
- [ ] Remove members, revoke invitations and reject join requests.
- [ ] [Bans](docs/dev.md#group-ban-live-check) — Removal, invitation revocation, request
      rejection, denied link joining and unbanning.
- [ ] [Profile updates](docs/dev.md#own-profile-live-check) — Edit, omit and clear text.
      Check no-ops, preserve avatar, payment, privacy and badges, refresh the phone and restore.

## Phase 13 — PNI invitations

- [ ] [Recognize pending membership](docs/dev.md#pni-self-membership-live-check) and accept from the CLI.
- [ ] [Decline an invitation](docs/dev.md#pni-invitation-decline-live-check).
- [ ] [Revoke an invitation](docs/dev.md#pni-invitation-revocation-live-check).

## 11.3 Stickers, polls and pins

- [ ] [Stickers](docs/dev.md#sticker-live-check) — Check images, emoji, animation, device
      sync and received downloads.
- [ ] [Polls](docs/dev.md#poll-live-check) — Check rendering, voting, withdrawal, closure and device sync.
- [ ] [Pins](docs/dev.md#pin-live-check) — Check rendering, expiry, permissions, target deletion and device sync.

## Phase 14 — Stories, stickers and polls

- [ ] [Receive a phone story](docs/dev.md#story-reception-live-check) in `receive`.
- [ ] [Send a private story](docs/dev.md#private-story-sending-live-check) and verify it on the phone.
- [ ] [Send a group story](docs/dev.md#group-story-sending-live-check) and verify it on the phone.
- [ ] Verify [sticker extras](docs/dev.md#sticker-extras-live-check).
- [ ] Check [direct-chat polls](docs/dev.md#poll-live-check).
- [ ] Check automatic vote counters during the same poll session.
- [ ] Check that the local poll state survives a restart.
- [ ] Verify poll behavior through MCP and the daemon.
- [ ] Confirm facade, command and output tests, documentation and live evidence for each case.

## 11.4 MCP and distribution

Verify that a new user can install from each channel and follow the [MCP guide](docs/mcp.md).

- [ ] Run `claude mcp add` over stdio and `--transport http` with a linked account.
      Verify `--confirm` in Claude Code’s elicitation UI.
- [ ] Check `mcp doctor` and the `doctor` tool against locked, unlinked and offline setups.
- [ ] Run the Darwin amd64 and arm64 release binaries on macOS and link a disposable account.
- [ ] Create `cwbudde/homebrew-tap` and the AUR package. Configure `HOMEBREW_TAP_TOKEN` and
      `AUR_SSH_KEY`, verify both [release jobs](docs/dev.md#releases) publish, then restore README listings.

## Phase 16 — Import a signal-cli account

- [ ] Follow the [import guide](docs/account-import-guide.md) with a dedicated account.
      Confirm live send and receive without re-linking.

## Phase 17 — Primary registration (on demand)

- [ ] With explicit live approval, a fresh dedicated number and a consenting recipient,
      follow [task 11](docs/superpowers/plans/2026-12-12-primary-registration.md).
      [Register once](docs/registration.md), reopen in a separate process, confirm one test
      message with the recipient and check the same account from the other backend.
      Stop if the registration outcome is uncertain.
