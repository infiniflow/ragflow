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

package component

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"ragflow/internal/agent/chat"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
)

// chatGroupFailover carries what a gp- group invocation needs to fail over to
// the next member: the original reference, the tenant, and the pre-resolution
// driver/credential values so a flip re-runs resolution exactly as the first
// attempt did. An empty modelRef means the invocation does not target a model
// group; the failover helpers then collapse to a single attempt.
type chatGroupFailover struct {
	modelRef string
	tenantID string
	driver   string
	apiKey   string
	baseURL  string
}

// reresolveChatRequest re-resolves a gp- group reference after a flip and
// returns the prepared request pointed at the newly picked member's model
// name and credentials. Messages and sampling parameters are carried over
// unchanged — only the endpoint identity is swapped.
func reresolveChatRequest(ctx context.Context, db *gorm.DB, fo chatGroupFailover, base ChatInvokeRequest) (ChatInvokeRequest, error) {
	modelName, driver, apiKey, baseURL, memberID, err := resolveChatModelRef(ctx, db, fo.modelRef, fo.driver, fo.apiKey, fo.baseURL)
	if err != nil {
		return ChatInvokeRequest{}, err
	}
	next := base
	next.ModelName, next.Driver, next.APIKey, next.BaseURL, next.ModelID = modelName, driver, apiKey, baseURL, memberID
	return next, nil
}

// invokeChatWithGroupFailover runs one chat invocation with gp- group
// failover: a retryable failure flips the currently picked member inactive
// and re-resolves the group reference to the next member. Non-group
// references collapse to a single attempt (the orchestrator never flips for
// them). It returns the response together with the request of the member
// that served it, so callers that re-invoke (structured-output retry) stay
// on the member that produced the result.
func invokeChatWithGroupFailover(
	ctx context.Context,
	db *gorm.DB,
	fo chatGroupFailover,
	inv ChatInvoker,
	req ChatInvokeRequest,
	canRetry func(error) bool,
) (*ChatInvokeResponse, ChatInvokeRequest, error) {
	usedReq := req
	var resp *ChatInvokeResponse
	err := dao.InvokeWithGroupFailover(ctx, db, fo.tenantID, entity.ModelTypeChat, fo.modelRef,
		func(context.Context) (ChatInvokeRequest, error) { return req, nil },
		func(ctx context.Context) (ChatInvokeRequest, error) { return reresolveChatRequest(ctx, db, fo, req) },
		func(ctx context.Context, attempt ChatInvokeRequest) error {
			var ierr error
			resp, ierr = inv.Invoke(ctx, db, attempt)
			if ierr == nil {
				usedReq = attempt
			}
			return ierr
		},
		func(r ChatInvokeRequest) string { return r.ModelID },
		canRetry,
	)
	return resp, usedReq, err
}

// streamChatWithGroupFailover performs one streaming chat invocation with
// gp- group failover. onDelta delivers one streaming delta to its
// destination; emit delivers a whole response when the invoker is not a
// StreamingInvoker. Both callbacks report whether they actually emitted
// anything visible: buffered, hidden, or discarded deltas must not pin the
// attempt as delivered, otherwise a real failover would be skipped. Returning
// an error from either aborts the current attempt. onAttempt, when provided,
// resets attempt-local state (e.g. marker filters) before each try. Failover
// only happens while nothing was delivered — once output reached the caller
// the output cannot be replayed on another model, so the error surfaces as-is.
func streamChatWithGroupFailover(
	ctx context.Context,
	db *gorm.DB,
	fo chatGroupFailover,
	inv ChatInvoker,
	req ChatInvokeRequest,
	onDelta func(delta string, isThink bool) (bool, error),
	emit func(thinking, content string) (bool, error),
	onAttempt func(),
) (*ChatInvokeResponse, ChatInvokeRequest, error) {
	delivered := false
	usedReq := req
	var resp *ChatInvokeResponse
	err := dao.InvokeWithGroupFailover(ctx, db, fo.tenantID, entity.ModelTypeChat, fo.modelRef,
		func(context.Context) (ChatInvokeRequest, error) { return req, nil },
		func(ctx context.Context) (ChatInvokeRequest, error) { return reresolveChatRequest(ctx, db, fo, req) },
		func(ctx context.Context, attempt ChatInvokeRequest) error {
			if onAttempt != nil {
				onAttempt()
			}
			delivered = false
			var ierr error
			if streamer, ok := inv.(chat.StreamingInvoker); ok {
				resp, ierr = streamer.Stream(ctx, db, attempt, func(delta string, isThink bool) error {
					emitted, derr := onDelta(delta, isThink)
					if derr != nil {
						return derr
					}
					if emitted {
						delivered = true
					}
					return nil
				})
			} else {
				resp, ierr = inv.Invoke(ctx, db, attempt)
				if ierr == nil && resp != nil {
					emitted, derr := emit(resp.Thinking, resp.Content)
					if derr != nil {
						return derr
					}
					if emitted {
						delivered = true
					}
				}
			}
			if ierr == nil {
				usedReq = attempt
			}
			return ierr
		},
		func(r ChatInvokeRequest) string { return r.ModelID },
		func(err error) bool { return !delivered && ctx.Err() == nil && failoverCanRetry(err) },
	)
	return resp, usedReq, err
}

