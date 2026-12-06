package memorycore

import (
	"context"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	"google.golang.org/grpc"
)

// SetProcessingControl returns the actual state. A caller may acknowledge its
// intent only when both returned generations and the operation match that intent.
func (client *Client) SetProcessingControl(ctx context.Context, request *memoryv1.SetProcessingControlRequest, options ...grpc.CallOption) (*memoryv1.SetProcessingControlResponse, error) {
	tenant, err := requestTenant(&memoryv1.MemoryScope{TenantRef: request.GetControl().GetControllerRef()})
	if err != nil {
		return nil, err
	}
	call, cancel, err := client.callContext(ctx, tenant)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return client.rpc.SetProcessingControl(call, request, options...)
}
func (client *Client) GetProcessingControl(ctx context.Context, request *memoryv1.GetProcessingControlRequest, options ...grpc.CallOption) (*memoryv1.GetProcessingControlResponse, error) {
	tenant, err := requestTenant(&memoryv1.MemoryScope{TenantRef: request.GetControllerRef()})
	if err != nil {
		return nil, err
	}
	call, cancel, err := client.callContext(ctx, tenant)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return client.rpc.GetProcessingControl(call, request, options...)
}

// CheckProcessing success is valid only at check time, not a cached capability.
func (client *Client) CheckProcessing(ctx context.Context, request *memoryv1.CheckProcessingRequest, options ...grpc.CallOption) (*memoryv1.CheckProcessingResponse, error) {
	tenant, err := requestTenant(&memoryv1.MemoryScope{TenantRef: request.GetTenantRef()})
	if err != nil {
		return nil, err
	}
	call, cancel, err := client.callContext(ctx, tenant)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return client.rpc.CheckProcessing(call, request, options...)
}

// CheckProcessingAttempt success is valid only at check time, not a cached capability.
func (client *Client) CheckProcessingAttempt(ctx context.Context, request *memoryv1.CheckProcessingAttemptRequest, options ...grpc.CallOption) (*memoryv1.CheckProcessingAttemptResponse, error) {
	tenant, err := requestTenant(&memoryv1.MemoryScope{TenantRef: request.GetTenantRef()})
	if err != nil {
		return nil, err
	}
	call, cancel, err := client.callContext(ctx, tenant)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return client.rpc.CheckProcessingAttempt(call, request, options...)
}
