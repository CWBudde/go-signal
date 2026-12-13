# Websocket lifecycle investigation

Investigated offline on 2026-10-06 against the pinned
[`v0.2609.0-purego.22`](https://github.com/cwbudde/mautrix-signal/tree/v0.2609.0-purego.22)
fork, commit `fda5a06d822321a8e4fdc93f5f74af657fab8569`, using Go 1.27.1.
The earlier captured incoming-channel fix remains valid. This investigation found
additional lifecycle failures; `v0.2609.0-purego.23` repairs the contracts below.
No Signal account, service or phone was used.

## Reproduce

The probes copy the pinned module to a temporary directory and add test files plus
test-only scheduling barriers. They leave the module cache and fork checkout unchanged, ignore any
active workspace, and use `net.Pipe` websocket peers or an already-canceled context.
The four original probes and full-queue shutdown/reconnect tests now live in the fork.
The script additionally injects two scheduling barriers into the disposable production
source, immediately before response registration and worker joining, to test the actual
coordinator's late-registration ordering. Exact-once source anchors fail if the source
shape changes. This script requires Python 3 in addition to Go.
**Exit status 0 is expected on the current pin.** `just test-fork` runs the pure-Go
contracts; `just test-diff` and cgo CI run both backends with `-race`.

```sh
# Pure-Go backend; cgo enables race instrumentation, without a Rust library.
CGO_ENABLED=1 scripts/test-websocket-lifecycle.sh -tags libsignal_go -race

# cgo backend; requires the normal libsignal archive.
CGO_ENABLED=1 CGO_LDFLAGS="-L $PWD/third_party/lib" \
  scripts/test-websocket-lifecycle.sh -race
```

Use `-run '^TestLifecycleImmediateCancellation$'` to isolate the data race, or
`-run '^TestLifecycle(CloseWaitsForHandler|FullQueueCancellation|RequestCancellation)$'`
to run the other contracts. Context deadlines bound fixture setup and teardown.
The handler probes check that `Close` remains blocked for 150 ms before releasing
their gates. The queue and caller cancellation probes allow 150 ms for completion,
then release withheld queue space or a response and join the affected goroutine. Their source
paths explain the block; the watchdog is not a measurement of production latency.

## Repaired shutdown contract

- `Connect` captures a stable status channel and installs cancellation before launching
  the connection loop. Status closure and `Close` completion follow handler cleanup.
- Shutdown signals blocked senders separately from completed cleanup. It joins the active
  request handler without holding the outgoing-channel lock, then closes channels and
  signals completion. A handler must return on cancellation and must not call `Close`
  synchronously, which would wait for itself.
- Final shutdown discards queued requests without acknowledging them, allowing service
  redelivery. A cancellation check after queue selection prevents starting queued work
  after cancellation has been observed. An already-active handler can finish processing.
- Incoming enqueue selects on connection cancellation even when its queue is full.
  Forced reconnect joins the old reader and writer while retaining the handler and queue;
  the new connection can serve outgoing requests while the handler is still stalled.
- Connection cleanup joins all workers before draining pending responses. The reader owns
  entries it atomically removes; cleanup owns remaining entries after the join. A canceled
  caller can return its context error without awaiting a response and never closes the
  response channel. A concurrently ready response may win the select. Late responses
  can still be delivered safely, and subsequent requests remain usable.

The deterministic late-registration regression holds an accepted writer request before
registration, cancels the connection, observes the coordinator reaching its worker join,
then releases the writer. On `.22`, cleanup has already drained the map: the response
channel remains open, one entry remains, and the caller blocks. On `.23`, joining precedes
that drain: the channel closes, the map is empty and the caller completes. Teardown drains
orphans only after worker completion to join the caller on the old, failing pin.

The facade regression gates a real websocket handler after its facade callback returns.
It checks that `meowClient.Close` waits, the handler can still read the account database,
and the database closes after handler completion. No facade production behavior change
is needed because `StopReceiveLoops` already calls websocket `Close` before releasing it.

Affected fork suites and lifecycle probes passed with the race detector on both backends;
parent cgo and pure-Go checks are the required integration gates. These tests verify the
exercised shutdown and resource-lifetime paths, not live service delivery. Existing
acknowledgment-flush ordering remains outside this repair. The key-check loop's separate
self-join is repaired by `.24`, as described below.

## Receive key-check repair

The `.23` key checker belonged to the receive wait group but called
`ClearKeysAndDisconnect`, which called `StopReceiveLoops` and waited on that same
group. The worker could never finish or deliver `LoggedOut`. The real startup regression
reproduced this after a PNI prekey upload returned HTTP 422: credentials and transports
were cleared, but logout delivery hit its ten-second watchdog.

[`v0.2609.0-purego.24`](https://github.com/cwbudde/mautrix-signal/tree/v0.2609.0-purego.24)
separates transport disconnection from external joining and reference release. The key
worker clears keys/password, disconnects and delivers logout synchronously while still
tracked. External `StopReceiveLoops` waits until its callback returns. Public
`ClearKeysAndDisconnect` retains its synchronous join. Repeated gRPC close succeeds,
allowing external shutdown after internal disconnection. The regression also exposed
a race between clearing the initial-connect channel and the startup worker reading it;
the channel now stays immutable, with a close guard owned by the status loop.

`TestKeyCheckLifecyclePNI422` uses actual `StartReceiveLoops`, capability registration,
key-count requests, serialized prekey upload and 422 recognition over local websocket
peers. Controlled prekey/session/device stores avoid generating full key batches and
exercise deletion, session-removal and password-persistence failures. The tests verify
transport closure before logout, eventual status closure, the original rejection cause,
and callback completion before external shutdown resets references. A 150 ms watchdog
observes noncompletion while the callback is held; it is not a latency guarantee.
The failing-old-code teardown leaves the self-joined worker until the test process exits;
successful teardown joins workers and fixture readers before restoring the transport.

Both backend race suites and the no-cgo regression pass. Required gates are
`just test-fork` (no cgo) and `just test-diff` (both backends with `-race`). These tests
verify receive-loop ownership with controlled stores, without proving live PNI rejection,
database failure recovery, facade restart policy, or acknowledgment-flush ordering.

## Facade logout termination

The facade now prepares its supervisor cancellation before starting receive workers.
A key-check `LoggedOut` callback cancels supervision before recording the unlink or
delivering its unbuffered event. Cancellation does not join workers or close the event
channel. If supervision is already joining stopped workers, it finishes joining the callback,
then checks cancellation before emitting disconnected or attempting a restart.
Logout before supervisor startup retains the same cancellation. `Close` continues to
own final worker joining and account resource release.

`TestKeyCheckLogoutStopsFacadeSupervisor` exercises the real facade callback, registry,
event delivery and supervisor wiring with controlled transport start/join operations.
It closes status before logout, holds the join until the callback returns, and verifies
supervisor termination without restart or subsequent connection events while the client
remains open. Receive and send-only cases cover logout during joining and before
supervision starts; unread receive logout still blocks the callback. All four cases
reproduced a restart before the repair. This facade boundary regression complements
the fork's real-startup PNI 422 regression; it does not simulate a live server or verify
acknowledgment-flush ordering.

## Acknowledgement flush ordering

Found live on 2026-10-07 by `TestIntegrationReceiveInterrupt` (pure-Go backend):
`receive --follow` printed a message, got SIGINT about 400 ms after its server timestamp,
exited 0 in 313 ms, and the next one-shot `receive` got the same message again. Stderr showed
`sendDeliveryReceipts error`, `Failed to clear buffered event plaintext` and
`Error queuing response message`, all with `context canceled`.

Cause, on `.24`: signalmeow's request handler keeps working after the facade callback
has handed the event out. `handleDecryptedResult` sends the delivery receipt (a network
send) and, in its deferred function, clears the decryption buffer; only then does
`incomingAPIMessageHandler` return the response, which `connectLoop`'s handler goroutine
queues with `pushOutgoing(ctx)`. `meowClient.Close` joined only the facade callback
(`handling`) before `flushAcks` sent its keepalive. The keepalive answer could arrive
while the handler was still sending the receipt; `stopLoops` then ran
`StopReceiveLoops` → `AuthedWS.Close`, which closes the socket and cancels the
connection context the handler runs under. The receipt, the buffer clear and the
response enqueue all failed with that cancellation, so the ack was never written. The
command's SIGINT context is not involved: `Connect` detaches the loops from it with
`context.WithoutCancel`, and the facade's own handler work uses background contexts.

Repair: fork `v0.2609.0-purego.25`, commit
`f06b75b68eac54db97cc6e2d12182f2de675d566`. The downloaded module's Origin and all
five changed fork files match that commit.

- `web.SimpleResponse.AfterQueued` runs on the handler goroutine after the response was
  queued, with the handler context, and is skipped when it could not be queued.
  signalmeow now returns the delivery receipt there, so the acknowledgement neither waits
  for nor depends on it. A receipt canceled by shutdown is logged as a warning.
- `SignalWebsocket.WaitResponseQueued` waits until the request being handled has queued
  its response (or failed to, or ended without one); `WaitRequestDone` additionally waits
  for its `AfterQueued` work. Both return the context error when it ends first.
  Requests are handled one at a time, so a request taken from the queue later is not
  waited for.

`meowClient.flushAcks` uses them within one `ackFlushTimeout` (2 s): wait for the response
of the request whose event was handed out to be queued, send the keepalive (the single
writer puts it behind the ack), then give the delivery receipt the remaining time before
`stopLoops` cancels it. Close still refuses events once it has started, so a request taken
afterwards cannot hand out an event; signalmeow returns `ErrHandlerFailed` for it and no
response is queued, and requests still queued are discarded without acknowledgement.
In the normal case the wait adds the buffer clear plus at most one receipt round trip,
which overlaps the keepalive round trip.

Regressions: `TestCloseFlushesAckOfReadEventAfterUpstreamHandler` (facade) runs the real
`meowClient.Close` over local websockets. The handler hands out a read event, then holds
its response as signalmeow's post-callback work does; a second request's event is never
read. On `.24` the server saw the keepalive before the ack in 30 of 30 runs and in 4 of
them never received the ack at all; with the repair it sees `ack 7`, then the keepalive,
and never a response to the unread request. The fork's `TestLifecycleAckFlushWaitsForHandler`,
`TestLifecycleAfterQueuedFollowsAck` and `TestLifecycleAfterQueuedSkippedOnShutdown`
cover the websocket contract with the full `Connect` lifecycle, and
`TestDeliveryReceiptAfterAck` checks that an accepted data message defers its receipt
and a refused one defers nothing. These fixtures do not prove live delivery timing.

Release verification: `just check`, `just check-purego`, `just test-fork` and
`just test-diff` pass with `.25`, as does the untagged no-cgo suite. The facade ACK
regression passes ten race runs on each backend; an isolated `.24` rerun reproduced
the keepalive-before-ACK order. The first post-repair live run skipped because
`GOSIGNAL_IT_DATA_DIR` was unset. On 2026-10-07, `TestIntegrationReceiveInterrupt`
passed on `.26` with both backends (recorded in `966ff3b`). After SIGINT, cgo exited
in 458 ms and pure Go in 489 ms. Both exited with code 0, and a subsequent receive
found no redelivery of the test message.

## Findings on the old pin

### Connect races with immediate cleanup

`Connect` starts `connectLoop` and then reads `s.statusChannel` without synchronization
([source, lines 129–131](https://github.com/cwbudde/mautrix-signal/blob/fda5a06d822321a8e4fdc93f5f74af657fab8569/pkg/signalmeow/web/signalwebsocket.go#L129)).
Cleanup writes `s.statusChannel = nil` under `s.closeLock`, which does not protect the
returning read
([lines 191–202](https://github.com/cwbudde/mautrix-signal/blob/fda5a06d822321a8e4fdc93f5f74af657fab8569/pkg/signalmeow/web/signalwebsocket.go#L191)).

`TestLifecycleImmediateCancellation` repeatedly connects with an already-canceled
context and drains the returned channel. The race detector reports the read at
line 131 against the write at line 201. The final pure-Go race run also returned a
nil status channel, triggering the probe's explicit nil-channel assertion.
Capture the status channel before launching the goroutine, or establish a stable,
synchronized channel lifetime. Preserve status delivery and closure semantics.

### Close does not wait for the request handler

The handler goroutine runs across connections and calls the handler synchronously
([lines 215–252](https://github.com/cwbudde/mautrix-signal/blob/fda5a06d822321a8e4fdc93f5f74af657fab8569/pkg/signalmeow/web/signalwebsocket.go#L215)).
It is outside the per-connection worker wait group. The deferred cleanup signals
`closeEvt` before channel cleanup; `Close` waits only for that event.

`TestLifecycleCloseWaitsForHandler` uses the complete `Connect` lifecycle, delivers
a real protobuf request over a pipe, gates the handler after entry, then cancels
the connection and calls `Close` asynchronously. `Close` returns while the handler
remains gated. Releasing the gate lets it finish; the probe then joins handler,
status closure and `Close`. This demonstrates an outstanding
handler, without claiming storage corruption or message loss.

The facade's `done`/`handling` guard joins its own event callback
(`internal/signal/meow.go`), but signalmeow decrypts before that callback and performs
deferred processing afterward (`pkg/signalmeow/receiving.go`). It therefore does not
join the entire upstream request handler before account resources are released.
Repair needs an explicit handler-completion boundary and a shutdown policy for
queued requests. Signal completion after cleanup; avoid joining a handler while
holding a lock it needs. A non-cooperative handler requires an explicit contract.

### A full incoming queue ignores cancellation

The incoming queue has capacity 256. After decoding a request, the reader performs
an unconditional send
([line 470](https://github.com/cwbudde/mautrix-signal/blob/fda5a06d822321a8e4fdc93f5f74af657fab8569/pkg/signalmeow/web/signalwebsocket.go#L470)).
Context cancellation is checked only at the next loop iteration. When the queue
is full and the handler cannot receive, the reader cannot reach that check.

`TestLifecycleFullQueueCancellation` fills a queue, pauses the real reader at its
decoded-request log hook, cancels its context, and releases the hook. The reader
remains blocked until the fixture frees one queue slot, then returns cancellation.
This isolates the actual reader; it does not execute the connection coordinator.
The coordinator waits for the reader before outer cleanup closes the queue
([lines 418–423](https://github.com/cwbudde/mautrix-signal/blob/fda5a06d822321a8e4fdc93f5f74af657fab8569/pkg/signalmeow/web/signalwebsocket.go#L418)),
so this condition can strand reconnect or shutdown. Production frequency was not
measured. Make enqueue cancellation-aware and define queued-request handling.

### Response cleanup has an uncovered registration window

On disconnect, the coordinator swaps out and closes pending response channels
**before** joining the workers and before its final `loopCancel` call (lines 419–423).
The coordinator has already observed connection cancellation at line 402; an
accepted writer request may still be in flight. The writer receives
a request at line 551, registers its response channel at line 562, then writes to
the socket. `exsync.Map.SwapData(nil)` installs a new empty map; it does not prevent
later registration.

The source admits this ordering: the writer accepts a request, cleanup drains the
old map, the writer registers into the new map, and writing fails on the closed
socket. There is no second drain after the worker join. `SendRequest` can remain
waiting for that channel at line 662. This was a **source-level finding** during the
original investigation. The new deterministic regression above subsequently reproduced
it on `.22`. The old fixtures lacked a barrier between receive and registration; the
current script injects one into a disposable source copy. The existing `RunWebsocketLoopsForTest` helper bypasses coordinator cleanup
and cannot validate this interleaving.

An additional cancellation failure is reproduced by
`TestLifecycleRequestCancellation`: the real writer sends a public `SendRequest`,
the peer reads it, and the caller context is canceled while the peer withholds the
response. The call remains blocked until the peer supplies that response. After
enqueue, the caller's wait does not select on its context. This probe uses a
test-only reader/writer helper and does not claim to reproduce the registration
window. Its fixture teardown joins workers and drains the remaining response map
to release the caller even on setup failures; that teardown is not production
coordinator coverage.

Repair should stop and join producers before draining pending responses, alongside
the incoming-queue fix, and make the caller wait cancellation-aware. Preserve
response-channel ownership: the reader's atomic `Pop` and cleanup's atomic map swap
currently give each existing entry a single owner. Caller cancellation must not
close a channel that the reader or cleanup may still use. A direct double-close or
send-on-closed-channel failure was not demonstrated by this investigation.

## Original evidence

Both cgo and pure-Go race runs on `.22` reproduced the `Connect` race and failed the
three original contracts:

```text
Close returned before the request handler completed
reader stayed blocked on a full queue after cancellation
request stayed waiting for a response after cancellation
```

The investigation and original failing probe sources remain in parent commit
[`61c5ded`](https://github.com/cwbudde/go-signal/commit/61c5dedffdf9d9860b05f8e686fea3d3a1a947cc).
The current script runs repaired contracts and the deterministic ownership regression.
