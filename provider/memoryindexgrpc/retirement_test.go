package memoryindexgrpc

import (
	"context"
	"errors"
	"testing"

	pb "github.com/aig-dev/ChoraMem/gen/memoryindex/v1"
	"github.com/aig-dev/ChoraMem/retirement"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type retirementClient struct {
	pb.MemoryIndexClient
	tenant, ref string
}

func (c *retirementClient) RetireTenant(ctx context.Context, r *pb.RetireTenantRequest, _ ...grpc.CallOption) (*pb.RetireTenantResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("x-agent-rpc-token")) != 1 || md.Get("x-agent-rpc-token")[0] != "local-rpc" || r.Proof != "signed-proof" {
		return nil, errors.New("missing credentials")
	}
	return &pb.RetireTenantResponse{TenantRef: c.tenant, RetirementRef: c.ref}, nil
}
func TestRetirementVerifiesProjectionReceipt(t *testing.T) {
	fake := &retirementClient{tenant: "tenant", ref: "cycle"}
	c := New(fake, Config{RPCToken: "local-rpc"})
	id := retirement.Identity{TenantRef: "tenant", RetirementRef: "cycle"}
	if err := c.RetireTenant(t.Context(), "signed-proof", id); err != nil {
		t.Fatal(err)
	}
	fake.tenant = "other"
	if err := c.RetireTenant(t.Context(), "signed-proof", id); err == nil {
		t.Fatal("wrong tenant")
	}
	fake.tenant = "tenant"
	fake.ref = "other"
	if err := c.RetireTenant(t.Context(), "signed-proof", id); err == nil {
		t.Fatal("wrong retirement")
	}
}
