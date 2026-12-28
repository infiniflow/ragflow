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

package bootstrap

import "sync"

var desktopBoundAPIAddr struct {
	mu   sync.Mutex
	addr string
}

// SetDesktopBoundAPIAddr records the loopback address the desktop API listener
// actually bound (which differs from the configured port when port 0 is used).
func SetDesktopBoundAPIAddr(addr string) {
	desktopBoundAPIAddr.mu.Lock()
	desktopBoundAPIAddr.addr = addr
	desktopBoundAPIAddr.mu.Unlock()
}

// GetDesktopBoundAPIAddr returns the bound desktop API address, or "" if the
// API listener has not bound yet.
func GetDesktopBoundAPIAddr() string {
	desktopBoundAPIAddr.mu.Lock()
	defer desktopBoundAPIAddr.mu.Unlock()
	return desktopBoundAPIAddr.addr
}
