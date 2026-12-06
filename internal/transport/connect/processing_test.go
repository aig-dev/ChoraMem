package memoryconnect_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	memoryv1 "github.com/aig-dev/ChoraMem/gen/memory/v1"
	"github.com/aig-dev/ChoraMem/gen/memory/v1/memoryv1connect"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/transport/auth"
	memoryconnect "github.com/aig-dev/ChoraMem/internal/transport/connect"
	memorygrpc "github.com/aig-dev/ChoraMem/internal/transport/grpc"
	"github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type attemptStore struct {
	controlservice.ControlStore
	generation atomic.Uint64
}

func (s *attemptStore) CheckProcessing(_ context.Context, tenant string, snapshot *processing.Snapshot) error {
	generation := s.generation.Load()
	if generation == 0 && snapshot == nil {
		return nil
	}
	if snapshot == nil || snapshot.RequesterRef != tenant || snapshot.Grants[0].Generation != generation {
		return processing.ErrDenied
	}
	return nil
}

func TestProcessingAttemptGRPCAndConnectBoundary(t *testing.T) {
	for _, transport := range []string{"grpc", "connect"} {
		t.Run(transport, func(t *testing.T) {
			store := &attemptStore{}
			store.generation.Store(1)
			var checked atomic.Int32
			var oldProtocol, withdraw atomic.Bool
			authority := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b struct {
					Protocol, Origin, Purpose string
					Processing                json.RawMessage
				}
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
					t.Error(err)
				}
				checked.Add(1)
				if b.Protocol != "memory-processing-attempt.v1" || b.Purpose != "memory.consolidation" {
					t.Error("lost attempt protocol or purpose")
				}
				if b.Origin != "https://model.example" {
					w.WriteHeader(403)
					return
				}
				if withdraw.Load() {
					store.generation.Store(2)
				}
				protocol := "memory-processing-attempt.v1"
				if oldProtocol.Load() {
					protocol = "memory-processing-authority.v1"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"protocol": protocol, "allowed": true})
			}))
			defer authority.Close()
			q, err := controlservice.NewHTTPQualifier(authority.URL, "source-token", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			service := memorygrpc.NewServer(nil, memorygrpc.WithProcessingService(controlservice.NewService(store, nil, q)))
			a, err := auth.NewBearerAuthenticator(auth.VerifyFunc(func(context.Context, string) (auth.Identity, error) { return auth.Identity{TenantRef: "owner"}, nil }), auth.WithProcessingCheckerToken("checker-token"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var call func(*memoryv1.CheckProcessingAttemptRequest, string, codes.Code)
			if transport == "grpc" {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				server := grpc.NewServer(grpc.UnaryInterceptor(a.GRPCUnaryServerInterceptor()))
				memoryv1.RegisterMemoryCoreServer(server, service)
				go server.Serve(listener)
				defer server.Stop()
				conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				client := memoryv1.NewMemoryCoreClient(conn)
				call = func(request *memoryv1.CheckProcessingAttemptRequest, token string, want codes.Code) {
					_, err := client.CheckProcessingAttempt(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token), request)
					if status.Code(err) != want {
						t.Fatalf("grpc want %v: %v", want, err)
					}
				}
			} else {
				_, handler := memoryv1connect.NewMemoryCoreHandler(memoryconnect.NewServer(service), connect.WithInterceptors(a.ConnectInterceptor()))
				server := httptest.NewServer(handler)
				defer server.Close()
				client := memoryv1connect.NewMemoryCoreClient(server.Client(), server.URL)
				call = func(request *memoryv1.CheckProcessingAttemptRequest, token string, want codes.Code) {
					r := connect.NewRequest(request)
					r.Header().Set("Authorization", "Bearer "+token)
					_, err := client.CheckProcessingAttempt(ctx, r)
					if want == codes.OK && err != nil || want != codes.OK && connect.CodeOf(err) != connect.Code(want) {
						t.Fatalf("connect want %v: %v", want, err)
					}
				}
			}
			original := &memoryv1.CheckProcessingAttemptRequest{TenantRef: "owner", Purpose: "memory.consolidation", Origin: "https://model.example", Processing: &processingv1.Snapshot{RequesterRef: "owner", Grants: []*processingv1.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []*processingv1.Source{{ControllerRef: "owner", SourceRef: "physical-input"}}}}
			call(original, "checker-token", codes.OK)
			call(original, "tenant-token", codes.OK)
			before := checked.Load()
			invalid := proto.Clone(original).(*memoryv1.CheckProcessingAttemptRequest)
			invalid.TenantRef = "other"
			call(invalid, "tenant-token", codes.PermissionDenied)
			call(invalid, "checker-token", codes.InvalidArgument)
			invalid.TenantRef = "owner"
			invalid.Origin = ""
			call(invalid, "checker-token", codes.InvalidArgument)
			if checked.Load() != before {
				t.Fatal("invalid metadata reached authority")
			}
			invalid.Origin = "https://unknown.example"
			call(invalid, "checker-token", codes.FailedPrecondition)
			oldProtocol.Store(true)
			call(original, "checker-token", codes.Unavailable)
			oldProtocol.Store(false)
			withdraw.Store(true)
			call(original, "checker-token", codes.FailedPrecondition)
			withdraw.Store(false)
			store.generation.Store(3)
			call(original, "checker-token", codes.FailedPrecondition)
			fresh := proto.Clone(original).(*memoryv1.CheckProcessingAttemptRequest)
			fresh.Processing.Grants[0].Generation = 3
			call(fresh, "checker-token", codes.OK)
			fresh.Processing = nil
			call(fresh, "checker-token", codes.FailedPrecondition)
			store.generation.Store(0)
			call(fresh, "checker-token", codes.OK)
		})
	}
}
