//go:build desktop

package main

import (
	"context"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
)

func runChatterServer(context.Context, common.ServerType, *bootstrap.ServerArgs) error {
	return fmt.Errorf("chat-channel chatter mode is not available in the desktop build")
}

func runStandaloneChatter(context.Context, *bootstrap.ServerArgs) error {
	return fmt.Errorf("chat-channel chatter mode is not available in the desktop build")
}
