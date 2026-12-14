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
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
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
	// The dialog would appear on this machine's screen, so only this machine's
	// page may ask for it.
	if !hostLocalOnly(c) {
		return
	}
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
	// A session without a desktop is not a request the user can retry: answer
	// with the capability it lacks so the page can fall back to its own browser
	// instead of showing an error for a button that can never work there.
	if errors.Is(err, errNoInteractiveDesktop) {
		common.RespondSuccess(c, gin.H{"unavailable": true, "reason": err.Error()}, "")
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

// errNoInteractiveDesktop reports the one failure the user can act on: this
// process has no desktop, so no dialog can appear and the path has to be typed.
var errNoInteractiveDesktop = errors.New(
	"this session cannot open a folder dialog (no interactive desktop); type the folder path instead")

// pickerNoDesktopMarker is what the Windows script prints when it refuses to
// open a dialog. The marker travels on stderr because the dialog never starts,
// so nothing else can report the reason.
const pickerNoDesktopMarker = "NO_INTERACTIVE_DESKTOP"

// chooseFolder runs the platform's own dialog rather than reimplementing one:
// each system already grants the permission the chosen folder needs.
func chooseFolder(ctx context.Context) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return runPicker(ctx, "osascript", "-e",
			`POSIX path of (choose folder with prompt "Choose a folder to index")`)
	case "windows":
		// Two things the one-liner has to do besides drawing the dialog:
		//
		//   - answer with UTF-8. PowerShell writes its streams in the console
		//     code page, so a chosen path holding non-ASCII characters (or a
		//     .NET error message) would arrive as mojibake;
		//   - refuse up front when the session has no window station to draw on
		//     (a service, an ssh shell). WinForms would otherwise raise its own
		//     "not running in UserInteractive mode ... ServiceNotification or
		//     DefaultDesktopOnly" text, which never says what the user can do.
		const script = `[Console]::OutputEncoding = [Text.Encoding]::UTF8; ` +
			`if (-not [Environment]::UserInteractive) { [Console]::Error.WriteLine('` + pickerNoDesktopMarker + `'); exit 3 }; ` +
			`Add-Type -AssemblyName System.Windows.Forms; ` +
			`$dialog = New-Object System.Windows.Forms.FolderBrowserDialog; ` +
			`$dialog.Description = 'Choose a folder to index'; ` +
			`if ($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $dialog.SelectedPath }`
		return runPicker(ctx, "powershell", "-NoProfile", "-STA", "-Command", script)
	default:
		path, err := runPicker(ctx, "zenity", "--file-selection", "--directory",
			"--title=Choose a folder to index")
		if err == nil || errors.Is(err, errPickerCancelled) || !errors.Is(err, exec.ErrNotFound) {
			return path, err
		}
		return runPicker(ctx, "kdialog", "--getexistingdirectory", ".")
	}
}

// runPicker executes one dialog command. Two outcomes look alike at the process
// level and must not be confused:
//
//   - the user closed the dialog: exit status 1 and nothing on stderr, or the
//     message osascript prints for a cancelled panel;
//   - the tool never ran: no display, a GTK module pointing at the wrong
//     library, no binary at all.
//
// Answering the second with the first is what leaves the button silent: the
// endpoint reports "cancelled", so the page has neither a path nor an error to
// show.
func runPicker(ctx context.Context, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Env = dialogEnv()
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		if strings.Contains(stderr.String(), pickerNoDesktopMarker) {
			return "", errNoInteractiveDesktop
		}
		if pickerCancelled(name, err, stderr.String()) {
			return "", errPickerCancelled
		}
		return "", pickerFailure(name, err, stderr.String())
	}
	path := strings.TrimSpace(string(output))
	if path == "" || strings.EqualFold(path, "false") {
		return "", errPickerCancelled
	}
	return path, nil
}

// pickerCancelled reports whether the failed run is the user closing the panel
// on purpose rather than the dialog failing to start.
func pickerCancelled(name string, err error, stderr string) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		return false
	}
	message := strings.TrimSpace(stderr)
	if message == "" {
		return true
	}
	// osascript is the one tool that explains a cancel on stderr; -128 is the
	// "user canceled" code every AppleScript command returns.
	return name == "osascript" &&
		(strings.Contains(message, "User canceled") || strings.Contains(message, "(-128)"))
}

