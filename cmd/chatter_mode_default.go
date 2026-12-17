//go:build !desktop

package main

import (
	"context"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
	chatterpkg "ragflow/internal/server/chatter"
)

func runChatterServer(ctx context.Context, serverType common.ServerType, arguments *bootstrap.ServerArgs) error {
	return chatterpkg.Run(ctx, serverType, arguments)
}

func runStandaloneChatter(ctx context.Context, arguments *bootstrap.ServerArgs) error {
	return chatterpkg.Run(ctx, common.ServerTypeStandalone, arguments)
}
