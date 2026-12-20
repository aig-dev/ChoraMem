package memoryindexgrpc

import (
	"context"

	pb "github.com/aig-dev/ChoraMem/gen/memoryindex/v1"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/retirement"
)

func (client *Client) RetireTenant(ctx context.Context, proof string, id retirement.Identity) error {
	call, cancel, err := client.callContext(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	receipt, err := client.generated.RetireTenant(call, &pb.RetireTenantRequest{Proof: proof})
	if err != nil || receipt == nil || receipt.TenantRef != id.TenantRef || receipt.RetirementRef != id.RetirementRef {
		return memoryindex.ErrUnavailable
	}
	return nil
}
