# Primary Registration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Register a fresh primary on Linux, resume safely after interruption and prove ordinary messaging works after reopening.

**Architecture:** Cobra supplies private input callbacks to an app service independent of the connected client. The registration facade owns a single-attempt protocol and checkpoints in the store, publishing through the existing import transaction only after confirmed acceptance.

**Tech Stack:** Go 1.26.0, Cobra/Viper, coder/websocket, signalmeow v0.2609.0-purego.33, libsignal-go v0.7.1-cw.6, native libsignal and both SQLite drivers.

**Spec:** [Approved primary registration design](../specs/2026-12-12-primary-registration-design.md). Read it alongside this plan, especially the restart table.

## Global Constraints

- Linux with `cgo || libsignal_go` only. Unsupported builds refuse before filesystem, prompt or network access.
- One explicit E.164 number. Reject all global account selectors. SMS by default, voice by request, resend only with explicit consent.
- No replacement, transfer, history restore, PIN management, recovery-password-only registration, implicit receive or automatic test message.
- Use directories with mode 0700 and files with mode 0600. Keep durable state outside `.imports/`. Hold the number lock before the registry lock and release the registry lock before I/O with Signal.
- Never persist entered secrets or transient SVR credentials. Never print secrets, raw URLs, session identifiers, bodies or underlying transport errors, even at debug level.
- One attempt per mutation, durable intent first. Fail closed on missing identity proof, unverified attestation or unknown deployment parameters.
- Read Java at git pin `2a9a4b1` and Rust at `8fc2113`. Leave submodules and module caches unchanged. Offline tests use invented accounts and local peers only.

## Review Focus

- An empty selector supplied via the environment still rejects the command before any prompt (T9).
- A replacement state file cannot bypass a running process's lock (T1).
- A zero cooldown permits immediate action while a missing delay may prohibit it (T3).
- A late success after a dropped creation response cannot cause another POST on restart (T5).
- Reimporting the same identifiers under another generation must block setup and cleanup (T7).

---

## File map and execution

Paths below use `R` for `internal/signal/registration` and `S` for `internal/store`. New files are grouped with their tests in each task. Use `linux && (cgo || libsignal_go)` for backend files and matching tests. Keep shared contracts buildable everywhere. Use external test packages with narrow test-only exports when needed. Tasks 1–3 build the journal and protocol, 4–6 create the protected identity, 7–8 install it, and 9–10 expose and verify the feature. Task 11 requires separate live authorization.

Run from the root with `export CGO_LDFLAGS="-L$PWD/third_party/lib"`. Each red run must fail at the named missing behavior. Green requires the same test to pass on both builds with no skipped applicable cases. The assertion snippets use Go expressions over the named fixture observations. For each commit run `just fmt && just lint && git diff --check`, stage only the listed files and inspect `git diff --cached`. Stage only relevant hunks in shared files.

### Task 1: Private journal and collision preflight

**Files:** Create `S/registration.go`, `S/registration_linux.go`, `S/registration_unsupported.go` and `S/registration_test.go`.

**Interfaces:** Use `(*Dir).withRegistry` and existing sync/token helpers. Add `(*Dir).LockRegistration(number string) (*Registration, error)` with `Load() (*Pending, error)` (nil when absent), `Save(*Pending) error`, `CheckFree() error`, `Retire() error` and `Close() error`.

- [ ] Write `TestRegistrationJournal` with these assertions.

```go
// Save twice while a second process competes, then retire and reacquire.
if !busy || !os.SameFile(beforeLock, afterLock) || staleState { t.Fatal("lock lifetime") }
if dirMode.Perm() != 0700 || fileMode.Perm() != 0600 || mutations != 0 { t.Fatal("preflight") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationJournal ./internal/store` and confirm failure.
- [ ] Use `.registrations/<sha256-hex>/` with separate `lock` and `state.json`, anchored no-follow opens, private owner checks and nonblocking flock. Probe sync and no-replace rename on the target filesystem. Test foreign owners, special files, symlinks, corrupt/trailing JSON, size above 1 MiB, unsupported versions, mismatched numbers/environments, existing number and interrupted writes.
- [ ] Define `Pending` v1 with the spec's persistent fields, typed phase and outstanding operation, absolute retry deadlines with presence, opaque material bytes and expected publication token. Validate allowed transitions. Sync temp, rename, sync parent and propagate every failure. Retire only the state and sync its parent. Test that checkpoint failure stops progression.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationJournal ./internal/store`. Expect PASS.
- [ ] Commit as `feat(store): journal primary registration under a stable number lock`.

