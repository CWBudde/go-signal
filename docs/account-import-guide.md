# Import a linked signal-cli account

On Linux with procfs available, `account import` converts a stopped snapshot into a new local go-signal account.
**Keep the original client stopped after switching.** The two copies share a device identity,
session state and key counters. Running both or restoring an older copy after use risks
reusing keys and losing messages. Live delivery without relinking remains unverified.

## Prepare a private snapshot

1. Stop signal-cli, its daemon, timers and every scheduled invocation. Stop go-signal
   processes using the destination, especially older versions without import recovery.
2. Copy the complete signal-cli settings directory while stopped. Include `data/accounts.json`,
   the selected JSON file, its companion `.d/account.db` and any `-wal` and `-shm` files.
   Committed data may exist only in the WAL. Never checkpoint or edit the original for import.
3. Protect the copy, destination and temporary storage like account credentials. Use private
   directories (0700), files (0600) and a trusted local filesystem. Allow space for a private
   working copy and the converted database. Keep the destination and temporary area outside
   the source tree, including aliases. Use ordinary files and directories without symlinks.
   The importer checks for changes but cannot prove that the copy was taken consistently.

## Check eligibility

The supported format is signal-cli v0.14.9 with registry 2, account JSON 11 and SQLite 31.
The reader checks the actual schema and records. It requires a registered LIVE linked device
(device ID greater than 1), number, password, ACI and PNI identities, registration IDs and a
usable own profile key. All-zero profile keys are refused, including on recipients. Primary, staging and unregistered accounts are ineligible.

- The pending message cache and both send-log tables must be empty. The retry setting
  `retry-failed-messages` must be explicitly false. Java defaults an absent setting to true,
  even with an empty cache. Let the original client finish pending work before taking a new
  stopped snapshot. Never clear queues, change database rows or discard logs to force import.
- Legacy groups, blocked groups, groups with profile sharing disabled, blocked contacts or
  nondefault direct timers without an ACI, phone sharing set to `CONTACTS` and unsupported
  mute, archive, hidden or story settings can prevent conversion.
- Limits are 4 MiB each for the registry and account JSON, 4 GiB combined for SQLite and
  its sidecars, 1 MiB per protocol blob, one million protocol rows, 100,000 recipients
  and 10,000 groups. Invalid keys, conflicting addresses, inconsistent active keys and
  counter rollover also cause refusal.
- For an older format, upgrade **only a separate copy** with a compatible signal-cli,
  stop it and take a new complete snapshot. Keep a single active writer throughout.
  For a newer format, wait for support. Never relabel versions or downgrade files.

## Import and inspect

Pass the directory **containing** `data/`. For example, with invented paths and number,

```sh
go-signal --data-dir /private/go-signal account import \
  --source-dir /private/stopped-snapshot --source-account +12025550111
go-signal --data-dir /private/go-signal --account +12025550111 account show
```

Omit `--source-account` only with one eligible registry entry. Otherwise specify a unique
E.164 number or ACI. A failed selection never falls back to another account. Remove global
`--account`, `GOSIGNAL_ACCOUNT` and the config file's `account` setting for import, even
if empty. The global selector works for subsequent inspection. Use `-o json` for the
[versioned result](json.md).

Success confirms **local publication only**. The command reports identifiers, record counts,
formats and exclusions. It never authenticates, sends, receives or starts sync. A device
may already have been unlinked. Its name, link time and last completed sync can be unknown.

## What carries over

The converter retains credentials, both local identities, trust, sessions and their archived
state, prekeys, incoming sender keys, supported contacts, direct timers, group master keys
and supported privacy settings. The recipient count includes the local profile. Number-only
contacts carry representable fields without an invented identity. A group send needs fresh
outbound keys and a new distribution ID. Imported trust reflects the snapshot and can be stale.
Protected local decisions survive conflicting storage data until a newer matching snapshot
allows subsequent changes. Sync progress starts empty. If storage keys are absent, acquiring
them requires a later connected operation. Exhausted counters stay exhausted and can prevent
key replenishment.

The result excludes attachments, avatars, CDSI tokens, endorsements, message history,
outbound sharing, source-only metadata, stickers, storage cache and unsupported preferences.
Group caches and membership claims are omitted. The inbox, polls, pins and verification
sync queue start empty.

## Recover after interruption or lost output

**Inspect first** with the same destination and `account show` as above, using the number or
ACI. A broken pipe or lost result can occur after publication. A retry then reports a
collision. There is no overwrite option. Even an unlinked entry matching the number, ACI or
PNI, or an orphan or symlink at the final path, prevents publication.

Before durable intent, cancellation or validation failure leaves no selectable partial account.
Once intent may be durable, the next registry access attempts recovery from `.imports/`.
If the registry is busy, allow the final source check to finish and inspect again. If recovery
cannot establish ownership, preserve the destination, staging evidence and snapshot for
diagnosis. Never delete an orphan, lock, registry entry or intent to bypass a collision.
Only retry after establishing that publication did not occur and resolving the refusal.
