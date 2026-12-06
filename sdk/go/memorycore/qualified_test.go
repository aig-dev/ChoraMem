package memorycore

import (
	"context"
	"errors"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
)

type qualifiedProbe struct {
	*fakeRPC
	calls int
	empty bool
}

func (probe *qualifiedProbe) reject() error {
	probe.calls++
	if probe.empty {
		return nil
	}
	return status.Error(codes.Unimplemented, "qualified protocol absent")
}
func (probe *qualifiedProbe) ObserveSourceEventQualified(context.Context, *memoryv1.ObserveSourceEventQualifiedRequest, ...grpc.CallOption) (*memoryv1.ObserveSourceEventQualifiedResponse, error) {
	return nil, probe.reject()
}
func (probe *qualifiedProbe) SelectMemoryQualified(context.Context, *memoryv1.SelectMemoryQualifiedRequest, ...grpc.CallOption) (*memoryv1.SelectMemoryQualifiedResponse, error) {
	return nil, probe.reject()
}
func (probe *qualifiedProbe) RecordMemoryDeliveryQualified(context.Context, *memoryv1.RecordMemoryDeliveryQualifiedRequest, ...grpc.CallOption) (*memoryv1.RecordMemoryDeliveryQualifiedResponse, error) {
	return nil, probe.reject()
}
func (probe *qualifiedProbe) ReportOutcomeQualified(context.Context, *memoryv1.ReportOutcomeQualifiedRequest, ...grpc.CallOption) (*memoryv1.ReportOutcomeQualifiedResponse, error) {
	return nil, probe.reject()
}
func TestLifecycleAlwaysUsesQualifiedRPCWithoutFallback(t *testing.T) {
	for _, empty := range []bool{false, true} {
		rpc := &qualifiedProbe{fakeRPC: &fakeRPC{}, empty: empty}
		client, err := New(rpc, Config{TokenProvider: staticToken("token")})
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		scope := &memoryv1.MemoryScope{TenantRef: "tenant"}
		for _, call := range []func() error{
			func() error {
				_, err := client.ObserveSourceEvent(ctx, &memoryv1.ObserveSourceEventRequest{SourceEvent: &memoryv1.SourceEvent{Scope: scope}})
				return err
			},
			func() error {
				_, err := client.SelectMemory(ctx, &memoryv1.SelectMemoryRequest{Scope: scope})
				return err
			},
			func() error {
				_, err := client.RecordMemoryDelivery(ctx, &memoryv1.MemoryDeliveryReceipt{Scope: scope})
				return err
			},
			func() error {
				_, err := client.ReportOutcome(ctx, &memoryv1.ReportOutcomeRequest{Scope: scope})
				return err
			},
		} {
			err := call()
			if !empty && status.Code(err) != codes.Unimplemented {
				t.Fatalf("old server did not fail closed: %v", err)
			}
			if empty && (err == nil || errors.Is(err, context.Canceled)) {
				t.Fatalf("empty qualified success accepted: %v", err)
			}
		}
		if rpc.calls != 4 || rpc.fakeRPC.totalCalls() != 0 {
			t.Fatalf("qualified=%d legacy=%d", rpc.calls, rpc.fakeRPC.totalCalls())
		}
	}
}
