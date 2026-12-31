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

//go:build desktop

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/server"
	"ragflow/internal/server/bootstrap"
	"ragflow/internal/webui"
)

// uiServer holds the once-per-process UI startup: every service calls the ready
// hook, but the listener and the ready file must exist exactly once.
var uiServer struct {
	once sync.Once
	err  error
	url  string
}

var daemonRuntimeRegistration sync.Once

// startUIServer serves the bundled frontend on a loopback port and, when
// --ui-ready-file was given, writes the URL there so the window shell knows what
// to load. It runs from the ready hook: the UI proxies to the API and admin
// servers, so it must start after they listen.
// desktopWebCSP is the Content-Security-Policy for the bundled frontend when
// it is served over plain loopback HTTP (Tauri's own CSP setting only applies
// to tauri:// pages). Scripts must come from the bundle itself; styles allow
// inline attributes for the component libraries; workers and wasm are allowed
// for pdf.js and Monaco.
const desktopWebCSP = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; " +
	"font-src 'self' data:; worker-src 'self' blob:; child-src 'self' blob:; " +
	"connect-src 'self' ws://127.0.0.1:* ws://localhost:* http://127.0.0.1:* http://localhost:*; " +
	"object-src 'none'; base-uri 'self'; frame-ancestors 'none'"

func StartUIServer(ctx context.Context, arguments *bootstrap.ServerArgs) error {
	daemonRuntimeRegistration.Do(func() {
		go func() {
			<-ctx.Done()
			RemoveOwnDaemonRuntime()
		}()
	})
	if arguments.UI == nil || !*arguments.UI {
		if err := PublishDaemonRuntime(arguments, ""); err != nil {
			common.Warn("publish daemon runtime file failed", zap.Error(err))
		}
		return nil
	}
	uiServer.once.Do(func() {
		cfg := server.GetConfig()
		apiAddr := bootstrap.GetDesktopBoundAPIAddr()
		if apiAddr == "" {
			apiAddr = loopback(cfg.GetAPIServerConfig().HTTPPort)
		}
		uiURL, shutdown, err := webui.Listen("127.0.0.1:0", webui.Options{
			APIAddr:               apiAddr,
			DisableAdmin:          true,
			ContentSecurityPolicy: desktopWebCSP,
			LoopbackHostOnly:      true,
		})
		if err != nil {
			uiServer.err = fmt.Errorf("serve the web UI: %w", err)
			return
		}
		go func() {
			<-ctx.Done()
			shutdown()
		}()
		common.Info("Web UI served", zap.String("url", uiURL))
		uiServer.url = uiURL
		if arguments.UIReadyFile != nil && *arguments.UIReadyFile != "" {
			if err := writeUIReadyFile(*arguments.UIReadyFile, uiReady{URL: uiURL, PID: os.Getpid()}); err != nil {
				uiServer.err = fmt.Errorf("write the UI ready file: %w", err)
				return
			}
		}
	})
	if uiServer.err == nil {
		if err := PublishDaemonRuntime(arguments, uiServer.url); err != nil {
			common.Warn("publish daemon runtime file failed", zap.Error(err))
		}
	}
	return uiServer.err
}

func loopback(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// uiReady is what the shell reads to find the window's URL or a fatal startup
// error.
type uiReady struct {
	URL   string `json:"url,omitempty"`
	PID   int    `json:"pid"`
	Error string `json:"error,omitempty"`
}

// writeUIReadyFile publishes the URL. The shell watches for this file and
// re-parses it until it is complete, so a torn write only costs one poll; the
// temp-and-rename keeps that from happening in the first place.
func writeUIReadyFile(path string, ready uiReady) error {
	payload, err := json.Marshal(ready)
	if err != nil {
		return err
	}
	return writeJSONAtomic(path, payload)
}

func writeJSONAtomic(path string, payload []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	if err := renameAtomicReplace(tmp, path); err == nil {
		return nil
	}
	// Windows refuses the rename when the reader has the target open; fall back
	// to a plain write when the target is already known to this process.
	_ = os.Remove(tmp)
	return os.WriteFile(path, payload, 0o600)
}

// ReportDesktopStartupError publishes a fatal startup failure to the shell's
// ready file so the window can show the error immediately instead of waiting
// for its readiness timeout.
func ReportDesktopStartupError(arguments *bootstrap.ServerArgs, cause error) {
	if arguments == nil || arguments.UIReadyFile == nil || *arguments.UIReadyFile == "" || cause == nil {
		return
	}
	_ = writeUIReadyFile(*arguments.UIReadyFile, uiReady{PID: os.Getpid(), Error: cause.Error()})
}

var shutdownState struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// SetDesktopShutdownCancel registers the process-wide cancel function that
// triggers graceful shutdown (the same path as SIGTERM).
func SetDesktopShutdownCancel(cancel context.CancelFunc) {
	shutdownState.mu.Lock()
	shutdownState.cancel = cancel
	shutdownState.mu.Unlock()
}

// TriggerDesktopShutdown cancels the root context asynchronously so the HTTP
// response asking for shutdown is flushed before listeners close.
func TriggerDesktopShutdown() bool {
	shutdownState.mu.Lock()
	cancel := shutdownState.cancel
	shutdownState.mu.Unlock()
	if cancel == nil {
		return false
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()
	return true
}
