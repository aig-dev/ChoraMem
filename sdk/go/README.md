# Go SDK

`SourceEvent.Constitution` 与 Outcome 的可选快照应使用与本轮 Select 相同的外生 Agent
角色版本/正文；nil 保持旧调用兼容。来源快照不可变，后台只读，不是用户档案或 Basis。

The Go SDK is a thin client for the generated `memory.v1.MemoryCore` RPCs:

1. `ObserveSourceEvent`
2. `SelectMemory`
3. `ReplayMemoryContext` (read-only frozen Context)
4. `RecordMemoryDelivery`
5. `ReportOutcome`
6. `SetProcessingControl`
7. `GetProcessingControl`
8. `CheckProcessing`
9. `CheckProcessingAttempt`

It owns no Memory state machine. Requests and responses remain the generated protobuf types.

## Owned connection

`Dial` owns its gRPC connection. The caller supplies transport credentials explicitly and a token provider that receives the exact request `tenant_ref` on every call.

```go
transportCredentials := credentials.NewTLS(&tls.Config{
    MinVersion: tls.VersionTLS12,
    ServerName: "memory.example.com",
})
client, err := memorycore.Dial(ctx, memorycore.Config{
    Endpoint:             "memory.example.com:443",
    DefaultTimeout:       5 * time.Second,
    TransportCredentials: transportCredentials,
    TokenProvider: memorycore.TokenProviderFunc(func(ctx context.Context, tenantRef string) (string, error) {
        return signer.TokenForTenant(ctx, tenantRef)
    }),
})
if err != nil {
    return err
}
defer client.Close()

scope := &memoryv1.MemoryScope{
    Kind:       memoryv1.MemoryScopeKind_MEMORY_SCOPE_KIND_AGENT,
    TenantRef:  "tenant-1",
    AgentRef:   "agent-1",
    SessionRef: "session-1",
}
_, err = client.ObserveSourceEvent(ctx, &memoryv1.ObserveSourceEventRequest{
    IdempotencyKey: "observe-situation-1",
    SourceEvent: &memoryv1.SourceEvent{
        Scope: scope, SourceRef: "source-1", Text: "current situation",
        ActorKind: memoryv1.SourceActorKind_SOURCE_ACTOR_KIND_USER, ActorRef: "user-1",
    },
    EpisodeBinding: &memoryv1.EpisodeBinding{
        RunRef: "run-1", SourceGroupRef: "group-1",
        Role: memoryv1.EpisodeSourceRole_EPISODE_SOURCE_ROLE_SITUATION,
    },
})
if err != nil {
    return err
}

memoryContext, err := client.SelectMemory(ctx, &memoryv1.SelectMemoryRequest{
    Scope: scope, RunRef: "run-1", SituationSourceEventRefs: []string{"source-1"},
})
if err != nil {
    return err
}

ack, err := client.RecordMemoryDelivery(ctx, &memoryv1.MemoryDeliveryReceipt{
    IdempotencyKey: "delivery-1", Scope: scope, RunRef: "run-1",
    MemoryContextRef: memoryContext.GetContextRef(),
    DeliveredMemoryRefs: []string{"memory-ref-actually-injected"},
})
if err != nil {
    return err
}

_, err = client.ReportOutcome(ctx, &memoryv1.ReportOutcomeRequest{
    IdempotencyKey: "outcome-1", Scope: scope, RunRef: "run-1", SourceGroupRef: "group-1",
    SourceRef: "outcome-source-1", Text: "observed result",
    ActorKind: memoryv1.SourceActorKind_SOURCE_ACTOR_KIND_USER, ActorRef: "user-1",
    DeliveryReceiptRefs: []string{ack.GetReceiptRef()}, RelatedSourceEventRefs: []string{"source-1"},
})
```

The default deadline is applied to token acquisition and the RPC without replacing a shorter caller deadline. The SDK writes exactly one `authorization: Bearer <token>` metadata value.

## Caller-owned transport

Tests and custom transports can inject the generated client directly:

```go
client, err := memorycore.New(generatedClient, memorycore.Config{TokenProvider: provider})
```

`Close` is an idempotent no-op for an injected client or a client created with `NewFromConnection`; callers retain that transport's lifecycle.

`ReplayMemoryContext` uses `SelectMemoryRequest` with no Constitution and the original exact scope/run, ordered source refs and evidence budget. It restores only an existing frozen Context, including its historical Constitution; missing Contexts return NotFound and changed requests conflict. Deploy a compatible Core before clients that need this recovery.

## Processing control

Set/GetProcessingControl use the exact `controller_ref` as the token-provider tenant;
CheckProcessing and CheckProcessingAttempt use `tenant_ref`. The latter also requires the actual HTTP origin and never falls back to a source-only check. Python exposes the corresponding snake_case methods,
TypeScript lowerCamelCase, and Go the generated method names. All preserve the normal
bounded deadline and per-call authentication. A checker-only credential cannot change
controls or submit lifecycle facts.

A successful Set response acknowledges this intent only when its controller, generation,
enabled value and applied generation match. Get with no state means unregistered, not
permission. Check success must not be cached or reused across external attempts.
Controlled lifecycle execution is still being implemented; enrollment currently closes
legacy processing. See the repository's `docs/processing-control.zh-CN.md` for the
source-authority contract and deployment boundary.


The four lifecycle client methods now always call the dedicated `*Qualified`
RPCs (also for unregistered standalone callers). Upgrade Core first; there is
no fallback on Unimplemented and empty envelopes are errors. SourceEvent and
Outcome accept immutable `provenance` and initial `processing`; MemoryContext
returns its frozen `processing`. Reading or replaying it does not authorize a
new provider attempt. The caller owns complete source attribution and fresh
per-attempt qualification. The OpenAI Agents and Vercel AI example Harnesses
currently reject controlled Contexts because they do not own provider retries.
See `docs/processing-control.zh-CN.md` for the storage and regrant contract.
