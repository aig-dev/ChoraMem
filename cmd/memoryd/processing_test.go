package main

import (
	"context"
	"github.com/aig-dev/ChoraMem/internal/transport/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"strings"
	"testing"
	"time"
)

func TestProcessingConfigRequiresCompleteAuthorityAndRestrictsChecker(t *testing.T) {
	setTrustedLoopback(t)
	t.Setenv("MEMORYD_DATABASE_URL", "postgres://memory")
	for _, name := range []string{"MEMORYD_PROCESSING_AUTHORITY_URL", "MEMORYD_PROCESSING_AUTHORITY_TOKEN", "MEMORYD_PROCESSING_AUTHORITY_TIMEOUT", "MEMORYD_PROCESSING_CHECKER_TOKEN"} {
		t.Setenv(name, "")
	}
	c, err := configFromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	q, err := processingQualifierFromConfig(c)
	if err != nil || q != nil {
		t.Fatalf("optional authority: %v %v", q, err)
	}
	t.Setenv("MEMORYD_PROCESSING_AUTHORITY_URL", "http://source-authority/check")
	if _, err := configFromEnvironment(); err == nil {
		t.Fatal("partial authority accepted")
	}
	t.Setenv("MEMORYD_PROCESSING_AUTHORITY_TOKEN", strings.Repeat("a", 32))
	t.Setenv("MEMORYD_PROCESSING_AUTHORITY_TIMEOUT", "750ms")
	t.Setenv("MEMORYD_PROCESSING_CHECKER_TOKEN", strings.Repeat("b", 32))
	c, err = configFromEnvironment()
	if err != nil || c.processingAuthorityTimeout != 750*time.Millisecond {
		t.Fatalf("authority config: %v", err)
	}
	q, err = processingQualifierFromConfig(c)
	if err != nil || q == nil {
		t.Fatalf("configured authority missing: %v", err)
	}
	c.authMode = authModeJWT
	c.authVerifier = auth.VerifyFunc(func(context.Context, string) (auth.Identity, error) { return auth.Identity{}, auth.ErrUnauthenticated })
	a, err := authenticatorFromConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+c.processingCheckerToken))
	for _, method := range []string{"CheckProcessing", "CheckProcessingAttempt", "SetProcessingControl", "SelectMemory"} {
		called := false
		_, err := a.GRPCUnaryServerInterceptor()(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/memory.v1.MemoryCore/" + method}, func(ctx context.Context, _ any) (any, error) {
			called = true
			return nil, auth.AuthorizeProcessingCheck(ctx, "any-owner")
		})
		if method == "CheckProcessing" || method == "CheckProcessingAttempt" {
			if err != nil || !called {
				t.Fatalf("checker missing: %v", err)
			}
		} else if status.Code(err) != codes.PermissionDenied || called {
			t.Fatalf("checker wrote using %s: %v", method, err)
		}
	}
	for _, name := range []string{"MEMORYD_PROCESSING_AUTHORITY_TIMEOUT", "MEMORYD_PROCESSING_CHECKER_TOKEN"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "invalid token")
			if _, err := configFromEnvironment(); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}
