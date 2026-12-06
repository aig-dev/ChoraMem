# Qualified MemoryIndex contract and publication boundary

2026-12-06; partial execution milestone, not a completed controlled Memory lifecycle.

Shared `processing.v1`/Go values separate source provenance from operation generations. Index Search/Upsert now use dedicated qualified RPC methods and never fall back to old servers. Responses remain ordered kind/ref candidates. ApplyProcessingControl validates the returned controller and monotonic generation. Legacy independent eval calls use the new methods without a snapshot; the eval provider rejects controlled input.

The Chorai pgvector sidecar implements the receiving generation barrier and per-HTTP embedding qualification. Its real PostgreSQL, HTTP and gRPC tests pass (71 tests plus 3 subtests), including another OS process revoking while the first waits for embedding, cross-controller sources, regrant/restart, legacy enrollment and an actual OpenAI SDK wrapped-denial regression. Its trusted source qualifier is still unconfigured in production; controlled requests therefore deny.

Core verification: `go test -race -count=1 ./...` passed with the private PostgreSQL integration URL set. MySQL integration and the running-memoryd smoke were not enabled in this command. `make proto-lint proto-check` passed. Affected Python eval tests: 8 passed, 2 optional actual-model-cache tests skipped. Existing pytest-asyncio configuration deprecation remains. Logs are under `/private/tmp/controlled-memory-20261206/` (`core-task1-race.log`, `proto-task1-final.log`, `eval-qualified-protocol-final.log`).

No Core applied acknowledgment, public control method, durable source/job generations or guarded Worker execution is implemented by this milestone. Those remain subsequent work; the parent release goal stays active. Full clean-export release gate and final review are required before publishing the completed change set.
