package grpcworker

import (
	"context"
	inferencev1 "github.com/aig-dev/ChoraMem/gen/memory/inference/v1"
	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"testing"
)

type qualifiedClient struct {
	inferencev1.InferenceWorkerClient
	request       *inferencev1.ProcessConsolidationWindowQualifiedRequest
	calls, legacy int
	err           error
}

func (c *qualifiedClient) ProcessConsolidationWindowQualified(_ context.Context, request *inferencev1.ProcessConsolidationWindowQualifiedRequest, _ ...grpc.CallOption) (*inferencev1.ProcessConsolidationWindowQualifiedResponse, error) {
	c.calls++
	c.request = request
	if c.err != nil {
		return nil, c.err
	}
	return &inferencev1.ProcessConsolidationWindowQualifiedResponse{TaggedText: "NO_CHANGE"}, nil
}
func (c *qualifiedClient) ProcessConsolidationWindow(context.Context, *inferencev1.ProcessConsolidationWindowRequest, ...grpc.CallOption) (*inferencev1.TaggedTextResponse, error) {
	c.legacy++
	return &inferencev1.TaggedTextResponse{}, nil
}
func TestQualifiedWorkerPreservesTenantSnapshotAndNeverFallsBack(t *testing.T) {
	snapshot := &processing.Snapshot{RequesterRef: "owner", Grants: []processing.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []processing.Source{{ControllerRef: "owner", SourceRef: "source"}}}
	for _, meta := range []*processing.Snapshot{nil, snapshot} {
		client := &qualifiedClient{}
		request := consolidation.WorkerRequest{TenantRef: "owner", Processing: meta, JobRef: "job", WindowText: "input"}
		got, err := New(client).ProcessConsolidationWindow(context.Background(), request)
		want, _ := processing.ToProto(meta)
		if err != nil || got != "NO_CHANGE" || client.calls != 1 || client.legacy != 0 || client.request.GetTenantRef() != "owner" || !proto.Equal(client.request.GetProcessing(), want) || client.request.GetRequest().GetWindowText() != "input" {
			t.Fatalf("qualified mapping: %s %v %#v", got, err, client)
		}
		client.err = status.Error(codes.Unimplemented, "old Worker")
		_, err = New(client).ProcessConsolidationWindow(context.Background(), request)
		if status.Code(err) != codes.Unimplemented || client.legacy != 0 {
			t.Fatalf("fell back to old worker: %v %#v", err, client)
		}
	}
	client := &qualifiedClient{}
	for _, tenant := range []string{"", "other"} {
		_, err := New(client).ProcessConsolidationWindow(context.Background(), consolidation.WorkerRequest{TenantRef: tenant, Processing: snapshot})
		if err == nil || client.calls != 0 {
			t.Fatalf("invalid identity reached RPC: %v", err)
		}
	}
}
