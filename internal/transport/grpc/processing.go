package memorygrpc

import (
	"context"
	"errors"

	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/transport/auth"
	"github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Option func(*Server)

func WithProcessingService(service *controlservice.Service) Option {
	return func(server *Server) { server.processing = service }
}
func authorizeControl(ctx context.Context, ref string, check bool) error {
	if !processing.ValidControllerRef(ref) {
		return invalidArgument("valid controller or tenant ref is required")
	}
	var err error
	if check {
		err = auth.AuthorizeProcessingCheck(ctx, ref)
	} else {
		err = auth.AuthorizeTenant(ctx, ref)
	}
	if errors.Is(err, auth.ErrUnauthenticated) {
		return status.Error(codes.Unauthenticated, "valid bearer authentication is required")
	}
	if err != nil {
		return status.Error(codes.PermissionDenied, "authenticated tenant does not match request tenant")
	}
	return nil
}
func controlState(state processing.State) *memoryv1.ProcessingControlState {
	return &memoryv1.ProcessingControlState{Control: &processingv1.Control{ControllerRef: state.ControllerRef, Generation: state.Generation, Enabled: state.Enabled}, AppliedGeneration: state.AppliedGeneration}
}
func (server *Server) SetProcessingControl(ctx context.Context, request *memoryv1.SetProcessingControlRequest) (*memoryv1.SetProcessingControlResponse, error) {
	c := request.GetControl()
	if err := authorizeControl(ctx, c.GetControllerRef(), false); err != nil {
		return nil, err
	}
	state, err := server.processing.Set(ctx, processing.Control{ControllerRef: c.GetControllerRef(), Generation: c.GetGeneration(), Enabled: c.GetEnabled()})
	if err != nil {
		return nil, coreStatus("processing control", err)
	}
	return &memoryv1.SetProcessingControlResponse{State: controlState(state)}, nil
}
func (server *Server) GetProcessingControl(ctx context.Context, request *memoryv1.GetProcessingControlRequest) (*memoryv1.GetProcessingControlResponse, error) {
	if err := authorizeControl(ctx, request.GetControllerRef(), false); err != nil {
		return nil, err
	}
	state, found, err := server.processing.Get(ctx, request.GetControllerRef())
	if err != nil {
		return nil, coreStatus("processing control", err)
	}
	response := &memoryv1.GetProcessingControlResponse{}
	if found {
		response.State = controlState(state)
	}
	return response, nil
}
func (server *Server) CheckProcessing(ctx context.Context, request *memoryv1.CheckProcessingRequest) (*memoryv1.CheckProcessingResponse, error) {
	if err := authorizeControl(ctx, request.GetTenantRef(), true); err != nil {
		return nil, err
	}
	snapshot, err := processing.FromProto(request.GetProcessing())
	if err != nil {
		return nil, coreStatus("processing check", err)
	}
	if err := server.processing.Check(ctx, request.GetTenantRef(), processing.Purpose(request.GetPurpose()), snapshot); err != nil {
		return nil, coreStatus("processing check", err)
	}
	return &memoryv1.CheckProcessingResponse{}, nil
}

func (server *Server) CheckProcessingAttempt(ctx context.Context, request *memoryv1.CheckProcessingAttemptRequest) (*memoryv1.CheckProcessingAttemptResponse, error) {
	if err := authorizeControl(ctx, request.GetTenantRef(), true); err != nil {
		return nil, err
	}
	snapshot, err := processing.FromProto(request.GetProcessing())
	if err != nil {
		return nil, coreStatus("processing check", err)
	}
	if err := server.processing.CheckAttempt(ctx, request.GetTenantRef(), processing.Purpose(request.GetPurpose()), snapshot, request.GetOrigin()); err != nil {
		return nil, coreStatus("processing check", err)
	}
	return &memoryv1.CheckProcessingAttemptResponse{}, nil
}
