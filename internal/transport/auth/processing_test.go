package auth

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestProcessingCheckerCredentialHasOnlyQualificationMethods(t *testing.T) {
	authenticator, err := NewBearerAuthenticator(VerifyFunc(func(context.Context, string) (Identity, error) { return Identity{}, ErrUnauthenticated }), WithProcessingCheckerToken("private-checker-token"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer private-checker-token"))
	for _, method := range []string{"SetProcessingControl", "GetProcessingControl", "ObserveSourceEvent", "SelectMemory", "RecordMemoryDelivery", "ReportOutcome", "ReplayMemoryContext", "UnknownFutureMethod"} {
		t.Run(method, func(t *testing.T) {
			called := false
			_, err := authenticator.GRPCUnaryServerInterceptor()(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/memory.v1.MemoryCore/" + method}, func(context.Context, any) (any, error) { called = true; return nil, nil })
			if status.Code(err) != codes.PermissionDenied || called {
				t.Fatalf("checker can call %s: %v handler=%v", method, err, called)
			}
		})
	}
	for _, method := range []string{"CheckProcessing", "CheckProcessingAttempt"} {
		_, err = authenticator.GRPCUnaryServerInterceptor()(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/memory.v1.MemoryCore/" + method}, func(ctx context.Context, _ any) (any, error) {
			if err := AuthorizeProcessingCheck(ctx, "any-controller"); err != nil {
				t.Fatal(err)
			}
			if err := AuthorizeTenant(ctx, "any-controller"); !errors.Is(err, ErrPermissionDenied) {
				t.Fatalf("checker gained tenant authority: %v", err)
			}
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestTenantQualificationStillRequiresOwnScope(t *testing.T) {
	ctx := ContextWithIdentity(context.Background(), Identity{TenantRef: "owner"})
	if err := AuthorizeProcessingCheck(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := AuthorizeProcessingCheck(ctx, "other"); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("cross-tenant check allowed: %v", err)
	}
}
