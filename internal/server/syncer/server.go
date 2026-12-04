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

// Package syncer wires and runs the RAGFlow file syncer. It was extracted from
// package main so that main stays a thin dispatch layer.
package syncer

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"ragflow/internal/common"
	"ragflow/internal/server"
	"ragflow/internal/server/bootstrap"
	"ragflow/internal/syncer"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

func shutdownSyncer(ctx context.Context, httpServer *http.Server, listener net.Listener) {
	if httpServer != nil {
		httpCtx, httpCancel := context.WithTimeout(ctx, 5*time.Second)

		err := httpServer.Shutdown(httpCtx)
		if err != nil {
			common.Warn(fmt.Sprintf("ingestor HTTP shutdown: %v", err))
		}
		if listener != nil {
			err = listener.Close()
			if err != nil {
				common.Warn(fmt.Sprintf("ingestor listener close: %v", err))
			}
		}
		httpCancel()
	}
}

// Run starts the RAGFlow file syncer. It blocks until ctx is cancelled (OS
// shutdown signal) or the syncer receives a shutdown command from the admin,
// then gracefully stops the syncer.
func Run(ctx context.Context, serverType common.ServerType, serverName string, cancel context.CancelFunc, arguments *bootstrap.ServerArgs) error {
	globalConfig := server.GetConfig()
	syncerConfig := globalConfig.GetSyncerConfig()
	fileSyncer := syncer.NewSyncer(syncerConfig.MaxConcurrentSyncs)

	err := fileSyncer.StartContext(ctx)
	if err != nil {
		common.Error("Failed to initialize file syncer", err)
		return err
	}

	ingestorService := syncer.NewService()
	ingestorHandler := syncer.NewHandler(ingestorService)

	// Initialize router
	r := syncer.NewRouter(ingestorHandler)

	// Create Gin engine
	ginEngine := gin.New()
	ginEngine.RemoveExtraSlash = true
	if err = common.ConfigureTrustedProxies(ginEngine, globalConfig.GetAPIServerConfig().TrustedProxies); err != nil {
		return fmt.Errorf("configure trusted proxies: %w", err)
	}

	// Middleware
	ginEngine.Use(common.GinLogger())
	ginEngine.Use(gin.CustomRecovery(func(c *gin.Context, recovered interface{}) {
		if !c.Writer.Written() {
			common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, fmt.Sprint(recovered))
		}
		c.Abort()
	}))

	// Setup routes
	handler := r.Setup(ginEngine)

	syncerHost, syncerPort, err := globalConfig.GetIngestorHost()
	if err != nil {
		return fmt.Errorf("resolve syncer endpoint: %w", err)
	}

	var httpServer *http.Server
	var listener net.Listener
	defer func() { shutdownSyncer(context.WithoutCancel(ctx), httpServer, listener) }()

	errorChannel := make(chan error, 2)
	addr := net.JoinHostPort(syncerHost, strconv.Itoa(syncerPort))
	httpServer = &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err = net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen syncer server on %s: %w", addr, err)
	}
	common.Info(fmt.Sprintf("Starting RAGFlow syncer HTTP server on %s", addr))
	go bootstrap.Serve(serverName, httpServer, listener, errorChannel)

	if serverType == common.ServerTypeFileSyncer {
		common.Info("\n     _______ __        _____\n" +
			"    / ____(_) /__     / ___/__  ______  ________  _____\n" +
			"   / /_  / / / _ \\    \\__ \\/ / / / __ \\/ ___/ _ \\/ ___/\n" +
			"  / __/ / / /  __/   ___/ / /_/ / / / / /__/  __/ /\n" +
			" /_/   /_/_/\\___/   /____/\\__, /_/ /_/\\___/\\___/_/\n" +
			"                           /____/    \n")
	}

	// Print RAGFlow version
	common.Info(fmt.Sprintf("RAGFlow file syncer service version: %s", common.GetRAGFlowVersion()))

	// Start heartbeat reporter to admin server
	if hb := bootstrap.StartHeartbeat(
		common.ServerTypeFileSyncer,
		fmt.Sprintf("syncer-%s", fileSyncer.ID()[:8]),
		0,
		globalConfig.GetHeartbeatInterval(),
	); hb != nil {
		defer hb.Wait()
		defer hb.Stop()
	}

	var readyErr error
	if arguments.Ready != nil {
		readyErr = arguments.Ready()
		if readyErr != nil {
			cancel()
		}
	}

	// Wait for either an OS shutdown signal or a shutdown command from the admin
	select {
	case <-ctx.Done():
		common.Info("Received shutdown signal")
		common.Info(fmt.Sprintf("Shutting down RAGFlow file syncer %s ...", *arguments.Name))
	case <-fileSyncer.ShutdownCh:
		common.Info(fmt.Sprintf("Received shutdown command from admin, stopping file syncer %s ...", *arguments.Name))
		cancel()
	case runErr := <-errorChannel:
		common.Error("Server failed; shutting down", runErr)
		return runErr
	}

	fileSyncer.Stop()
	common.Info(fmt.Sprintf("File syncer %s shutdown complete", *arguments.Name))

	return readyErr
}
