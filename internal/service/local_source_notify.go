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

import "sync/atomic"

// localSourceListener is how the API layer tells the desktop file watcher that
// the set of local sources changed, without importing the syncer (which imports
// this package). The desktop build installs one; other builds leave it nil.
var localSourceListener atomic.Value // func()

// SetLocalSourceListener installs the watcher's wake-up callback.
func SetLocalSourceListener(listener func()) {
	if listener == nil {
		return
	}
	localSourceListener.Store(listener)
}

// NotifyLocalSourceChanged asks the watcher to pick up a source that was just
// added or removed. Without it a newly created source is only watched after the
// next periodic re-check, so changes made in the first minutes go unnoticed
// until the scan interval elapses.
func NotifyLocalSourceChanged() {
	if listener, ok := localSourceListener.Load().(func()); ok && listener != nil {
		listener()
	}
}