// agentModelGroup carries the wiring an Agent needs to fail over its chat
// model across the members of a gp- model group. It is nil on AgentParam
// when the model is not a group reference.
type agentModelGroup struct {
	modelRef string // original gp- reference
	tenantID string
	db       *gorm.DB
	// driver/apiKey/baseURL are the pre-resolution values so a flip re-runs
	// resolution exactly as the first attempt did.
	driver  string
	apiKey  string
	baseURL string
}

// groupFailoverChatModel wraps the Agent's ReAct chat model with model-group
// failover: when the current member's model call fails retryably, it flips
// the member inactive in the group and retries the next active member with a
// freshly resolved, freshly tool-bound chat model. Non-streaming Generate
// reuses dao.InvokeWithGroupFailover; Stream reuses it inside the goroutine
// that feeds a pipe, because the reader outlives the call, and only flips
// while no delta reached the caller.
type groupFailoverChatModel struct {
	inner model.ToolCallingChatModel // current member, tool-bound when tools were applied
	// currentID is the tenant-model ID of inner — the gp- member this wrapper
	// would invoke right now; the failover flip retires exactly it.
	currentID string
	group     agentModelGroup
	build     func(ctx context.Context, driver, modelName, apiKey, baseURL string) (model.ToolCallingChatModel, error)
	tools     []*schema.ToolInfo
	mu        sync.Mutex
}

func newGroupFailoverChatModel(
	inner model.ToolCallingChatModel,
	currentID string,
	group agentModelGroup,
	build func(ctx context.Context, driver, modelName, apiKey, baseURL string) (model.ToolCallingChatModel, error),
) *groupFailoverChatModel {
	return &groupFailoverChatModel{inner: inner, currentID: currentID, group: group, build: build}
}

type groupFailoverMember struct {
	model model.ToolCallingChatModel
	id    string
}

func roundBudget(m model.ToolCallingChatModel) (int, bool) {
	if limiter, ok := m.(*roundLimitedChatModel); ok {
		return limiter.remaining, true
	}
	return 0, false
}

// currentMember atomically snapshots the active model and its tenant-model ID.
func (w *groupFailoverChatModel) currentMember() groupFailoverMember {
	w.mu.Lock()
	defer w.mu.Unlock()
	return groupFailoverMember{model: w.inner, id: w.currentID}
}

func (w *groupFailoverChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	snap := w.currentMember()
	bound, err := snap.model.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &groupFailoverChatModel{
		inner:     bound,
		currentID: snap.id,
		group:     w.group,
		build:     w.build,
		tools:     tools,
	}, nil
}

// failoverCanRetry reports whether a failed member invocation should flip it
// inactive and replay on the next member. A rejected payload (HTTP 4xx other
// than the transient 408/429 and the member-health 401/402/403) fails
// identically on any member, so it must not flip one. It intentionally does
// not reuse service.AuxChatFailoverCanRetry to avoid importing the service
// package from the agent component.
func failoverCanRetry(err error) bool {
	return err != nil && !modelModule.IsRequestRejected(err)
}

