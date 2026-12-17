//go:build desktop

package service

import (
	"context"

	"ragflow/internal/common"
)

// ChatChannelExecutionContext identifies a saved channel and its external conversation.
type ChatChannelExecutionContext struct {
	ChannelID string `json:"channel_id"`
	ChatID    string `json:"chat_id"`
}

// PrepareChatChannelCompletion is unavailable in the desktop build because it
// has no chat channels; normal desktop chats never call this path.
func PrepareChatChannelCompletion(ctx context.Context, _ ChatChannelExecutionContext, _, _ string, _ bool) (context.Context, string, error) {
	return ctx, "", common.NewCodedError(common.CodeForbidden, "chat channels are not available in the desktop build")
}
