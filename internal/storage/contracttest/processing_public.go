package contracttest

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	"github.com/aig-dev/ChoraMem/gen/memory/v1/memoryv1connect"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/transport/auth"
	memoryconnect "github.com/aig-dev/ChoraMem/internal/transport/connect"
	memorygrpc "github.com/aig-dev/ChoraMem/internal/transport/grpc"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type processingBarrier struct {
	memoryindex.Index
	apply func(context.Context, processing.Control) (processing.Control, error)
}

func (b processingBarrier) ApplyProcessingControl(ctx context.Context, c processing.Control) (processing.Control, error) {
	return b.apply(ctx, c)
}

// RunProcessingPublic verifies real transport authentication and real database
// state together, using a counter authority and a controllable remote barrier.
func RunProcessingPublic(t *testing.T, factory Factory) {
	t.Helper()
	t.Run("grpc_connect_control_and_read_only_qualification", func(t *testing.T) {
		store := migratedStore(t, factory)
		var failed, deny atomic.Bool
		var qualified atomic.Int32
		barrier := processingBarrier{apply: func(ctx context.Context, c processing.Control) (processing.Control, error) {
			if failed.Load() {
				return processing.Control{}, errors.New("private provider details")
			}
			return c, nil
		}}
		service := controlservice.NewService(store, barrier, controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error {
			qualified.Add(1)
			if deny.Load() {
				return processing.ErrDenied
			}
			return nil
		}))
		interceptor, err := auth.NewBearerAuthenticator(auth.VerifyFunc(func(_ context.Context, token string) (auth.Identity, error) {
			if token != "owner" && token != "source" {
				return auth.Identity{}, auth.ErrUnauthenticated
			}
			return auth.Identity{TenantRef: token}, nil
		}), auth.WithProcessingCheckerToken("only-read-checks"))
		if err != nil {
			t.Fatal(err)
		}
		shared := memorygrpc.NewServer(store, memorygrpc.WithProcessingService(service))
		listener := bufconn.Listen(1024 * 1024)
		gs := grpc.NewServer(grpc.UnaryInterceptor(interceptor.GRPCUnaryServerInterceptor()))
		memoryv1.RegisterMemoryCoreServer(gs, shared)
		go func() { _ = gs.Serve(listener) }()
		t.Cleanup(gs.Stop)
		conn, err := grpc.NewClient("passthrough:///processing", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		gc := memoryv1.NewMemoryCoreClient(conn)
		_, handler := memoryv1connect.NewMemoryCoreHandler(memoryconnect.NewServer(shared), connect.WithInterceptors(interceptor.ConnectInterceptor()))
		hs := httptest.NewServer(handler)
		t.Cleanup(hs.Close)
		hc := memoryv1connect.NewMemoryCoreClient(hs.Client(), hs.URL)
		ctx := testContext(t)
		bearer := func(token string) context.Context {
			return metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+token))
		}
		set := func(token, ref string, g uint64, enabled bool) (*memoryv1.SetProcessingControlResponse, error) {
			return gc.SetProcessingControl(bearer(token), &memoryv1.SetProcessingControlRequest{Control: &processingv1.Control{ControllerRef: ref, Generation: g, Enabled: enabled}})
		}
		check := &memoryv1.CheckProcessingRequest{TenantRef: "owner", Purpose: string(processing.PurposeIndexSearch)}
		bothCheck := func(token string, want codes.Code) {
			t.Helper()
			_, ge := gc.CheckProcessing(bearer(token), check)
			req := connect.NewRequest(check)
			req.Header().Set("Authorization", "Bearer "+token)
			_, he := hc.CheckProcessing(ctx, req)
			if status.Code(ge) != want || (want == codes.OK && he != nil) || (want != codes.OK && int(connect.CodeOf(he)) != int(want)) {
				t.Fatalf("check codes: grpc=%v connect=%v want=%v", ge, he, want)
			}
		}
		bothCheck("only-read-checks", codes.OK) // independent legacy, before enrollment
		absent, err := gc.GetProcessingControl(bearer("owner"), &memoryv1.GetProcessingControlRequest{ControllerRef: "owner"})
		if err != nil || absent.GetState() != nil {
			t.Fatalf("absent: %v %v", absent, err)
		}
		for _, token := range []string{"source", "only-read-checks", "invalid"} {
			want := codes.PermissionDenied
			if token == "invalid" {
				want = codes.Unauthenticated
			}
			_, err := set(token, "owner", 1, true)
			if status.Code(err) != want {
				t.Fatalf("set auth %q: %v", token, err)
			}
			req := connect.NewRequest(&memoryv1.SetProcessingControlRequest{Control: &processingv1.Control{ControllerRef: "owner", Generation: 1, Enabled: true}})
			req.Header().Set("Authorization", "Bearer "+token)
			_, err = hc.SetProcessingControl(ctx, req)
			if int(connect.CodeOf(err)) != int(want) {
				t.Fatalf("connect set auth: %v", err)
			}
			get := connect.NewRequest(&memoryv1.GetProcessingControlRequest{ControllerRef: "owner"})
			get.Header().Set("Authorization", "Bearer "+token)
			_, err = hc.GetProcessingControl(ctx, get)
			if int(connect.CodeOf(err)) != int(want) {
				t.Fatalf("get auth: %v", err)
			}
		}
		failed.Store(true)
		if _, err := set("owner", "owner", 1, true); status.Code(err) != codes.Unavailable {
			t.Fatalf("failed index: %v", err)
		}
		pending, err := gc.GetProcessingControl(bearer("owner"), &memoryv1.GetProcessingControlRequest{ControllerRef: "owner"})
		if err != nil || pending.GetState().GetAppliedGeneration() != 0 || pending.GetState().GetControl().GetGeneration() != 1 {
			t.Fatalf("pending: %v %v", pending, err)
		}
		bothCheck("only-read-checks", codes.FailedPrecondition)
		check.Processing = &processingv1.Snapshot{RequesterRef: "owner", Grants: []*processingv1.Grant{{ControllerRef: "owner", Generation: 1}, {ControllerRef: "source", Generation: 1}}, Sources: []*processingv1.Source{{ControllerRef: "source", SourceRef: "source:item"}}}
		bothCheck("only-read-checks", codes.FailedPrecondition)
		if qualified.Load() != 0 {
			t.Fatal("pending control reached external authority")
		}
		failed.Store(false)
		for _, ref := range []string{"owner", "source"} {
			v, err := set(ref, ref, 1, true)
			if err != nil || v.GetState().GetAppliedGeneration() != 1 {
				t.Fatalf("set %s: %v %v", ref, v, err)
			}
		}
		bothCheck("owner", codes.OK)
		bothCheck("only-read-checks", codes.OK)
		bothCheck("source", codes.PermissionDenied)
		if qualified.Load() != 4 {
			t.Fatalf("fresh authority checks=%d", qualified.Load())
		}
		deny.Store(true)
		bothCheck("only-read-checks", codes.FailedPrecondition)
		deny.Store(false)
		// The read-only service credential cannot mutate ordinary lifecycle facts either.
		_, err = gc.ObserveSourceEvent(bearer("only-read-checks"), &memoryv1.ObserveSourceEventRequest{})
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("checker write: %v", err)
		}
		req := connect.NewRequest(&memoryv1.ObserveSourceEventRequest{})
		req.Header().Set("Authorization", "Bearer only-read-checks")
		_, err = hc.ObserveSourceEvent(ctx, req)
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("connect checker write: %v", err)
		}
		revoke := connect.NewRequest(&memoryv1.SetProcessingControlRequest{Control: &processingv1.Control{ControllerRef: "source", Generation: 2, Enabled: false}})
		revoke.Header().Set("Authorization", "Bearer source")
		r, err := hc.SetProcessingControl(ctx, revoke)
		if err != nil || r.Msg.GetState().GetAppliedGeneration() != 2 {
			t.Fatalf("revoke: %v %v", r, err)
		}
		bothCheck("only-read-checks", codes.FailedPrecondition)
		if _, err := set("source", "source", 3, true); err != nil {
			t.Fatal(err)
		}
		bothCheck("only-read-checks", codes.FailedPrecondition) // regrant never refreshes old operation
		check.Processing.Grants[1].Generation = 3
		bothCheck("only-read-checks", codes.OK)
		check.Purpose = "unknown"
		bothCheck("only-read-checks", codes.InvalidArgument)
	})
	t.Run("source_authority_holds_no_lock_and_cannot_reuse_precheck", func(t *testing.T) {
		store := migratedStore(t, factory)
		ctx, cancel := context.WithTimeout(testContext(t), 3*time.Second)
		defer cancel()
		first := processing.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
		service := controlservice.NewService(store, nil, controlservice.QualifierFunc(func(_ context.Context, _ processing.Purpose, _ processing.Snapshot) error {
			_, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: "owner", Generation: 2})
			return err
		}))
		if _, err := service.Set(ctx, first); err != nil {
			t.Fatal(err)
		}
		snapshot := processing.Snapshot{RequesterRef: "owner", Grants: []processing.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []processing.Source{{ControllerRef: "owner", SourceRef: "input"}}}
		if err := service.Check(ctx, "owner", processing.PurposeConsolidation, &snapshot); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("authority callback failed or stale precheck allowed: %v", err)
		}
	})
	t.Run("external_barrier_holds_no_controller_lock_and_cannot_confirm_newer_intent", func(t *testing.T) {
		store := migratedStore(t, factory)
		ctx := testContext(t)
		first := processing.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
		second := processing.Control{ControllerRef: "owner", Generation: 2}
		barrier := processingBarrier{apply: func(_ context.Context, c processing.Control) (processing.Control, error) {
			separate, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if _, err := store.StageProcessingControl(separate, second); err != nil {
				return processing.Control{}, err
			}
			return c, nil
		}}
		allow := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error { return nil })
		s := controlservice.NewService(store, barrier, allow)
		state, err := s.Set(ctx, first)
		if err != nil || state.Control != second || state.AppliedGeneration != 0 {
			t.Fatalf("racing intent: %+v %v", state, err)
		}
		// New service instance retries the durable latest intent after the old response was lost.
		restarted := controlservice.NewService(store, processingBarrier{apply: func(_ context.Context, c processing.Control) (processing.Control, error) { return c, nil }}, allow)
		state, err = restarted.Set(ctx, second)
		if err != nil || state.AppliedGeneration != 2 {
			t.Fatalf("recover: %+v %v", state, err)
		}
		state, err = restarted.Set(ctx, first)
		if err != nil || state.Control != second || state.AppliedGeneration != 2 {
			t.Fatalf("late retry: %+v %v", state, err)
		}
	})
}
