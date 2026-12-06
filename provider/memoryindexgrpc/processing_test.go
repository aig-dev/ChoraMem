package memoryindexgrpc

import (
	"context"
	"testing"

	memoryindexv1 "github.com/aig-dev/ChoraMem/gen/memoryindex/v1"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type qualifiedClient struct {
	memoryindexv1.MemoryIndexClient
	query        *memoryindexv1.SearchQualifiedRequest
	docs         *memoryindexv1.UpsertQualifiedRequest
	control      *memoryindexv1.ApplyProcessingControlRequest
	legacy       int
	unavailable  bool
	wrongControl bool
}

func (c *qualifiedClient) Search(context.Context, *memoryindexv1.SearchRequest, ...grpc.CallOption) (*memoryindexv1.SearchResponse, error) {
	c.legacy++
	return &memoryindexv1.SearchResponse{}, nil
}
func (c *qualifiedClient) Upsert(context.Context, *memoryindexv1.UpsertRequest, ...grpc.CallOption) (*memoryindexv1.UpsertResponse, error) {
	c.legacy++
	return &memoryindexv1.UpsertResponse{}, nil
}
func (c *qualifiedClient) SearchQualified(_ context.Context, r *memoryindexv1.SearchQualifiedRequest, _ ...grpc.CallOption) (*memoryindexv1.SearchQualifiedResponse, error) {
	c.query = r
	if c.unavailable {
		return nil, status.Error(codes.Unimplemented, "old server")
	}
	return &memoryindexv1.SearchQualifiedResponse{}, nil
}
func (c *qualifiedClient) UpsertQualified(_ context.Context, r *memoryindexv1.UpsertQualifiedRequest, _ ...grpc.CallOption) (*memoryindexv1.UpsertQualifiedResponse, error) {
	c.docs = r
	if c.unavailable {
		return nil, status.Error(codes.Unimplemented, "old server")
	}
	return &memoryindexv1.UpsertQualifiedResponse{}, nil
}
func (c *qualifiedClient) ApplyProcessingControl(_ context.Context, r *memoryindexv1.ApplyProcessingControlRequest, _ ...grpc.CallOption) (*memoryindexv1.ApplyProcessingControlResponse, error) {
	c.control = r
	ref := r.Control.ControllerRef
	if c.wrongControl {
		ref = "another-controller"
	}
	return &memoryindexv1.ApplyProcessingControlResponse{Control: &processingv1.Control{ControllerRef: ref, Generation: r.Control.Generation, Enabled: r.Control.Enabled}}, nil
}
func indexSnapshot() *processing.Snapshot {
	return &processing.Snapshot{RequesterRef: "b", Grants: []processing.Grant{{ControllerRef: "b", Generation: 1}, {ControllerRef: "a", Generation: 2}}, Sources: []processing.Source{{ControllerRef: "a", SourceRef: "asset:version"}}}
}
func TestQualifiedIndexTransmitsWholeSnapshotAndControl(t *testing.T) {
	generated := &qualifiedClient{}
	client := New(generated, Config{})
	q := memoryindex.Query{Scope: memoryindex.Scope{TenantRef: "b", AgentRef: "agent"}, Text: "query", Processing: indexSnapshot()}
	if _, err := client.Search(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if generated.query == nil || len(generated.query.Query.GetProcessing().GetGrants()) != 2 || generated.query.Query.Processing.Sources[0].SourceRef != "asset:version" {
		t.Fatalf("lost metadata: %v", generated.query)
	}
	if err := client.Upsert(context.Background(), []memoryindex.Document{{Kind: memoryindex.KindRecollection, Ref: "v", Scope: q.Scope, Text: "text", Processing: q.Processing}}); err != nil {
		t.Fatal(err)
	}
	if generated.docs == nil || generated.docs.Documents[0].GetProcessing().GetRequesterRef() != "b" {
		t.Fatalf("lost metadata: %v", generated.docs)
	}
	got, err := client.ApplyProcessingControl(context.Background(), processing.Control{ControllerRef: "a", Generation: 3, Enabled: false})
	if err != nil || got.Generation != 3 || got.Enabled {
		t.Fatalf("control=%+v %v", got, err)
	}
	if generated.legacy != 0 {
		t.Fatal("used unqualified RPC")
	}
	generated.wrongControl = true
	if _, err := client.ApplyProcessingControl(context.Background(), processing.Control{ControllerRef: "a", Generation: 3}); err == nil {
		t.Fatal("accepted another controller's acknowledgment")
	}
}
func TestQualifiedIndexNeverFallsBackToOldRPC(t *testing.T) {
	generated := &qualifiedClient{unavailable: true}
	client := New(generated, Config{})
	q := memoryindex.Query{Scope: memoryindex.Scope{TenantRef: "b", AgentRef: "agent"}, Text: "q", Processing: indexSnapshot()}
	if _, err := client.Search(context.Background(), q); status.Code(err) != codes.Unimplemented {
		t.Fatalf("error=%v", err)
	}
	if err := client.Upsert(context.Background(), []memoryindex.Document{{Kind: memoryindex.KindEpisode, Ref: "e", Scope: q.Scope, Text: "text", Processing: q.Processing}}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("error=%v", err)
	}
	if generated.legacy != 0 {
		t.Fatal("old server got unqualified input")
	}
}
