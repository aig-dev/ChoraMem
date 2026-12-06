package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type Authenticator struct {
	verifier     Verifier
	trusted      bool
	checkerToken string
}

type Option func(*Authenticator)

func WithProcessingCheckerToken(token string) Option {
	return func(a *Authenticator) { a.checkerToken = token }
}

func NewBearerAuthenticator(verifier Verifier, options ...Option) (*Authenticator, error) {
	if verifier == nil {
		return nil, errors.New("bearer verifier is required")
	}
	authenticator := &Authenticator{verifier: verifier}
	for _, option := range options {
		option(authenticator)
	}
	return authenticator, nil
}

func NewTrustedLoopbackAuthenticator(options ...Option) *Authenticator {
	a := &Authenticator{trusted: true}
	for _, option := range options {
		option(a)
	}
	return a
}

func (authenticator *Authenticator) GRPCUnaryServerInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		authenticated, err := authenticator.authenticate(ctx, grpcAuthorizationValues(ctx), info.FullMethod)
		if err != nil {
			if errors.Is(err, ErrPermissionDenied) {
				return nil, status.Error(codes.PermissionDenied, "credential is restricted to processing qualification")
			}
			return nil, status.Error(codes.Unauthenticated, "valid bearer authentication is required")
		}
		return handler(authenticated, request)
	}
}

func (authenticator *Authenticator) ConnectInterceptor() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
			authenticated, err := authenticator.authenticate(ctx, request.Header().Values("Authorization"), request.Spec().Procedure)
			if err != nil {
				if errors.Is(err, ErrPermissionDenied) {
					return nil, connect.NewError(connect.CodePermissionDenied, errors.New("credential is restricted to processing qualification"))
				}
				return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("valid bearer authentication is required"))
			}
			return next(authenticated, request)
		}
	})
}

func (authenticator *Authenticator) authenticate(ctx context.Context, authorizationValues []string, procedure string) (context.Context, error) {
	if authenticator != nil && authenticator.checkerToken != "" && len(authorizationValues) == 1 {
		parts := strings.Fields(authorizationValues[0])
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && subtle.ConstantTimeCompare([]byte(parts[1]), []byte(authenticator.checkerToken)) == 1 {
			if procedure != "/memory.v1.MemoryCore/CheckProcessing" && procedure != "/memory.v1.MemoryCore/CheckProcessingAttempt" {
				return nil, ErrPermissionDenied
			}
			return context.WithValue(ctx, processingCheckerContextKey{}, true), nil
		}
	}

	if authenticator != nil && authenticator.trusted {
		return trustedLoopbackContext(ctx), nil
	}
	if authenticator == nil || authenticator.verifier == nil || len(authorizationValues) != 1 {
		return nil, ErrUnauthenticated
	}
	parts := strings.Fields(authorizationValues[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return nil, ErrUnauthenticated
	}
	identity, err := authenticator.verifier.Verify(ctx, parts[1])
	if err != nil || strings.TrimSpace(identity.TenantRef) == "" {
		return nil, ErrUnauthenticated
	}
	return ContextWithIdentity(ctx, identity), nil
}

func grpcAuthorizationValues(ctx context.Context) []string {
	values, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil
	}
	return values.Get("authorization")
}
