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

The affected-package race regression ran against fresh task-owned PostgreSQL 17 and MySQL 8.0.46 containers: **626 test/subtest pass events, 0 failures, 1 skip**. The skip is the separate running-memoryd gRPC smoke because that command supplied database URLs, not a server address. Required standalone release verification, which starts memoryd against both engines, is recorded below when finished.

Command: `go test -race ./internal/storage/... ./internal/core/... ./internal/scheduler ./memoryindex/... ./internal/transport/grpc ./internal/transport/connect -count=1 -json` with both test database variables populated. Log SHA-256: `2d2b79981ae1cc7d3f789b257c949c656bf892d46544508152f4bd60b9418136`.

`make release-gate`: pending at this evidence draft. Independent final review: pending. This draft is not release approval.

## Deliberate limits

No public processing control, source-controller metadata, generation-bound jobs, per-model-call Worker qualification, remote Index publication barrier or applied acknowledgement exists yet. No controlled positive execution path is opened. `StageProcessingControl` is trusted process-local storage authority, not an authentication boundary. Old independent callers remain available only while unregistered. New processing metadata must never treat a missing controller as permission or use legacy mode for enrolled controllers.

Semantic lookup discovery now releases its database transaction before external I/O, then rehydrates authoritative inputs under repeatable read. Concurrent first Select calls may duplicate disposable lookup queries, while committed result identity and zero-egress frozen replay remain stable. External egress and real provider performance are not measured by this local qualification.
