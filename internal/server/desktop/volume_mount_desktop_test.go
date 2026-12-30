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
	"runtime"
	"syscall"
	"testing"
)

func TestVolumeRootMountedRejectsPlainDirectory(t *testing.T) {
	dir := t.TempDir() // ordinary directory on the system disk, NOT a mount point
	if runtime.GOOS != "windows" {
		if volumeRootMounted(dir) {
			t.Fatalf("volumeRootMounted(%s) = true for an ordinary non-mount directory", dir)
		}
	}
	// Pure device-boundary check: same dev as parent is not a mount point.
	fakeSame := func(string) (uint64, bool) { return 42, true }
	if deviceMountPoint("/mnt/usb", fakeSame) {
		t.Fatal("same device ID as parent must not count as a mount point")
	}
	fakeDiff := func(p string) (uint64, bool) {
		if p == "/mnt/usb" {
			return 99, true
		}
		return 42, true
	}
	if !deviceMountPoint("/mnt/usb", fakeDiff) {
		t.Fatal("different device ID from parent must count as a mount point")
	}
}

func TestMountInfoListsRootUnescapesSpaces(t *testing.T) {
	sample := `36 25 0:32 / /mnt/my\040usb rw,relatime - ext4 /dev/sdb1 rw`
	if !mountInfoListsRoot(sample, "/mnt/my usb") {
		t.Fatal("mountInfoListsRoot failed to unescape \\040 space and match mount point")
	}
	if mountInfoListsRoot(sample, "/mnt/other") {
		t.Fatal("mountInfoListsRoot matched a non-listed path")
	}
}

func TestShouldRetryAtomicRenameOnWindowsLocks(t *testing.T) {
	if !shouldRetryAtomicRenameForOS("windows", syscall.Errno(32)) ||
		!shouldRetryAtomicRenameForOS("windows", syscall.Errno(5)) ||
		!shouldRetryAtomicRenameForOS("windows", syscall.Errno(33)) {
		t.Fatal("Windows lock/sharing/access-denied errors 5/32/33 should be retried")
	}
	if shouldRetryAtomicRenameForOS("windows", syscall.Errno(2)) {
		t.Fatal("file-not-found should not be retried")
	}
	if shouldRetryAtomicRenameForOS("darwin", syscall.Errno(32)) {
		t.Fatal("non-Windows OS should not take Windows rename retry branch")
	}
}
