package handler

import (
	"context"
	"errors"

	"ragflow/internal/common"
	"ragflow/internal/service"
)

// stubUserTokenResolver implements userTokenResolver for tests.
// Each call site sets only the methods it needs; unset methods
// return safe defaults (CodeUnauthorized so the middleware
// short-circuits to 401).
type stubUserTokenResolver struct {
	resolveAccessTokenFn  func(ctx context.Context, authorization string) (*service.AuthIdentity, common.ErrorCode, error)
	resolveAPITokenFn     func(ctx context.Context, token string) (*service.AuthIdentity, common.ErrorCode, error)
	resolveBetaAPITokenFn func(ctx context.Context, token string) (*service.AuthIdentity, common.ErrorCode, error)
}

func (s *stubUserTokenResolver) ResolveAccessToken(ctx context.Context, authorization string) (*service.AuthIdentity, common.ErrorCode, error) {
	if s.resolveAccessTokenFn != nil {
		return s.resolveAccessTokenFn(ctx, authorization)
	}
	return nil, common.CodeUnauthorized, errors.New("not stubbed")
}

func (s *stubUserTokenResolver) ResolveAPIToken(ctx context.Context, token string) (*service.AuthIdentity, common.ErrorCode, error) {
	if s.resolveAPITokenFn != nil {
		return s.resolveAPITokenFn(ctx, token)
	}
	return nil, common.CodeUnauthorized, errors.New("not stubbed")
}

func (s *stubUserTokenResolver) ResolveBetaAPIToken(ctx context.Context, token string) (*service.AuthIdentity, common.ErrorCode, error) {
	if s.resolveBetaAPITokenFn != nil {
		return s.resolveBetaAPITokenFn(ctx, token)
	}
	return nil, common.CodeUnauthorized, errors.New("not stubbed")
}
