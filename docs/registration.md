# Register a primary device on Linux

Only register a number you control. **Registration can displace the current
primary device**, including your phone. To keep using your phone as primary,
[link a device](../README.md#quick-start). Registration and existing PIN
recovery have been tested offline. Live registration, recovery and message
delivery from a new primary are still unverified.

Use the Linux pure-Go release build (`libsignal_go`) or the native cgo build
and a private local filesystem supporting locks, directory sync and atomic
no-replace rename. Other platforms and untagged no-cgo builds refuse registration.
Use the same data directory for every step. The example number is fictional.

```sh
go-signal --data-dir "$HOME/.local/share/go-signal" register +12025550111
go-signal --data-dir "$HOME/.local/share/go-signal" verify +12025550111
```

Supply one number in international E.164 form. Omit `-a` / `--account`, unset
`GOSIGNAL_ACCOUNT` and remove any `account` key from the active config, even
if empty. Existing local accounts are never replaced. Phone-number discovery
starts disabled. Registration does not transfer a device, restore history,
sync contacts, manage PINs or support recovery by password alone.

## Request a code and verify

- `register` requests SMS. For a call, add `--voice` to the initial request
  and keep it on later registration commands. If prompted for CAPTCHA, solve
  the Signal registration challenge in your browser and paste the resulting
  token or `signalcaptcha://` link at the private prompt. If input was
  unavailable, rerun the same command with the token available.
- After `code_requested`, run `verify` and enter the code privately. For an
  incorrect code, observe the reported delay before trying again. An already
  verified session can continue without another code.
- A repeated `register` checks pending delivery. Only use `register --resend`
  when you want another code and the cooldown has elapsed. Delivery and
  verification can have different delays. An expired session or a start
  without a saved session ID needs an explicit new `register`.

Prompts go to stderr with terminal echo disabled. Scripts can pass a readable
file descriptor number using `register --captcha-fd`, `verify --code-fd` or
`verify --pin-fd`. For example, with a private pipe already open on descriptor
3, use `go-signal verify +12025550111 --code-fd 3`. Use a separate descriptor
for each secret. Provide one line per input, at most 65536 payload bytes.
Never put the values in command arguments, configuration, environment
variables or logs. Without input the command can report the required action
and preserve progress.

## Resume safely

Consult the [JSON actions](json.md#register-and-verify) or the plain next
command. Keep your original data directory and output options. Only a
confirmed code request or completed setup exits successfully.

- **Existing registration lock.** Supply the owner's current Signal PIN
  when prompted by `verify`. A later explicit verification can refresh a
  confirmed lock challenge. Respect remaining attempts and wait guidance.
  Never automate guesses. Recovery requires server credentials and verified
  enclave evidence. If unavailable, stop and follow the reported guidance.
  An interrupted recovery may have consumed an attempt. Acknowledge the
  warning before deciding whether to run `verify` again with fresh input.
  A saved successful recovery reuses the recovered key.
- **Uncertain result.** Follow the next command. Session status can resolve
  a lost verification reply. If primary creation may have succeeded, the
  CLI freezes the original credentials and keys and refuses to repeat it.
  `account show` inspects local state only. It cannot prove a remote result.
  Preserve the pending files even if no local account appears.
- **Verified or published.** If local publication failed, resolve any
  conflicting account or filesystem problem before retrying `verify`.
  After publication the account is installed but authenticated setup may
  still be pending. Retry `verify` after any indicated delay. Setup checks
  both prekey inventories before uploading. An unresolved upload can keep
  setup pending.
- **Ready.** Inspect with `go-signal account show -a +12025550111`, also
  useful if the final output was lost. Registration starts no receive loop
  and sends no test message. A primary cannot be unlinked as a linked device.

Protect the entire data directory, including `.registrations/`. Pending
records contain private keys and credentials. The number digest in the path
does not hide the number. Keep directories at mode 0700 and files at 0600.
Only one command per number can run at a time. Leave the lock files in
place. Successful setup retires the pending record.
