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

//go:build desktop && darwin

package syncer

/*
#include <pthread/qos.h>
#include <pthread.h>

static int ragflow_thread_qos(int *relative_priority) {
    qos_class_t qos = QOS_CLASS_UNSPECIFIED;
    int rel = 0;
    if (pthread_get_qos_class_np(pthread_self(), &qos, &rel) != 0) {
        return 0;
    }
    if (relative_priority != NULL) {
        *relative_priority = rel;
    }
    return (int)qos;
}

static int ragflow_set_thread_qos(int qos, int relative_priority) {
    return (int)pthread_set_qos_class_self_np((qos_class_t)qos, relative_priority);
}
*/
import "C"

import "runtime"

func currentDarwinThreadPriority() int {
	return int(C.ragflow_thread_qos(nil))
}

// withBackgroundThreadPriority lowers ONLY the calling OS thread's QoS class to
// QOS_CLASS_UTILITY on macOS (process-wide nice(2) would also slow foreground
// API/UI work in the shared desktop process, and PRIO_DARWIN_THREAD clears QoS
// on modern macOS). The goroutine is pinned to that thread and the original QoS
// class and relative priority are restored before it returns to Go's pool.
// Priority lowering is strictly best-effort: failures never block execution.
func withBackgroundThreadPriority(fn func()) {
	runtime.LockOSThread()
	var rel C.int
	origQoS := int(C.ragflow_thread_qos(&rel))
	origRel := int(rel)
	lowered := false
	if origQoS != int(C.QOS_CLASS_UNSPECIFIED) {
		if C.ragflow_set_thread_qos(C.int(C.QOS_CLASS_UTILITY), 0) == 0 {
			lowered = true
		}
	}
	defer func() {
		if lowered {
			_ = C.ragflow_set_thread_qos(C.int(origQoS), C.int(origRel))
		}
		runtime.UnlockOSThread()
	}()
	fn()
}
