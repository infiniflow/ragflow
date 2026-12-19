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

package handler

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// pickerScript writes an executable stand-in for a platform dialog tool and
// returns its name, so runPicker resolves it through PATH exactly as it would
// resolve zenity or osascript.
func pickerScript(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return name
}

// The two outcomes the endpoint must tell apart: the user closed the panel, and
// the tool could not start. Reporting the second as the first is what makes the
// button answer nothing at all.
func TestRunPickerDistinguishesCancelFromFailure(t *testing.T) {
	cancel := pickerScript(t, "picker-cancel", "exit 1")
	cancelWithGTKWarning := pickerScript(t, "picker-cancel-warning",
		"echo 'Gtk-Message: GtkDialog mapped without a transient parent. This is discouraged.' >&2; exit 1")
	noDisplay := pickerScript(t, "picker-no-display",
		"echo 'Gtk-WARNING **: Failed to open display' >&2; exit 1")
	broken := pickerScript(t, "picker-broken", "echo 'symbol lookup error' >&2; exit 127")
	picked := pickerScript(t, "picker-picked", "echo /tmp/chosen")

	for _, name := range []string{cancel, cancelWithGTKWarning} {
		if _, err := runPicker(context.Background(), name); !errors.Is(err, errPickerCancelled) {
			t.Fatalf("%s: a closed dialog must be a cancel even with GTK warnings, got %v", name, err)
		}
	}
	if _, err := runPicker(context.Background(), noDisplay); !errors.Is(err, errNoInteractiveDesktop) {
		t.Fatalf("no display must map to errNoInteractiveDesktop, got %v", err)
	}
	if _, err := runPicker(context.Background(), broken); err == nil || errors.Is(err, errPickerCancelled) || errors.Is(err, errNoInteractiveDesktop) {
		t.Fatalf("a broken tool must be reported as a failure, got %v", err)
	} else if !strings.Contains(err.Error(), "symbol lookup error") {
		t.Fatalf("the tool's own message must survive in %q", err.Error())
	}
	path, err := runPicker(context.Background(), picked)
	if err != nil || path != "/tmp/chosen" {
		t.Fatalf("picked path = %q, %v", path, err)
	}
}

func TestRunPickerReportsMissingBinary(t *testing.T) {
	_, err := runPicker(context.Background(), "picker-that-does-not-exist")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing tool must stay errors.Is(err, exec.ErrNotFound) for the kdialog fallback, got %v", err)
	}
}

// An AppImage exports its own library tree; the system dialog must not inherit
// it, or it loads the bundle's GTK and dies before drawing.
func TestDialogEnvDropsBundleLoaderPaths(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AppImage loader variables only exist on linux")
	}
	bundle := t.TempDir()
	t.Setenv("APPDIR", bundle)
	t.Setenv("LD_LIBRARY_PATH", bundle+"/usr/lib:/usr/lib/x86_64-linux-gnu")
	t.Setenv("GTK_PATH", bundle+"/usr/lib/gtk-3.0")
	t.Setenv("GIO_MODULE_DIR", bundle+"/usr/lib/gio/modules")
	t.Setenv("GDK_PIXBUF_MODULE_FILE", bundle+"/lib/gdk-pixbuf/loaders.cache")
	t.Setenv("DISPLAY", ":7")

	env := map[string]string{}
	for _, entry := range dialogEnv() {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}

	if got := env["LD_LIBRARY_PATH"]; got != "/usr/lib/x86_64-linux-gnu" {
		t.Fatalf("LD_LIBRARY_PATH = %q, want the system entry only", got)
	}
	for _, name := range []string{"GTK_PATH", "GIO_MODULE_DIR", "GDK_PIXBUF_MODULE_FILE"} {
		if _, ok := env[name]; ok {
			t.Fatalf("%s must not reach the system dialog: %q", name, env[name])
		}
	}
	if env["DISPLAY"] != ":7" {
		t.Fatalf("DISPLAY must be inherited, got %q", env["DISPLAY"])
	}
}
