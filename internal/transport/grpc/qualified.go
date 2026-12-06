package memorygrpc

import (
	"context"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
)

func (server *Server) ObserveSourceEventQualified(ctx context.Context, request *memoryv1.ObserveSourceEventQualifiedRequest) (*memoryv1.ObserveSourceEventQualifiedResponse, error) {
	value, err := server.observeSourceEvent(ctx, request.GetRequest(), true)
	if err != nil {
		return nil, err
	}
	return &memoryv1.ObserveSourceEventQualifiedResponse{Receipt: value}, nil
}

func (server *Server) SelectMemoryQualified(ctx context.Context, request *memoryv1.SelectMemoryQualifiedRequest) (*memoryv1.SelectMemoryQualifiedResponse, error) {
	value, err := server.selectMemory(ctx, request.GetRequest(), true)
	if err != nil {
		return nil, err
	}
	return &memoryv1.SelectMemoryQualifiedResponse{Context: value}, nil
}

func (server *Server) RecordMemoryDeliveryQualified(ctx context.Context, request *memoryv1.RecordMemoryDeliveryQualifiedRequest) (*memoryv1.RecordMemoryDeliveryQualifiedResponse, error) {
	value, err := server.RecordMemoryDelivery(ctx, request.GetRequest())
	if err != nil {
		return nil, err
	}
	return &memoryv1.RecordMemoryDeliveryQualifiedResponse{Receipt: value}, nil
}

func (server *Server) ReportOutcomeQualified(ctx context.Context, request *memoryv1.ReportOutcomeQualifiedRequest) (*memoryv1.ReportOutcomeQualifiedResponse, error) {
	value, err := server.reportOutcome(ctx, request.GetRequest(), true)
	if err != nil {
		return nil, err
	}
	return &memoryv1.ReportOutcomeQualifiedResponse{Receipt: value}, nil
}
