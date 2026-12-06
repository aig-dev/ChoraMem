package memorycore

import (
	"context"
	"errors"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"reflect"
	"testing"
	"time"
)

type processingRPC struct {
	memoryv1.MemoryCoreClient
	calls    []any
	contexts []context.Context
}

func (r *processingRPC) SetProcessingControl(ctx context.Context, q *memoryv1.SetProcessingControlRequest, _ ...grpc.CallOption) (*memoryv1.SetProcessingControlResponse, error) {
	r.calls = append(r.calls, q)
	r.contexts = append(r.contexts, ctx)
	return &memoryv1.SetProcessingControlResponse{}, nil
}
func (r *processingRPC) GetProcessingControl(ctx context.Context, q *memoryv1.GetProcessingControlRequest, _ ...grpc.CallOption) (*memoryv1.GetProcessingControlResponse, error) {
	r.calls = append(r.calls, q)
	r.contexts = append(r.contexts, ctx)
	return &memoryv1.GetProcessingControlResponse{}, nil
}
func (r *processingRPC) CheckProcessing(ctx context.Context, q *memoryv1.CheckProcessingRequest, _ ...grpc.CallOption) (*memoryv1.CheckProcessingResponse, error) {
	r.calls = append(r.calls, q)
	r.contexts = append(r.contexts, ctx)
	return &memoryv1.CheckProcessingResponse{}, nil
}
func (r *processingRPC) CheckProcessingAttempt(ctx context.Context, q *memoryv1.CheckProcessingAttemptRequest, _ ...grpc.CallOption) (*memoryv1.CheckProcessingAttemptResponse, error) {
	r.calls = append(r.calls, q)
	r.contexts = append(r.contexts, ctx)
	return &memoryv1.CheckProcessingAttemptResponse{}, nil
}
func TestProcessingSDKUsesExactControllerOrTenantWithBoundedAuth(t *testing.T) {
	rpc := &processingRPC{}
	var tenants []string
	client, err := New(rpc, Config{DefaultTimeout: time.Second, TokenProvider: TokenProviderFunc(func(_ context.Context, tenant string) (string, error) {
		tenants = append(tenants, tenant)
		return "token:" + tenant, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	set := &memoryv1.SetProcessingControlRequest{Control: &processingv1.Control{ControllerRef: "owner-a", Generation: 7, Enabled: true}}
	get := &memoryv1.GetProcessingControlRequest{ControllerRef: "owner-b"}
	check := &memoryv1.CheckProcessingRequest{TenantRef: "requester", Purpose: "memory.select"}
	attempt := &memoryv1.CheckProcessingAttemptRequest{TenantRef: "requester", Purpose: "memory.consolidation", Origin: "https://model.example"}
	if _, err := client.SetProcessingControl(ctx, set); err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetProcessingControl(ctx, get); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CheckProcessing(ctx, check); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CheckProcessingAttempt(ctx, attempt); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tenants, []string{"owner-a", "owner-b", "requester", "requester"}) || !reflect.DeepEqual(rpc.calls, []any{set, get, check, attempt}) {
		t.Fatalf("routing: %v %v", tenants, rpc.calls)
	}
	for i, ctx := range rpc.contexts {
		md, _ := metadata.FromOutgoingContext(ctx)
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > time.Second || md.Get("authorization")[0] != "Bearer token:"+tenants[i] {
			t.Fatal("missing bounded per-request auth")
		}
	}
	for _, call := range []func() error{
		func() error { _, err := client.SetProcessingControl(ctx, nil); return err },
		func() error {
			_, err := client.SetProcessingControl(ctx, &memoryv1.SetProcessingControlRequest{})
			return err
		},
		func() error { _, err := client.GetProcessingControl(ctx, nil); return err },
		func() error { _, err := client.CheckProcessing(ctx, &memoryv1.CheckProcessingRequest{}); return err },
		func() error {
			_, err := client.CheckProcessingAttempt(ctx, &memoryv1.CheckProcessingAttemptRequest{})
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("missing tenant: %v", err)
		}
	}
	if len(rpc.calls) != 4 || len(tenants) != 4 {
		t.Fatal("invalid request used a token or RPC")
	}
}
