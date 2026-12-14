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

package agentic_rag

import "context"

type turnContextKey struct{}

// WithTurnContext preserves the caller's stop signal when synthesis outlives
// the narrower research budget or an ADK streaming context.
func WithTurnContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, turnContextKey{}, ctx)
}

func recoveryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	child, cancel := context.WithCancel(context.WithoutCancel(ctx))
	root, _ := ctx.Value(turnContextKey{}).(context.Context)
	if root == nil {
		return child, cancel
	}
	if root.Err() != nil {
		cancel()
		return child, cancel
	}
	stop := context.AfterFunc(root, cancel)
	return child, func() { stop(); cancel() }
}
