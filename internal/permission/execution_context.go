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

package permission

import "context"

type publicExecutionContextKey struct{}

// WithPublicExecution marks delegated or public execution independently of identity.
func WithPublicExecution(ctx context.Context) context.Context {
	return context.WithValue(ctx, publicExecutionContextKey{}, true)
}

// IsPublicExecution reports whether the caller represents an external consumer.
func IsPublicExecution(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	public, _ := ctx.Value(publicExecutionContextKey{}).(bool)
	return public
}
