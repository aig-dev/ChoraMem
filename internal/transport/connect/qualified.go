package memoryconnect

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
)

func (server *Server) ObserveSourceEventQualified(ctx context.Context, request *connect.Request[memoryv1.ObserveSourceEventQualifiedRequest]) (*connect.Response[memoryv1.ObserveSourceEventQualifiedResponse], error) {
	service, ok := server.service.(interface {
		ObserveSourceEventQualified(context.Context, *memoryv1.ObserveSourceEventQualifiedRequest) (*memoryv1.ObserveSourceEventQualifiedResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("qualified Memory lifecycle is unavailable"))
	}
	response, err := service.ObserveSourceEventQualified(ctx, request.Msg)
	return connectResponse(response, err)
}

func (server *Server) SelectMemoryQualified(ctx context.Context, request *connect.Request[memoryv1.SelectMemoryQualifiedRequest]) (*connect.Response[memoryv1.SelectMemoryQualifiedResponse], error) {
	service, ok := server.service.(interface {
		SelectMemoryQualified(context.Context, *memoryv1.SelectMemoryQualifiedRequest) (*memoryv1.SelectMemoryQualifiedResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("qualified Memory lifecycle is unavailable"))
	}
	response, err := service.SelectMemoryQualified(ctx, request.Msg)
	return connectResponse(response, err)
}

func (server *Server) RecordMemoryDeliveryQualified(ctx context.Context, request *connect.Request[memoryv1.RecordMemoryDeliveryQualifiedRequest]) (*connect.Response[memoryv1.RecordMemoryDeliveryQualifiedResponse], error) {
	service, ok := server.service.(interface {
		RecordMemoryDeliveryQualified(context.Context, *memoryv1.RecordMemoryDeliveryQualifiedRequest) (*memoryv1.RecordMemoryDeliveryQualifiedResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("qualified Memory lifecycle is unavailable"))
	}
	response, err := service.RecordMemoryDeliveryQualified(ctx, request.Msg)
	return connectResponse(response, err)
}

func (server *Server) ReportOutcomeQualified(ctx context.Context, request *connect.Request[memoryv1.ReportOutcomeQualifiedRequest]) (*connect.Response[memoryv1.ReportOutcomeQualifiedResponse], error) {
	service, ok := server.service.(interface {
		ReportOutcomeQualified(context.Context, *memoryv1.ReportOutcomeQualifiedRequest) (*memoryv1.ReportOutcomeQualifiedResponse, error)
	})
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("qualified Memory lifecycle is unavailable"))
	}
	response, err := service.ReportOutcomeQualified(ctx, request.Msg)
	return connectResponse(response, err)
}