func (w *groupFailoverChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	snap := w.currentMember()
	initialRemaining, hasBudget := roundBudget(snap.model)
	var msg *schema.Message
	err := dao.InvokeWithGroupFailover(ctx, w.group.db, w.group.tenantID, entity.ModelTypeChat, w.group.modelRef,
		func(context.Context) (groupFailoverMember, error) { return snap, nil },
		func(ctx context.Context) (groupFailoverMember, error) {
			return w.rebuildMember(ctx, initialRemaining, hasBudget)
		},
		func(ctx context.Context, member groupFailoverMember) error {
			var gerr error
			msg, gerr = member.model.Generate(ctx, input, opts...)
			return gerr
		},
		func(member groupFailoverMember) string { return member.id },
		failoverCanRetry)
	return msg, err
}

func (w *groupFailoverChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	snap := w.currentMember()
	initialRemaining, hasBudget := roundBudget(snap.model)
	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		delivered := false
		err := dao.InvokeWithGroupFailover(ctx, w.group.db, w.group.tenantID, entity.ModelTypeChat, w.group.modelRef,
			func(context.Context) (groupFailoverMember, error) { return snap, nil },
			func(ctx context.Context) (groupFailoverMember, error) {
				return w.rebuildMember(ctx, initialRemaining, hasBudget)
			},
			func(ctx context.Context, member groupFailoverMember) error {
				return w.copyModelStream(ctx, member.model, input, writer, &delivered, opts)
			},
			func(member groupFailoverMember) string { return member.id },
			func(err error) bool { return !delivered && ctx.Err() == nil && failoverCanRetry(err) },
		)
		if err != nil {
			writer.Send(nil, err)
		}
	}()
	return reader, nil
}

// copyModelStream runs one member's stream attempt and forwards every delta
// to the pipe writer. It resets the delivered flag, so the failover gate
// always reflects the attempt that just failed.
func (w *groupFailoverChatModel) copyModelStream(
	ctx context.Context,
	member model.ToolCallingChatModel,
	input []*schema.Message,
	writer *schema.StreamWriter[*schema.Message],
	delivered *bool,
	opts []model.Option,
) error {
	*delivered = false
	stream, err := member.Stream(ctx, input, opts...)
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		message, rerr := stream.Recv()
		if errors.Is(rerr, io.EOF) {
			return nil
		}
		if rerr != nil {
			return rerr
		}
		if message == nil {
			continue
		}
		if writer.Send(message, nil) {
			// The caller stopped reading: stop the cascade rather than keep
			// pumping deltas no one will see.
			return context.Canceled
		}
		*delivered = true
	}
}

// rebuildMember re-resolves the group reference after a flip and builds the
// next member's chat model, re-binding the tools the ReAct agent applied to
// the previous member. Retry configuration is carried over via withSwappedModel
// when the current member sits behind the round limiter, using the caller's
// pre-turn remaining budget so failed attempts never consume a round.
func (w *groupFailoverChatModel) rebuildMember(ctx context.Context, remaining int, hasBudget bool) (groupFailoverMember, error) {
	modelName, driver, apiKey, baseURL, memberID, err := resolveChatModelRef(ctx, w.group.db, w.group.modelRef, w.group.driver, w.group.apiKey, w.group.baseURL)
	if err != nil {
		return groupFailoverMember{}, err
	}
	member, err := w.build(ctx, driver, modelName, apiKey, baseURL)
	if err != nil {
		return groupFailoverMember{}, fmt.Errorf("build failover model: %w", err)
	}
	if w.tools != nil {
		bound, err := member.WithTools(w.tools)
		if err != nil {
			return groupFailoverMember{}, fmt.Errorf("bind tools on failover model: %w", err)
		}
		member = bound
	}
	if limiter, ok := w.currentMember().model.(*roundLimitedChatModel); ok {
		budget := limiter.remaining
		if hasBudget {
			budget = remaining
		}
		member = limiter.withSwappedModel(member, modelName, budget)
	}
	w.mu.Lock()
	w.inner = member
	w.currentID = memberID
	w.mu.Unlock()
	return groupFailoverMember{model: member, id: memberID}, nil
}
