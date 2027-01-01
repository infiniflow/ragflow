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

package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// streamDoneSentinel is the OpenAI-style end-of-stream marker model drivers
// emit as their final sender call. It is a transport signal, not answer text.
const streamDoneSentinel = "[DONE]"

// errStreamDone aborts the driver loop once the terminal sentinel arrives.
var errStreamDone = errors.New("chat stream done")

func chatStreamWithContext(ctx context.Context, chatModel *modelModule.ChatModel, messages []modelModule.Message, config *modelModule.ChatConfig) (<-chan string, <-chan error) {
	ch := make(chan string, 256)
	errCh := make(chan error, 1)
	go func() {
		defer close(ch)
		defer close(errCh)
		if err := chatModel.ChatStreamlyWithSender(ctx, messages, config, nil,
			func(delta *string, _ *string) error {
				if delta == nil {
					return nil
				}
				if *delta == streamDoneSentinel {
					return errStreamDone
				}
				select {
				case ch <- *delta:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}, modelModule.ModelCallTaskInteractiveChat); err != nil {
			if errors.Is(err, errStreamDone) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return
			}
			common.Warn("ChatStreamlyWithSender returned error", zap.Error(err))
			errCh <- err
		}
	}()
	return ch, errCh
}

// TenantStreamAdapter adapts a factory-created chat model to AskService's
// channel-based streaming interface.
type TenantStreamAdapter struct {
	Factory *ModelFactory
	ModelID string

	// TenantID scopes the gp- group failover. Optional: without it a gp-
	// model ID still fails over as long as group membership can be looked up
	// by the model ID alone, but callers should set it whenever the tenant is
	// known.
	TenantID string
}

func (a *TenantStreamAdapter) ChatStream(ctx context.Context, messages []modelModule.Message, config *modelModule.ChatConfig) (<-chan string, <-chan error, error) {
	if a.Factory == nil {
		return nil, nil, fmt.Errorf("model factory not configured")
	}
	chatModel, err := a.Factory.NewChatModel(ctx, a.ModelID)
	if err != nil {
		return nil, nil, err
	}
	// Non-group references degrade to the plain single-attempt stream.
	if a.TenantID == "" {
		if _, isGroup := common.ParseGroupModelRef(a.ModelID); !isGroup {
			ch, errCh := chatStreamWithContext(ctx, chatModel, messages, config)
			return ch, errCh, nil
		}
	}
	ch := make(chan string, 256)
	errCh := make(chan error, 1)
	go func() {
		defer close(ch)
		defer close(errCh)
		// Deltas forwarded to the consumer cannot be unsent, so a failed
		// attempt only flips to the next group member while nothing has
		// been delivered yet. Once the consumer has seen answer text the
		// error surfaces as before.
		delivered := false
		streamErr := dao.InvokeWithGroupFailover(ctx, dao.DB, a.TenantID, entity.ModelTypeChat, a.ModelID,
			func(ctx context.Context) (*modelModule.ChatModel, error) {
				return a.Factory.NewChatModel(permission.WithTenantID(ctx, a.TenantID), a.ModelID)
			}, nil,
			func(ctx context.Context, chatModel *modelModule.ChatModel) error {
				attemptCh, attemptErrCh := chatStreamWithContext(ctx, chatModel, messages, config)
				for attemptCh != nil || attemptErrCh != nil {
					select {
					case delta, ok := <-attemptCh:
						if !ok {
							attemptCh = nil
							continue
						}
						select {
						case ch <- delta:
							delivered = true
						case <-ctx.Done():
							return ctx.Err()
						}
					case err, ok := <-attemptErrCh:
						if !ok {
							attemptErrCh = nil
							continue
						}
						return err
					}
				}
				return nil
			}, func(m *modelModule.ChatModel) string { return m.ModelID },
			func(err error) bool {
				// Deltas already forwarded cannot be replayed on a fresh
				// member, so stop flipping once anything was delivered.
				return !delivered && AuxChatFailoverCanRetry(err)
			})
		if streamErr != nil && !errors.Is(streamErr, context.Canceled) && !errors.Is(streamErr, context.DeadlineExceeded) {
			common.Warn("Chat stream failed after group failover", zap.String("modelID", a.ModelID), zap.Error(streamErr))
			errCh <- streamErr
		}
	}()
	return ch, errCh, nil
}