### Task 2: Single-attempt chat transport

**Files:** Create `R/transport.go`, `R/wire.go`, `R/transport_test.go` and `R/wire_test.go`.

**Interfaces:** Define `Transport.Do(context.Context, Request) (Response, error)` as an interface method. `Request` is a closed operation plus typed number, session, language, transport, challenge, code or `RegistrationPayload`. `Response` carries typed session, acceptance or lock data. Keep transient credentials in memory only.

- [ ] Write `TestRegistrationWire` with these assertions.

```go
// A local TLS websocket peer reads the complete mutation and drops the reply.
if writes != 1 || redirects != 0 || !errors.Is(err, registration.ErrUncertain) { t.Fatal("retry") }
if !bytes.Equal(frame, wantFrame) || leaked { t.Fatal("wire contract") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationWire ./internal/signal/registration` and confirm failure.
- [ ] Pin the chat origin, `web.SignalTLSConfig` and fork client identity. Use a dedicated websocket connection with redirects disabled, cancellation, a 30-second operation deadline and 1 MiB read limit. Use a test-only peer override. Compare decoded envelopes and canonical JSON against Rust `net/chat/src/ws/registration/{request,error}.rs` and `api/registration.rs` for all six operations including Basic auth only on creation, escaped single-segment IDs and no push token.
- [ ] Reject invalid IDs, mismatched response IDs, oversized and malformed replies. Cover TLS failure, redirect, cancellation, null response and timeout. Return sanitized typed causes for denial, transfer, unavailable delivery, rate limits, lock, malformed data and ambiguity. Check captured logs and complete error chains with canaries.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationWire ./internal/signal/registration`. Expect PASS.
- [ ] Commit as `feat(registration): frame single-attempt Signal requests`.

### Task 3: Session delivery and verification

**Files:** Create `internal/signal/registration.go`, `internal/app/registration.go`, `R/session.go`, `R/session_test.go` and `internal/app/registration_test.go`.

**Interfaces:** Define `signal.RegistrationRequest` with `DataDir, Number string`, `Voice, Resend bool`, and `Read func(context.Context, SecretKind) ([]byte, error)`. Define `signal.RegistrationResult` with `Action, Next string`, optional `RetryAfter, AttemptsLeft *int` and optional `Account *Account`. `app.Registrar` has `Register` and `Verify`, both `(context.Context, signal.RegistrationRequest) (signal.RegistrationResult, error)`. Add app functions of those names taking `Registrar` after context. `R/session.go` adds `(*Service).session(ctx context.Context, j *store.Registration, req signal.RegistrationRequest, verify bool) (*store.Pending, signal.RegistrationResult, error)` using T1–2 and an injected clock.

- [ ] Write `TestRegistrationSession` with these assertions.

```go
// Repeat register, then --resend with nextSms absent, positive and zero.
if deliveries != 2 || voiceFallbacks != 0 || codeReadsAfterVerified != 0 { t.Fatal("delivery policy") }
if badCodeLostSession || patchCount != 1 || writesAfterFailedSave != 0 { t.Fatal("resume") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationSession ./internal/app ./internal/signal/registration` and confirm failure.
- [ ] Validate one canonical number in app. Implement the spec's operation table using POST start, GET refresh, PATCH CAPTCHA, POST delivery and PUT verification. Save intent before every mutation and checkpoint the result before advancing. Return verified state to T5. Cover missing ID, expiration, interrupted delivery, unsupported challenge, missing input, language, voice, separate entry and delivery cooldowns, invalid code and uncertain PUT followed by GET. Never let a stale session refresh override a later creation intent.
- [ ] Define public action strings `code_requested`, `captcha_required`, `code_required`, `verified`, `lock_required`, `uncertain`, `published`, `ready`, `retry_later`, `registration_required` and `unsupported`. Return errors for incomplete actions with safe next commands. Test explicit zero attempts and delay survive conversion.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationSession ./internal/app ./internal/signal/registration`. Expect PASS.
- [ ] Commit as `feat(registration): resume challenges and verify codes without implicit resends`.

### Task 4: Backend-compatible account secrets

**Files:** Create `R/material.go`, `R/material_test.go` and `R/attributes.go`.

**Interfaces:** Implement `NewMaterial() (*Material, error)`, `(*Material).Encode() ([]byte, error)`, `DecodeMaterial([]byte) (*Material, error)` for T1 and `(*Material).Payload(sessionID string) (RegistrationPayload, error)` for T2. Use Linux backend tags for real keys.

- [ ] Write `TestRegistrationMaterial` with these assertions.

```go
for _, scope := range scopes {
    if scope.SignedID != 1 || scope.KyberID != 1 || scope.NextEC != 1 ||
        scope.NextSigned != 2 || scope.NextKyber != 2 { t.Fatal("allocator") }
}
if !sameKeyBytes || !fetchesMessages || discoverable || unrestricted || privateOnWire { t.Fatal("attributes") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationMaterial ./internal/signal/registration` and confirm failure.
- [ ] Generate once with crypto/rand, fork identity/prekey constructors, profile key and `accountkeys.GenerateAccountEntropyPool`. Preserve distinct ACI/PNI registration IDs, password, timestamps, serialized pairs, signatures and allocator values. Derive access key and recovery password against pinned vectors. Encode explicit policy and supported capabilities only.
- [ ] Reopen and verify public/private correspondence, signatures, namespaces and IDs. Test swapped keys, corrupted bytes and incompatible allocator positions fail before any request. Use T10 to exchange records across builds.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationMaterial ./internal/signal/registration`. Expect PASS.
- [ ] Commit as `feat(registration): preserve primary identities and provisioning keys`.

### Task 5: Account creation and frozen outcomes

**Files:** Create `R/create.go` and `R/create_test.go`.

**Interfaces:** Add `(*Service).create(ctx context.Context, j *store.Registration, p *store.Pending) (*LockChallenge, error)` after T3 verification. A nil challenge and nil error require durable acceptance. Define `LockChallenge` with wait and optional transient SVR2 credentials.

- [ ] Write `TestRegistrationCreate` with these assertions.

```go
// Drop the reply after server commit. GET would still report verified.
if posts != 1 || rebuilt || published || action != "uncertain" { t.Fatal("ambiguous create") }
if acceptedWithoutIDs || changedPassword || changedPrekeys || postedAfterCollision { t.Fatal("identity") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationCreate ./internal/signal/registration` and confirm failure.
- [ ] Save T4 material, recheck number under the registry lock and checkpoint creation intent before POST. Reject zero or malformed typed ACI/PNI, conflicting number or nonprimary device. Persist device 1 and validated response. Treat lost, malformed or unsaved success as uncertain. Never reconcile on session status. Leave automatic lookup disabled until a proven authenticated response binds both identities, primary device and number.
- [ ] Persist definite 423 separately before handing off to T6. Test denial and transfer independently. Only a later explicit verify after a durable lock response may refresh credentials with the identical request after checking session validity. Test both acceptance and renewed challenge.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationCreate ./internal/signal/registration`. Expect PASS.
- [ ] Commit as `feat(registration): freeze ambiguous account creation attempts`.

### Task 6: Attested PIN recovery

**Files:** Create `R/attestation.go`, `R/restore.go`, `R/attestation_test.go` and `R/restore_test.go`. Modify `R/create.go` for the recovered proof.

**Interfaces:** Add `VerifySVR2(start []byte, now time.Time) (*enclave.Handshake, error)` and `(*Service).restore(ctx context.Context, j *store.Registration, c *LockChallenge, req signal.RegistrationRequest) error`. Consume T5 and T4. Keep verifier types internal to the facade.

- [ ] Write `TestRegistrationSVR2` with these assertions.

```go
// Run pinned positive and attest_svr2_bad_config cases, then corrupt each trust input.
if !validAccepted || badConfigAccepted || sendsAfterBadEvidence != 0 { t.Fatal("attestation") }
if restores != 1 || remaining != 0 || fallbackPosts != 0 || savedPIN { t.Fatal("attempt budget") }
if !lockMatches || !storageMatches || !recoveryPasswordMatches { t.Fatal("derivation") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationSVR2 ./internal/signal/registration` and confirm failure.
- [ ] Port Rust `attest/src/{svr2,constants}.rs` policy over `dcap.VerifyRemoteAttestation` and `enclave.ClaimsFromCustom`. Validate measurement, endorsements, skew-adjusted time, advisories, public key, all Raft fields and applicable `minimum_limits` before `NewSGXHandshake` on the same immutable evidence. Reject missing or malformed claims, wrong group, expired evidence and unknown deployments. Require independent confirmation of active service origin, measurement and policy before enabling production recovery. Record missing evidence as a blocker.
- [ ] Follow pinned Java `PinHelper`, Rust SVR2 restore and account-key vectors. Normalize PIN separately from code, bind `MakePINSalt` to authenticated username and expected group, then use `CreatePinHash` and one authenticated encrypted restore. Test Unicode, missing credentials with wait guidance, wrong PIN with positive and exhausted counts, invalid ciphertext and disconnect. Save intent before sending. Require fresh explicit input after uncertainty and warn about a consumed attempt.
- [ ] Replace provisional entropy with the authenticated recovered master key durably before posting proof. Test interruption here requires zero further restores and uses distinct lock, storage and recovery derivations. Never loop on a subsequent 423.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationSVR2 ./internal/signal/registration`. Expect PASS.
- [ ] Commit as `feat(registration): verify SVR2 policy and checkpoint PIN recovery`.

### Task 7: Checked primary publication

**Files:** Create `R/publish.go`, `R/publish_test.go` and `S/registration_publication_test.go`. Modify `S/imports.go` and `S/open.go`.

**Interfaces:** Expose `(*Import).PublicationToken() string` and `(Generation).MatchesPublication(token string) bool` rejecting empty tokens. Add `(*Service).publish(ctx context.Context, j *store.Registration, p *store.Pending) error` after T5 acceptance.

- [ ] Write `TestRegistrationPublication` with these assertions.

```go
// Stop before intent, after intent, after rename and after registry sync.
if accounts != 1 || deviceID != 1 || registrationCalls != 0 || !keysMatch { t.Fatal("publication") }
if foreignGenerationAccepted || conflictRetired || otherAccountChanged { t.Fatal("ownership") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationPublication ./internal/store ./internal/signal/registration` and confirm failure.
- [ ] Use `BeginImport` and `Build` only on a fresh stage. Run `StoreProvisionedDevice` with T4 material in its own transaction. Restore profile and storage keys. Verify reopened credential, key and allocator values without fabricated sync or linking timestamps.
- [ ] Save the expected token before `PublishChecked`. Under the registry lock check number, ACI, PNI and destination. Recover prior intents before rebuilding. Require matching nonempty generation, number, both service IDs and device 1 on restart. Test import and link races, identical identifiers with different token, and abandoned pre-intent stage. Keep conflicts private.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationPublication ./internal/store ./internal/signal/registration`. Expect PASS.
- [ ] Commit as `feat(store): publish confirmed primary devices with generation checks`.

### Task 8: Authenticated setup and primary protection

**Files:** Create `R/setup.go`, `R/service_linux.go`, `R/service_unsupported.go`, `R/setup_test.go` and `internal/signal/primary_test.go`. Modify `internal/signal/meow_devices.go` and `internal/signal/signaltest/fake.go`.

**Interfaces:** Implement T3 `app.Registrar` on `*registration.Service` with `New() *Service` and `(*Service).setup(ctx context.Context, j *store.Registration, p *store.Pending) (signal.RegistrationResult, error)`. Route by durable phase before attempting session refresh.

- [ ] Write `TestRegistrationSetup` with these assertions.

```go
if actionAfterDrop != "published" || retiredEarly || uploadsBeforeInventory != 0 { t.Fatal("setup") }
if ready && (!aciReady || !pniReady || pendingExists) { t.Fatal("premature readiness") }
if primaryDeleteCalls != 0 || !linkedUnlinkOK || unsupportedSideEffects != 0 { t.Fatal("device mode") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationSetup ./internal/signal/...` and confirm failure.
- [ ] Reopen with `OpenRegistered` in `OpenConnected` mode and apply T7 checks while holding the account lock. Authenticate and query both prekey inventories. Persist allocated batches and upload intent before each single-attempt upload. Use fork key encoding and count semantics with T2 transport protections. After a lost reply check inventory first and stop if insufficient to establish a safe action. Test bad credentials, cancellation and one scope completed.
- [ ] Checkpoint readiness before retirement. Direct repeat attempts after lost stdout to `account show`. Guard primary self-unlink before remote removal or local deletion. Preserve linked behavior. Add unsupported service stubs and tests for untagged no-cgo and non-Linux targets.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationSetup ./internal/signal/...`. Expect PASS.
- [ ] Commit as `feat(registration): resume authenticated setup and protect primary devices`.

### Task 9: Commands, private input and rendering

**Files:** Create `cmd/registration.go`, `cmd/registration_input.go`, `cmd/registration_test.go`, `internal/output/registration.go` and `internal/output/registration_test.go`. Modify `cmd/root.go` and promote `golang.org/x/term` to direct in `go.mod`.

**Interfaces:** Add `WithRegistrar(app.Registrar) Option`, `newRegisterCmd` and `newVerifyCmd` each taking `(*viper.Viper, app.Registrar, *printerFactory) *cobra.Command`, plus `(*Printer).Registration(signal.RegistrationResult) error`.

- [ ] Write `TestRegistrationCommand` with these assertions.

```go
if emptyEnvAccepted || badNumberAccepted || promptsBeforeNeed != 0 { t.Fatal("selector") }
if stdout != want || exit != wantExit || verboseLeaks || liveClients != 0 { t.Fatal("command") }
if pin != " 0123 " || oversizedAccepted || unreadableAccepted { t.Fatal("secret input") }
```

- [ ] Run `go test -race -count=1 -run TestRegistrationCommand ./cmd ./internal/output` and confirm failure.
- [ ] Mirror `cmd/account_import.go` selector checks including empty flags, environment and config. Require one explicit number. Register `--voice`, `--resend`, `--captcha-fd` only on register and `--code-fd`, `--pin-fd` only on verify. Warn about displacing a primary. Read only on callback, use bounded no-echo terminal input with restoration on error and stderr prompts or a readable descriptor. Cap each line at 64 KiB, remove only LF or CRLF and avoid consuming another descriptor line. Test absent terminal, fragmented input and cancellation.
- [ ] Render plain and schema v1 JSON with fixed T3 actions and optional metadata. Assert exact outputs for each action, including zero attempts, redaction and next command. Use existing exit conventions with success only for confirmed delivery and ready. Exercise fake service injection and unsupported builds.
- [ ] Repeat the red command and run `CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run TestRegistrationCommand ./cmd ./internal/output`. Expect PASS.
- [ ] Commit as `feat(cli): expose register and verify with private input`.

### Task 10: Offline acceptance across processes

**Files:** Create `R/restart_test.go`, `scripts/test-registration-restart.sh` and `docs/registration.md`. Modify `README.md`, `docs/json.md`, `docs/dev.md` and the Phase 17 section of `PLAN.md`.

**Interfaces:** Exercise the T8 service directly with test-only transport injection. T9 covers the command boundary. The script runs compiled test binaries against one private temporary root per scenario. No production endpoint switch.

- [ ] Write `TestRegistrationRestart` and a parent/child harness. For each durable transition run one child up to the fault and a new process to resume. Keep a parent-owned fake peer and compare its request trace with the design table.

```go
if duplicateMutation || !sameMaterial || !expectedAction || leaked { t.Fatal("restart") }
if unsupported && (filesTouched || prompts != 0 || requests != 0) { t.Fatal("unsupported") }
```

- [ ] Run `bash scripts/test-registration-restart.sh` with the harness requiring every checkpoint. Expect failure for unobserved interruption points.
- [ ] Add test-only checkpoint hooks in `R/export_test.go` and `S/export_test.go` for their respective package tests. For cross-package interruption use injected callbacks at public operation boundaries. Compile with `go test -c -o "$tmp/native" ./internal/signal/registration` and `CGO_ENABLED=0 go test -tags libsignal_go -c -o "$tmp/pure" ./internal/signal/registration`. Run native → pure and pure → native, including lock contention, accepted result, recovered key, publication and incomplete setup. Exercise inner publication crash points in T7's store tests.
- [ ] Run `bash scripts/test-registration-restart.sh`, `just check`, `just check-purego`, `CGO_ENABLED=0 go test -count=1 ./...`, `just test-fork` and `just test-diff`. Require both restart orders, all suites, lint, formatting and tidy to pass. Cross-compile the unsupported CLI test with `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -tags libsignal_go -c -o "$tmp/darwin.test" ./cmd` in a temporary directory.
- [ ] Document ownership, displacement, setup, private descriptors, CAPTCHA, retry and uncertainty, existing lock recovery, limitations and JSON fields. Tick only verified milestones. A disabled verifier leaves PIN support open. Commit as `test: verify registration recovery across Linux backends`.

### Task 11: Live acceptance with the operator

**Files:** Update only the Phase 17 evidence in `PLAN.md`. **Interfaces:** Use the shipped CLI from T9 and setup guide from T10.

- [ ] Confirm explicit live permission, a dedicated fresh number, private operator input and an authorized recipient. Without these, stop before network access and leave live acceptance open.
- [ ] On the recorded revision use one private data directory. Have the operator run `register` once and `verify` with private input. Follow the documented action on interruption. Never repeat an uncertain POST.
- [ ] Reopen in a separate process, use the ordinary send command once and obtain peer confirmation. Check access from the other backend in the same directory after closing the first process. Never register again for this check.
- [ ] Record revision, backend order, result and any untested live PIN path without personal data or secrets. Close Phase 17 only when the design criteria are met. Commit as `docs: record primary registration acceptance evidence`.
