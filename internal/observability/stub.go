//go:build !ee

package observability

import "time"

func ObserveChatTurn(string, time.Duration) {}

func BeginRetrieval(_ string) func(*error) { return func(*error) {} }
