# Primary device registration

The user approved this design direction on 2026-12-12 for [Phase 17](../../../PLAN.md#phase-17--primary-registration-on-demand).
The user approved this written specification on 2026-12-12. The baseline is `0bcbe3d`.
The feature is complete when a fresh dedicated number registers as a primary device
and sends a message from the resulting account. Offline checks alone cannot close Phase 17.

## Scope and command contract

Support SMS and voice verification, CAPTCHA, and recovery of an existing registration
lock with the owner's PIN. Setting, changing or removing a PIN after registration,
replacing an existing local account, transferring a device, restoring history and
registering through a recovery password alone are outside this flow. Keep linking
and offline import available independently.

Initially support Linux on both native and pure-Go builds. Require the registry lock,
directory sync and atomic no-replace publication used by the existing store.
Refuse unsupported platforms and untagged no-cgo builds before creating state or
contacting Signal. Verify filesystem support before requesting a code.

```sh
go-signal --data-dir /private/signal register +12025550111
go-signal --data-dir /private/signal register +12025550111 --voice
go-signal --data-dir /private/signal verify +12025550111
```

These are alternative code-request modes followed by verification. SMS is the
default. Each command requires one explicit E.164 number. Reject a supplied global
account selector, including configuration and environment values. Explain in help
and setup documentation that registering a number already in use may displace
another primary device. Require the operator to control the number.

Prompt privately for the verification code, CAPTCHA answer or PIN only when needed.
For scripts, accept a readable descriptor number via `register --captcha-fd`,
`verify --code-fd` or `verify --pin-fd`. Never take secret
values in command arguments, configuration or environment variables. Bound each read,
remove the line terminator only and apply the protocol's separate code and PIN
normalization rules. If neither a descriptor nor a terminal supplies the required input, return the relevant
action and preserve resumable state. Send prompts to stderr. Do not start a receive
loop, send a test message or request another code implicitly.

Plain and version 1 JSON output distinguish a requested code, required challenge,
verification, registration lock, uncertain outcome, local publication and readiness.
Use fixed action names and optional retry delay or remaining PIN attempts when supplied
by the server. Account identifiers may appear in requested output. Never expose session
IDs, codes, PINs, CAPTCHA tokens, passwords, recovery credentials, private material,
raw URLs or response bodies in output, diagnostics, verbose logs or wrapped errors.
Map typed errors through the existing CLI exit conventions. Return success for a
confirmed code request and for completed verification. A required action, uncertainty
or failed setup returns an error with the next safe command.

## Components and trust boundaries

- `cmd/` parses the two commands and provides secret readers and output renderers.
  Inject the registration service independently of the live client factory.
- `internal/app` coordinates typed register and verify requests. Keep it independent
  of Cobra, output and protocol types. Require a selected account only after publication.
- `internal/signal/registration` owns the protocol, crypto, challenge handling and
  typed transport. Use the pinned Signal trust roots and client identification.
  Keep libsignal and signalmeow values inside the facade tree.
- `internal/store` owns private pending state, locking, atomic updates, recovery
  and account publication. Store opaque key encodings and validate them through
  the facade when reopening.

Use a dedicated registration transport with a fixed service origin, bounded responses,
deadlines, cancellation, no redirects and one attempt per mutation. Reuse the fork's
trust configuration. Its generic HTTP helper logs request URLs and its websocket
helper can resend requests after an absent response. Both behaviors are unsafe here.
Match the pinned chat request framing and authentication. Test the transport itself
for accidental replays and sensitive logs, including errors below the protocol layer.
Never downgrade TLS, accept an unverified enclave or follow a server-supplied host.

## Persistent state and concurrency

Use a separate `.registrations/` tree below the data directory. Index each pending
registration by a stable digest of its canonical number. Verify the number inside
the state before use. The digest is a lookup key and provides no confidentiality.
Use directories with mode 0700 and files with mode 0600. Keep a stable per-number
lock separate from the state file and hold it for one command, including network
operations. Refuse concurrent attempts for that number. Keep the lock inode stable
across cleanup. Reject symlinks, special files, insecure ownership and corrupt,
oversized or unsupported state before reading secrets or making requests.

Write a versioned record containing the number, service environment, attempt ID,
phase, session ID, challenge and retry metadata, and the next outstanding operation.
Before account creation it must also contain the generated account password, both
identity pairs and registration IDs, profile key, account recovery key material,
signed and last-resort prekeys and allocator positions. After acceptance add the
validated server identifiers and local publication generation. Retain the recovered
master key when needed. Never persist the entered PIN, verification code or CAPTCHA
answer. Treat the state as sensitive account data. Use a same-directory temporary
file, sync, atomic replacement and parent sync for each transition. A failed
checkpoint prevents the next network mutation.

Acquire the registry lock briefly while holding the number lock for collision checks
and publication. Never wait for the number lock under the registry lock. No network
operation holds the registry lock. Check the number before starting and immediately
before remote registration. After learning the ACI and PNI, check all identifiers
and the final path again under the registry lock. A concurrent local link or import
can still win. Preserve the accepted registration privately on conflict and never
overwrite or remove the other account.

Avoid keeping a pending session in `.imports/`. [Registry recovery](../../../internal/store/recovery.go)
removes abandoned attempts without a publication intent. Only create a short-lived
publication attempt once all necessary server results are durable.

## Server operations and restart behavior

The [pinned request definitions](../../../third_party/libsignal/rust/net/chat/src/ws/registration/request.rs)
and [response types](../../../third_party/libsignal/rust/net/chat/src/api/registration.rs)
define the wire contract. Encode the validated session identifier as a single path
segment. Use the server's allowed actions and cooldowns, including explicit zero
and absent fields. Validate each server response against the pending operation. Never guess a retry time or silently switch transports.

| Operation      | Request                                                    | Result and restart rule                                                                                                                                                                          |
| -------------- | ---------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Start          | POST `/v1/verification/session`                            | Send the number without a fabricated push token. Persist the returned ID before requesting delivery. If no ID was received, require an explicit new start.                                       |
| Resume         | GET `/v1/verification/session/{id}`                        | Refresh session state before acting. Reuse verified sessions. An expired session needs an explicit new registration request unless account creation may already have succeeded.                  |
| CAPTCHA        | PATCH the session                                          | Submit the operator's challenge token once. Recheck allowed actions. Report unsupported challenges explicitly.                                                                                   |
| Delivery       | POST the session's `/code` resource                        | Request SMS or voice once, respecting language and transport availability. A repeated register command shows pending status unless the operator explicitly requests a resend after the cooldown. |
| Verify         | PUT the session's `/code` resource                         | Submit one code. On an uncertain response, refresh the session before accepting another code. A verified session advances without resubmission.                                                  |
| Create primary | POST `/v1/registration`                                    | Authenticate with the number and durable generated password. Submit verified session, account attributes and both sets of public keys. Persist a valid response before local publication.        |
| Complete setup | Existing authenticated prekey and account setup operations | Reopen the published primary through the registry. Confirm usable credentials, replenish both prekey scopes and record completion before reporting readiness.                                    |

Expose an explicit `register --resend` for another delivery request. A pending
challenge can be answered by rerunning the same registration command. Observe rate
limits on code entry and delivery separately. An invalid code leaves the session
available within server limits. A server rejection, malformed response, timeout and
unknown result must remain distinguishable. Use typed failures for unsupported
device transfer, denial, unavailable delivery and lockout.

Before each state-changing request durably record its intent. A crash between
intent and response is ambiguous even if the request may never have left the host.
For code requests, consult session status and require explicit consent to resend.
For an ambiguous account creation, freeze the original password and keys. A verified
session alone cannot establish that the account was created. Resume only if an
authenticated account lookup using the saved credentials proves the number, primary
device and returned service identities. Require protocol evidence and tests for that
lookup before enabling automatic reconciliation. If proof is unavailable, preserve
the pending record and report an uncertain result. Never replay account creation,
regenerate keys, infer failure from a timeout or publish a guessed identity.

## Keys and registration lock

Generate cryptographic material once per attempt using the supported backend.
Keep ACI and PNI typed and separate. Preserve signed and last-resort Kyber key IDs,
signatures and timestamps across retries. Verify their private/public correspondence
and identity bindings when reopening. Use the fork's provisioned ID 1 convention
for each signed and last-resort key. Start ordinary EC allocation at 1 and signed
and Kyber allocation at 2 in each namespace. Send only the public key material and signatures to Signal.

Use message fetching without push, truthful capabilities, explicit phone discovery
policy, profile-derived access key and the correctly derived recovery password.
Default phone-number discovery to disabled and unrestricted unidentified access
to false. Do not silently change the policy of an existing account. A successful
response must identify the account's nonzero ACI and PNI for this numbered flow.
Reject a conflicting returned number. Persist primary device ID 1. Never invent
a linking time or claim a completed contacts sync.

A registration-lock response (423) is a definite challenge. Preserve the verified
session, wait interval and original registration keys. Missing SVR2 credentials
mean that PIN recovery is unavailable for this response. Report the wait guidance
and stop. With credentials, perform one explicitly requested recovery using the
owner's PIN. Report mismatch and remaining attempts accurately. Never loop over
PIN guesses, retry an uncertain PIN attempt or fall back to unprotected registration.

Validate the enclave measurement, evidence, endorsements, time, advisories, attested
handshake key, expected Raft configuration and applicable minimums before sending
PIN-derived material. Bind the salt to the authenticated username and expected group.
Use the pinned PIN derivation and authenticated restore protocol. Verify recovered
data before use. Derive registration lock, recovery password and storage key from
the recovered master key with their distinct protocol labels. Discard conflicting
provisional entropy material. Submit the lock proof only following successful recovery.
Keep raw PINs and transient SVR credentials out of persistent state. After a
durably recorded 423, a later explicit `verify` may refresh the challenge by
resuming the verified session and submitting the same registration request with
the same keys. Handle a success as acceptance and a fresh 423 as a new challenge.
Never use this path after an ambiguous account creation. After an uncertain PIN
attempt, report that an attempt may have been consumed and require fresh user
input before another attempt. Persist a successful recovery before submitting
the lock proof so a restart never needs to repeat a successful PIN attempt.

The Go dependency at `v0.7.1-cw.6` supplies PIN primitives but its generic SGX
handshake omits the SVR2 Raft check. The [native verifier](../../../third_party/libsignal/rust/attest/src/svr2.rs)
and [key derivation vectors](../../../third_party/libsignal/rust/account-keys/src/lib.rs)
are the reference. Port the negative `attest_svr2_bad_config` case from Phase 15
alongside positive vectors. Require agreement across both backends and independently
verified deployment parameters before enabling recovery. Fail closed if any
prerequisite is missing. A lock-required error by itself does not complete PIN support.

## Publication and readiness

Build in a fresh private account database with the accepted credentials, exact
prekeys, allocator state, profile and storage keys. Use the fork's provisioning
transaction only on that empty database. Reopen and verify the resulting local
device before committing publication. Use the existing [checked publication](../../../internal/store/imports.go)
and its durable intent, ownership checks and no-replace rename. Record the expected
generation in pending state before publication, exposing a narrow store API for this.
Recovery must match that generation and account identifiers before treating an
existing entry as this attempt's success. If no intent survived and no account
exists, rebuild from the durable accepted result without contacting registration again.

After publication, keep a pending setup checkpoint until authenticated initialization
succeeds. Distinguish an installed primary with incomplete setup from a failed
registration. Reconcile prekey inventory before retrying an uncertain upload.
Retire pending secrets only after successful setup and durable account registration.
Lost stdout after success must direct the operator to local `account show`.
Refuse linked-device-only operations that would remove a primary as a linked device.
Preserve existing behavior for linked accounts.

## Verification and release criteria

1. Exercise both command paths with fake transports and invented secrets. Assert exact
   wire requests, input handling, plain and JSON output, exit codes, deadlines, request
   counts and redaction under verbose logging. Include malformed sessions, redirects,
   challenges, wrong codes, rate limiting, expired sessions and uncertain outcomes.
2. Interrupt at each durable transition, including after server acceptance, registry
   intent, rename and setup. Restart with each backend in both orders. Check collisions,
   simultaneous processes, unchanged unrelated accounts, permissions, no duplicate
   requests and identical retained key bytes. Unsupported builds access neither account files nor the network.
3. Exercise PIN normalization and derivation vectors, valid and invalid attestations,
   wrong group, missing credentials, corrupt recovery data, incorrect PIN, exhausted
   attempts and interrupted recovery. Verify that failed attestation sends no PIN
   material and that the recovered key produces the expected lock and storage values.
4. Run native race tests, pure-Go and no-cgo tests, fork and differential suites,
   formatting, lint and module checks. Document setup, CAPTCHA, secret input, retry
   guidance, recovery and primary-device limitations in the user and JSON guides.
5. For live acceptance, arrange a dedicated fresh number, operator-controlled code
   entry and an authorized recipient. Register once, reopen from disk and send a
   test message with the ordinary send command. Record peer confirmation and the
   tested revision without credentials or personal data. Verify subsequent access
   with the other backend without registering the same number again. Record any
   untested live PIN path separately. No production request is part of this design review.

The read-only Java reference at the repository pin `2a9a4b1` supplies the behavior
of `RegistrationManagerImpl`, `NumberVerificationUtils` and `PinHelper`. The current
local checkout differs from the pin. Neither checkout nor the Rust submodule is modified.
