// Package grpcserver exposes the auth use cases over gRPC.
package grpcserver

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	"github.com/spendwise/spendwise/internal/auth/domain"
	"github.com/spendwise/spendwise/internal/auth/service"
	"github.com/spendwise/spendwise/internal/platform/authn"
	"github.com/spendwise/spendwise/internal/platform/grpcerr"
)

// Server implements authv1.AuthServiceServer.
type Server struct {
	authv1.UnimplementedAuthServiceServer

	service *service.Service
	version string
}

// New builds the gRPC server.
func New(svc *service.Service, version string) *Server {
	return &Server{service: svc, version: version}
}

// Register creates an account.
func (s *Server) Register(ctx context.Context, req *authv1.RegisterRequest) (*authv1.RegisterResponse, error) {
	user, err := s.service.Register(ctx, req.GetEmail(), req.GetPassword(), req.GetName())
	if err != nil {
		return nil, toStatus(err)
	}
	return &authv1.RegisterResponse{User: userToProto(user)}, nil
}

// Login verifies credentials and returns a JWT.
func (s *Server) Login(ctx context.Context, req *authv1.LoginRequest) (*authv1.LoginResponse, error) {
	session, err := s.service.Login(ctx, req.GetEmail(), req.GetPassword())
	if err != nil {
		return nil, toStatus(err)
	}
	return &authv1.LoginResponse{
		AccessToken:      session.Token,
		TokenType:        "Bearer",
		ExpiresInSeconds: int64(s.service.TokenTTL().Seconds()),
		User:             userToProto(session.User),
	}, nil
}

// GetUser returns a profile by id.
func (s *Server) GetUser(ctx context.Context, req *authv1.GetUserRequest) (*authv1.GetUserResponse, error) {
	userID := req.GetUserId()
	// A caller may only read the profile it is authenticated as.
	if callerID, ok := authn.UserIDFromContext(ctx); ok && callerID != "" {
		userID = callerID
	}
	user, err := s.service.GetUser(ctx, userID)
	if err != nil {
		return nil, toStatus(err)
	}
	return &authv1.GetUserResponse{User: userToProto(user)}, nil
}

// ValidateToken verifies a JWT.
func (s *Server) ValidateToken(ctx context.Context, req *authv1.ValidateTokenRequest) (*authv1.ValidateTokenResponse, error) {
	identity, err := s.service.ValidateToken(ctx, req.GetToken())
	if err != nil {
		return nil, toStatus(err)
	}
	return &authv1.ValidateTokenResponse{
		Valid:     true,
		UserId:    identity.UserID,
		Email:     identity.Email,
		ExpiresAt: timestamppb.New(identity.ExpiresAt),
	}, nil
}

// Ping is the dependency-free liveness probe.
func (s *Server) Ping(context.Context, *authv1.PingRequest) (*authv1.PingResponse, error) {
	return &authv1.PingResponse{
		Status:     "ok",
		Service:    "auth",
		Version:    s.version,
		ServerTime: timestamppb.Now(),
	}, nil
}

func userToProto(u domain.User) *authv1.User {
	proto := &authv1.User{Id: u.ID, Email: u.Email, Name: u.Name}
	if !u.CreatedAt.IsZero() {
		proto.CreatedAt = timestamppb.New(u.CreatedAt)
	}
	return proto
}

func toStatus(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	}

	kind := grpcerr.KindInternal
	reason := domain.ErrorCode(err)

	switch {
	case errors.Is(err, domain.ErrValidation):
		kind = grpcerr.KindValidation
	case errors.Is(err, domain.ErrNotFound):
		kind = grpcerr.KindNotFound
	case errors.Is(err, domain.ErrUserExists):
		kind = grpcerr.KindAlreadyExists
	case errors.Is(err, domain.ErrInvalidCredentials):
		kind = grpcerr.KindUnauthenticated
	case errors.Is(err, domain.ErrUnauthorized):
		kind = grpcerr.KindUnauthenticated
	}

	if reason == "" {
		reason = "internal_error"
	}
	return grpcerr.Error(kind, reason, domain.PublicMessage(err), nil)
}