// pickerFailure describes why the dialog never appeared, quoting the tool's own
// first message line: the page shows this to the user, so the actionable part
// must survive ("Failed to open display") instead of a generic failure.
func pickerFailure(name string, err error, stderr string) error {
	message := strings.TrimSpace(stderr)
	if message == "" {
		return fmt.Errorf("open the folder dialog with %s: %w", name, err)
	}
	if line, _, ok := strings.Cut(message, "\n"); ok {
		message = strings.TrimSpace(line)
	}
	return fmt.Errorf("open the folder dialog with %s: %w: %s", name, err, message)
}

// dialogEnv is the environment handed to the platform dialog tool.
//
// On Linux the app ships as an AppImage, whose runner points LD_LIBRARY_PATH and
// the GTK module variables into the bundle. The dialog is a system binary built
// against the system GTK, so those pointers make it load the bundle's copy and
// die before it draws — the dialog never appears and the click looks
// unanswered. Only the variables that redirect library and module loading are
// dropped; display, session bus and locale are inherited untouched.
func dialogEnv() []string {
	env := os.Environ()
	if runtime.GOOS != "linux" {
		return env
	}
	env = withSessionDisplay(env)
	appDir := os.Getenv("APPDIR")
	kept := make([]string, 0, len(env))
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if dialogEnvDropped[name] {
			continue
		}
		switch name {
		case "LD_LIBRARY_PATH":
			paths := make([]string, 0, len(value))
			for _, dir := range strings.Split(value, ":") {
				if dir == "" || bundlePath(dir, appDir) {
					continue
				}
				paths = append(paths, dir)
			}
			if len(paths) == 0 {
				continue
			}
			entry = name + "=" + strings.Join(paths, ":")
		case "LD_PRELOAD":
			if bundlePath(value, appDir) {
				continue
			}
		}
		kept = append(kept, entry)
	}
	return kept
}

// withSessionDisplay fills in the display the desktop session owns when the
// process was started outside it — over ssh, from a service, from another tty.
// The dialog is a GUI client of its own: without a display it exits before it
// draws while the rest of the app keeps working, so the click looks unanswered.
// An explicitly named display is never overridden, and nothing is added when the
// host has no session to attach to.
func withSessionDisplay(env []string) []string {
	if envValue(env, "DISPLAY") != "" || envValue(env, "WAYLAND_DISPLAY") != "" {
		return env
	}
	runtimeDir := fmt.Sprintf("/run/user/%d", os.Getuid())
	name, value := discoverDisplay(runtimeDir, "/tmp/.X11-unix")
	if name == "" {
		return env
	}
	if name == "WAYLAND_DISPLAY" {
		env = append(env, "XDG_RUNTIME_DIR="+runtimeDir)
	}
	return append(env, name+"="+value)
}

// discoverDisplay names the display a session on this host owns: a Wayland
// compositor socket when one exists, otherwise the first X socket.
func discoverDisplay(runtimeDir, x11Dir string) (string, string) {
	if sockets, _ := filepath.Glob(filepath.Join(runtimeDir, "wayland-*")); len(sockets) > 0 {
		sort.Strings(sockets)
		return "WAYLAND_DISPLAY", filepath.Base(sockets[0])
	}
	if sockets, _ := filepath.Glob(filepath.Join(x11Dir, "X*")); len(sockets) > 0 {
		sort.Strings(sockets)
		return "DISPLAY", ":" + strings.TrimPrefix(filepath.Base(sockets[0]), "X")
	}
	return "", ""
}

// envValue returns the value an environment slice carries for name.
func envValue(env []string, name string) string {
	prefix := name + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

// dialogEnvDropped names the variables that point GTK and GIO at one tree's
// libraries and modules.
var dialogEnvDropped = map[string]bool{
	"GTK_PATH":               true,
	"GTK_MODULES":            true,
	"GTK3_MODULES":           true,
	"GTK_DATA_PREFIX":        true,
	"GTK_EXE_PREFIX":         true,
	"GIO_MODULE_DIR":         true,
	"GIO_EXTRA_MODULES":      true,
	"GDK_PIXBUF_MODULE_FILE": true,
	"GDK_PIXBUF_MODULEDIR":   true,
}

// bundlePath reports whether a loader path points into the packaged app rather
// than the system. APPDIR is empty when the app was started some other way, so
// the AppImage mount point is the fallback.
func bundlePath(path, appDir string) bool {
	return (appDir != "" && strings.HasPrefix(path, appDir)) ||
		strings.Contains(path, "/.mount_")
}
