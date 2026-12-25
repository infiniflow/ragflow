//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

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
