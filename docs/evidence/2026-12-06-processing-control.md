# Internal processing control qualification, 2026-12-06

Base: `60c97a5`. This change adds an internal controller boundary and closes context-free processing after enrollment. It does not publish a consent protocol or claim remote revocation is applied. The public protobufs and SDKs are unchanged.

## Contract exercised

- PostgreSQL and MySQL run the same lifecycle, exact replay, stale delivery, conflicting generation, maximum generation, invalid principal, byte-exact identity, concurrent same-controller and independent-controller cases.
- PostgreSQL deferred COMMIT failure and MySQL trigger write failure return no success state; both preserve the prior generation after a new Store connection and repeated migration.
- Enrolled false and true intents both deny new Select/Worker calls without processing metadata. Frozen Context and consolidation receipts remain readable without external calls; ordinary Source/Delivery/Outcome facts survive without new AI queue entries.
- A blocked, valid Worker response used to create a Recollection, receipt and projection after enrollment; both adapters now reject it without publishing those rows.
- Enrollment while the first selection/consolidation Search is blocked prevents later Search lanes, Worker invocation and final Context/Memory publication. Enrollment completes while the external call is still blocked.
- Direct and paginated rebuild document access omit controlled content; acknowledging old UPSERTs permits queued DELETE and unrelated tenant progress.
- A single-connection PostgreSQL pool completes the new checks. Independent first MySQL enrollments no longer deadlock on absent-row gap locks.
- gRPC and Connect expose missing processing context as FailedPrecondition, without controller detail.

## Verification

The affected-package race regression ran against fresh task-owned PostgreSQL 17 and MySQL 8.0.46 containers: **630 test/subtest pass events, 0 failures, 1 skip**. The skip is the separate running-memoryd gRPC smoke because that command supplied database URLs, not a server address. Standalone release verification, which starts memoryd against both engines, also passed after the review fix.

Command: `go test -race ./internal/storage/... ./internal/core/... ./internal/scheduler ./memoryindex/... ./internal/transport/grpc ./internal/transport/connect -count=1 -json` with both test database variables populated. Log SHA-256: `d60c1e1c9bf6bac901e55d329ee6d756afc5e5d03fba25f7204ef5c91a6ac663`.

`make release-gate` passed for implementation `e6b806f` in a standalone clean export, including both running-memoryd database/gRPC probes, Go checks, SDK generation/packages, reference Worker, deployment configuration and offline harness gates. The initial gate log SHA-256 is `dcd5498a3d2effecc678b750aeed470546c2d6558aea9129a3116ed52dd66d1d`.

The fresh read-only review found one P2: canceled request contexts could prevent MySQL named-lock release before a pooled connection was returned. A real two-connection regression reproduced both cancellation and failed-cleanup lock retention. The fix uses an independent 5-second cleanup context and discards the physical connection when release is uncertain. Focused race regressions, the final 630-pass affected-package regression and the complete standalone release gate all passed on the fix. No other blocker was reported; there is no second review pass. Final `make release-gate` exit: **0**; final log SHA-256: `f80644b932c39670c467c67f34da2c781a18cc5920f395b04b4abc7d06a944f2`.

The gate is functional qualification, not a blanket security or live-model approval. Worker had 212 passes / 11 optional live-model skips; Python eval had 570 passes / 2 optional skips. pytest-asyncio emitted its existing fixture-loop deprecation warning. npm audit reported six entries in each TypeScript tooling lockfile (2 moderate, 4 high): all SDK entries are development dependencies; an explicit SDK production-only audit returned zero. Eval's undici/zod are harness runtime dependencies. These tooling updates are deferred, remain known, and are not claimed fixed by this consent change.

## Deliberate limits

No public processing control, source-controller metadata, generation-bound jobs, per-model-call Worker qualification, remote Index publication barrier or applied acknowledgement exists yet. No controlled positive execution path is opened. `StageProcessingControl` is trusted process-local storage authority, not an authentication boundary. Old independent callers remain available only while unregistered. New processing metadata must never treat a missing controller as permission or use legacy mode for enrolled controllers.

Semantic lookup discovery now releases its database transaction before external I/O, then rehydrates authoritative inputs under repeatable read. Concurrent first Select calls may duplicate disposable lookup queries, while committed result identity and zero-egress frozen replay remain stable. External egress and real provider performance are not measured by this local qualification.
