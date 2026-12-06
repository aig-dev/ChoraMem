package contracttest

import (
	"connectrpc.com/connect"
	"context"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	"github.com/aig-dev/ChoraMem/gen/memory/v1/memoryv1connect"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/transport/auth"
	memoryconnect "github.com/aig-dev/ChoraMem/internal/transport/connect"
	memorygrpc "github.com/aig-dev/ChoraMem/internal/transport/grpc"
	"github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func RunProcessingLifecycleRPC(t *testing.T, factory ControlledFactory) {
	t.Helper()
	for _, transport := range []string{"grpc", "connect"} {
		t.Run("qualified_lifecycle_"+transport, func(t *testing.T) {
			var calls atomic.Int32
			qualifier := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error { calls.Add(1); return nil })
			store := factory(t, nil, qualifier)
			t.Cleanup(store.Close)
			ctx := testContext(t)
			if err := store.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			for _, ref := range []string{"owner", "source-owner"} {
				setQualifiedControl(t, ctx, store, qualifier, ref, 1, true)
			}
			interceptor, err := auth.NewBearerAuthenticator(auth.VerifyFunc(func(_ context.Context, token string) (auth.Identity, error) {
				if token != "owner" && token != "source-owner" {
					return auth.Identity{}, auth.ErrUnauthenticated
				}
				return auth.Identity{TenantRef: token}, nil
			}), auth.WithProcessingCheckerToken("checker-read-only"))
			if err != nil {
				t.Fatal(err)
			}
			shared := memorygrpc.NewServer(store, memorygrpc.WithProcessingService(controlservice.NewService(store, nil, qualifier)))
			listener := bufconn.Listen(1024 * 1024)
			gs := grpc.NewServer(grpc.UnaryInterceptor(interceptor.GRPCUnaryServerInterceptor()))
			memoryv1.RegisterMemoryCoreServer(gs, shared)
			go func() { _ = gs.Serve(listener) }()
			t.Cleanup(gs.Stop)
			conn, err := grpc.NewClient("passthrough:///qualified-lifecycle", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			gc := memoryv1.NewMemoryCoreClient(conn)
			_, handler := memoryv1connect.NewMemoryCoreHandler(memoryconnect.NewServer(shared), connect.WithInterceptors(interceptor.ConnectInterceptor()))
			hs := httptest.NewServer(handler)
			t.Cleanup(hs.Close)
			hc := memoryv1connect.NewMemoryCoreClient(hs.Client(), hs.URL)
			token := "owner"
			bearer := func() context.Context {
				return metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+token))
			}
			observe := func(request *memoryv1.ObserveSourceEventRequest) (*memoryv1.SourceEventReceipt, error) {
				input := &memoryv1.ObserveSourceEventQualifiedRequest{Request: request}
				if transport == "grpc" {
					response, err := gc.ObserveSourceEventQualified(bearer(), input)
					return response.GetReceipt(), err
				}
				response, err := hc.ObserveSourceEventQualified(ctx, qualifiedConnectRequest(input, token))
				if err != nil {
					return nil, err
				}
				return response.Msg.GetReceipt(), nil
			}
			selectMemory := func(request *memoryv1.SelectMemoryRequest) (*memoryv1.MemoryContext, error) {
				input := &memoryv1.SelectMemoryQualifiedRequest{Request: request}
				if transport == "grpc" {
					response, err := gc.SelectMemoryQualified(bearer(), input)
					return response.GetContext(), err
				}
				response, err := hc.SelectMemoryQualified(ctx, qualifiedConnectRequest(input, token))
				if err != nil {
					return nil, err
				}
				return response.Msg.GetContext(), nil
			}
			delivery := func(request *memoryv1.MemoryDeliveryReceipt) (*memoryv1.ReceiptAck, error) {
				input := &memoryv1.RecordMemoryDeliveryQualifiedRequest{Request: request}
				if transport == "grpc" {
					response, err := gc.RecordMemoryDeliveryQualified(bearer(), input)
					return response.GetReceipt(), err
				}
				response, err := hc.RecordMemoryDeliveryQualified(ctx, qualifiedConnectRequest(input, token))
				if err != nil {
					return nil, err
				}
				return response.Msg.GetReceipt(), nil
			}
			outcome := func(request *memoryv1.ReportOutcomeRequest) (*memoryv1.OutcomeReceipt, error) {
				input := &memoryv1.ReportOutcomeQualifiedRequest{Request: request}
				if transport == "grpc" {
					response, err := gc.ReportOutcomeQualified(bearer(), input)
					return response.GetReceipt(), err
				}
				response, err := hc.ReportOutcomeQualified(ctx, qualifiedConnectRequest(input, token))
				if err != nil {
					return nil, err
				}
				return response.Msg.GetReceipt(), nil
			}
			scope := &memoryv1.MemoryScope{Kind: memoryv1.MemoryScopeKind_MEMORY_SCOPE_KIND_AGENT, TenantRef: "owner", AgentRef: "agent", SessionRef: "session"}
			baseline := &memoryv1.Constitution{MemoryRef: "baseline", Text: "honest public role"}
			snapshot := func(ref string) *processingv1.Snapshot {
				return &processingv1.Snapshot{RequesterRef: "owner", Grants: []*processingv1.Grant{{ControllerRef: "owner", Generation: 1}, {ControllerRef: "source-owner", Generation: 1}}, Sources: []*processingv1.Source{{ControllerRef: "source-owner", SourceRef: "physical:" + ref}}}
			}
			event := func(ref string, kind memoryv1.SourceActorKind, actor string) *memoryv1.SourceEvent {
				processing := snapshot(ref)
				return &memoryv1.SourceEvent{Scope: scope, SourceRef: ref, ActorKind: kind, ActorRef: actor, Text: "recorded input", Constitution: baseline, Provenance: processing.Sources, Processing: processing}
			}
			request := &memoryv1.ObserveSourceEventRequest{IdempotencyKey: "situation", SourceEvent: event("situation", memoryv1.SourceActorKind_SOURCE_ACTOR_KIND_USER, "source-owner"), EpisodeBinding: &memoryv1.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: memoryv1.EpisodeSourceRole_EPISODE_SOURCE_ROLE_SITUATION}}
			if receipt, err := observe(request); err != nil || receipt.GetSourceEventRef() != "situation" {
				t.Fatalf("qualified intake: %v %v", receipt, err)
			}
			selectionRequest := &memoryv1.SelectMemoryRequest{Scope: scope, RunRef: "run", SituationSourceEventRefs: []string{"situation"}, Constitution: baseline}
			memory, err := selectMemory(selectionRequest)
			if err != nil || !proto.Equal(memory.GetProcessing(), snapshot("situation")) {
				t.Fatalf("qualified Context lost source metadata: %v %v", memory, err)
			}
			delivered, err := delivery(&memoryv1.MemoryDeliveryReceipt{IdempotencyKey: "delivery", Scope: scope, RunRef: "run", MemoryContextRef: memory.GetContextRef(), DeliveredMemoryRefs: []string{"baseline"}})
			if err != nil || delivered.GetReceiptRef() == "" {
				t.Fatalf("qualified delivery: %v %v", delivered, err)
			}
			act, err := observe(&memoryv1.ObserveSourceEventRequest{IdempotencyKey: "act", SourceEvent: event("act", memoryv1.SourceActorKind_SOURCE_ACTOR_KIND_AGENT, "agent"), EpisodeBinding: &memoryv1.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: memoryv1.EpisodeSourceRole_EPISODE_SOURCE_ROLE_AGENT_ACT}})
			if err != nil || act.GetEpisodeRef() == "" {
				t.Fatalf("qualified act: %v %v", act, err)
			}
			outcomeRequest := &memoryv1.ReportOutcomeRequest{IdempotencyKey: "outcome", Scope: scope, RunRef: "run", SourceGroupRef: "group", Text: "recorded result", SourceRef: "outcome", ActorKind: memoryv1.SourceActorKind_SOURCE_ACTOR_KIND_USER, ActorRef: "source-owner", DeliveryReceiptRefs: []string{delivered.GetReceiptRef()}, RelatedSourceEventRefs: []string{"situation", "act"}, Constitution: baseline, Provenance: snapshot("outcome").Sources, Processing: snapshot("outcome")}
			if receipt, err := outcome(outcomeRequest); err != nil || receipt.GetEpisodeRef() != act.GetEpisodeRef() {
				t.Fatalf("qualified Outcome: %v %v", receipt, err)
			}
			for _, deniedToken := range []string{"source-owner", "checker-read-only"} {
				token = deniedToken
				for _, call := range []func() error{func() error { _, err := observe(request); return err }, func() error { _, err := selectMemory(selectionRequest); return err }, func() error { _, err := delivery(&memoryv1.MemoryDeliveryReceipt{Scope: scope}); return err }, func() error { _, err := outcome(outcomeRequest); return err }} {
					err := call()
					if transport == "grpc" && status.Code(err) != codes.PermissionDenied || transport == "connect" && connect.CodeOf(err) != connect.CodePermissionDenied {
						t.Fatalf("qualified authority %s: %v", deniedToken, err)
					}
				}
			}
			token = "owner"
			if _, err := gc.SelectMemory(bearer(), selectionRequest); status.Code(err) != codes.FailedPrecondition {
				t.Fatalf("legacy Select accepted controlled processing: %v", err)
			}
			if _, err := gc.ObserveSourceEvent(bearer(), request); status.Code(err) != codes.FailedPrecondition {
				t.Fatalf("legacy intake accepted qualified payload: %v", err)
			}
			setQualifiedControl(t, ctx, store, qualifier, "source-owner", 2, false)
			before := calls.Load()
			replay, err := selectMemory(selectionRequest)
			if err != nil || !proto.Equal(memory, replay) || before != calls.Load() {
				t.Fatalf("qualified frozen replay: %v %v", replay, err)
			}
			ordinary := event("ordinary", memoryv1.SourceActorKind_SOURCE_ACTOR_KIND_USER, "source-owner")
			ordinary.Processing = nil
			if _, err := observe(&memoryv1.ObserveSourceEventRequest{IdempotencyKey: "ordinary", SourceEvent: ordinary}); err != nil {
				t.Fatalf("ordinary facts with AI revoked: %v", err)
			}
		})
	}
}
func qualifiedConnectRequest[T any](value *T, token string) *connect.Request[T] {
	request := connect.NewRequest(value)
	request.Header().Set("Authorization", "Bearer "+token)
	return request
}
