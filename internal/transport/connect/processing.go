package memoryconnect

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
)

func (server *Server) SetProcessingControl(ctx context.Context, request *connect.Request[memoryv1.SetProcessingControlRequest]) (*connect.Response[memoryv1.SetProcessingControlResponse], error) {
	service, ok := server.service.(interface {
		SetProcessingControl(context.Context, *memoryv1.SetProcessingControlRequest) (*memoryv1.SetProcessingControlResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("processing control is unavailable"))
	}
	value, err := service.SetProcessingControl(ctx, request.Msg)
	return connectResponse(value, err)
}
func (server *Server) GetProcessingControl(ctx context.Context, request *connect.Request[memoryv1.GetProcessingControlRequest]) (*connect.Response[memoryv1.GetProcessingControlResponse], error) {
	service, ok := server.service.(interface {
		GetProcessingControl(context.Context, *memoryv1.GetProcessingControlRequest) (*memoryv1.GetProcessingControlResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("processing control is unavailable"))
	}
	value, err := service.GetProcessingControl(ctx, request.Msg)
	return connectResponse(value, err)
}
func (server *Server) CheckProcessing(ctx context.Context, request *connect.Request[memoryv1.CheckProcessingRequest]) (*connect.Response[memoryv1.CheckProcessingResponse], error) {
	service, ok := server.service.(interface {
		CheckProcessing(context.Context, *memoryv1.CheckProcessingRequest) (*memoryv1.CheckProcessingResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("processing qualification is unavailable"))
	}
	value, err := service.CheckProcessing(ctx, request.Msg)
	return connectResponse(value, err)
}

func (server *Server) CheckProcessingAttempt(ctx context.Context, request *connect.Request[memoryv1.CheckProcessingAttemptRequest]) (*connect.Response[memoryv1.CheckProcessingAttemptResponse], error) {
	service, ok := server.service.(interface {
		CheckProcessingAttempt(context.Context, *memoryv1.CheckProcessingAttemptRequest) (*memoryv1.CheckProcessingAttemptResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("processing qualification is unavailable"))
	}
	value, err := service.CheckProcessingAttempt(ctx, request.Msg)
	return connectResponse(value, err)
}
