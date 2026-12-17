//go:build desktop

package service

import (
	"errors"

	"ragflow/internal/entity"
)

type channelChatSessionContextKey struct{}

var errEmbedWebSessionReadOnly = errors.New("web embed sessions are read-only")

func agentSessionMessageContent(answer, thinking string) string {
	if thinking == "" {
		return answer
	}
	return "\x3cthink\x3e" + thinking + "\x3c/think\x3e" + answer
}

func stringFromMap(m entity.JSONMap, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func stringValue(value interface{}) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}
