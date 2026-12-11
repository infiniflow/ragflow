//go:build desktop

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

package handler

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
)

// pickerTimeout bounds one native dialog. A user who walks away from an open
// dialog must not pin a request forever.
const pickerTimeout = 5 * time.Minute

var (
	pickerMu    sync.Mutex
	pickerInUse bool
)

// PickFolder opens the host's native folder chooser and returns the chosen
// absolute path.
//
// The dialog runs on the machine that owns the disk, which is exactly the
// machine the desktop sidecar runs on: the page is served from that process, so
// a plain request can open a dialog there. It exists only in the desktop build;
// a deployed cluster has no business opening dialogs on a user's desktop.
func PickFolder(c *gin.Context) {
	pickerMu.Lock()
	if pickerInUse {
		pickerMu.Unlock()
		common.RespondError(c, common.CodeDataError, "a folder dialog is already open")
		return
	}
	pickerInUse = true
	pickerMu.Unlock()
	defer func() {
		pickerMu.Lock()
		pickerInUse = false
		pickerMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(c.Request.Context(), pickerTimeout)
	defer cancel()

	path, err := chooseFolder(ctx)
	if errors.Is(err, errPickerCancelled) {
		common.RespondSuccess(c, gin.H{"cancelled": true}, "")
		return
	}
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"path": path}, "")
}

// errPickerCancelled reports that the user closed the dialog without choosing.
var errPickerCancelled = errors.New("folder selection cancelled")

// chooseFolder runs the platform's own dialog rather than reimplementing one:
// each system already grants the permission the chosen folder needs.
func chooseFolder(ctx context.Context) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return runPicker(ctx, "osascript", "-e",
			`POSIX path of (choose folder with prompt "Choose a folder to index")`)
	case "windows":
		const script = `Add-Type -AssemblyName System.Windows.Forms; ` +
			`$dialog = New-Object System.Windows.Forms.FolderBrowserDialog; ` +
			`$dialog.Description = 'Choose a folder to index'; ` +
			`if ($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $dialog.SelectedPath }`
		return runPicker(ctx, "powershell", "-NoProfile", "-STA", "-Command", script)
	default:
		if path, err := runPicker(ctx, "zenity", "--file-selection", "--directory",
			"--title=Choose a folder to index"); err == nil {
			return path, nil
		} else if !errors.Is(err, exec.ErrNotFound) {
			return "", err
		}
		return runPicker(ctx, "kdialog", "--getexistingdirectory", ".")
	}
}

// runPicker executes one dialog command. An empty result means the user
// cancelled, which every platform reports the same way: exit code 1 and no
// output (osascript prints "false" when cancelled, hence the check below).
func runPicker(ctx context.Context, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	output, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", errPickerCancelled
		}
		return "", fmt.Errorf("open the folder dialog with %s: %w", name, err)
	}
	path := strings.TrimSpace(string(output))
	if path == "" || strings.EqualFold(path, "false") {
		return "", errPickerCancelled
	}
	return path, nil
}
