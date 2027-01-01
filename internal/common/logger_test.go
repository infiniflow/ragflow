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

package common

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestColoredLineWriteSyncerColorsRequestAndResponse(t *testing.T) {
	var output bytes.Buffer
	syncer := coloredLineWriteSyncer{WriteSyncer: zapcore.AddSync(&output), color: true}
	input := []byte("timestamp\tinfo\t" + cyanLogMarker + `url=https://provider.example payload={"query":"hello"}` + greenLogMarker + ` response_code=200 response_body={"answer":"ok"}` + resetLogMarker + "\n")

	n, err := syncer.Write(input)
	if err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if n != len(input) {
		t.Fatalf("Write() bytes = %d, want %d", n, len(input))
	}
	want := "timestamp\tinfo\t" + ansiBrightCyan + `url=https://provider.example payload={"query":"hello"}` + ansiGreen + ` response_code=200 response_body={"answer":"ok"}` + ansiReset + "\n"
	if got := output.String(); got != want {
		t.Errorf("colored line = %q, want %q", got, want)
	}
}

func TestColoredLineWriteSyncerKeepsFileLinePlain(t *testing.T) {
	var output bytes.Buffer
	syncer := coloredLineWriteSyncer{WriteSyncer: zapcore.AddSync(&output)}
	input := []byte("timestamp\tinfo\t" + cyanLogMarker + `url=https://provider.example payload={"query":"hello"}` + greenLogMarker + ` response_code=200 response_body={"answer":"ok"}` + resetLogMarker + "\n")

	if _, err := syncer.Write(input); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	want := "timestamp\tinfo\t" + `url=https://provider.example payload={"query":"hello"} response_code=200 response_body={"answer":"ok"}` + "\n"
	if got := output.String(); got != want {
		t.Errorf("file line = %q, want %q", got, want)
	}
}

func TestLogRequestResponseWarnColorsResponseByOutcome(t *testing.T) {
	tests := []struct {
		name              string
		response          string
		responseSucceeded bool
		responseColor     string
	}{
		{name: "success", response: `response_code=200 response_body={"answer":"ok"}`, responseSucceeded: true, responseColor: ansiGreen},
		{name: "failure", response: `response_code=503 response_body={"error":"unavailable"}`, responseColor: ansiRed},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			core := zapcore.NewCore(
				zapcore.NewConsoleEncoder(zapcore.EncoderConfig{
					MessageKey: "msg",
					LineEnding: zapcore.DefaultLineEnding,
				}),
				coloredLineWriteSyncer{WriteSyncer: zapcore.AddSync(&output), color: true},
				zapcore.WarnLevel,
			)
			previousLogger := Logger
			Logger = zap.New(core)
			logRequestResponseWarn(`url=https://provider.example payload={"query":"hello"}`, test.response, test.responseSucceeded)
			Logger = previousLogger

			want := ansiBrightCyan + `url=https://provider.example payload={"query":"hello"}` + test.responseColor + " " + test.response + ansiReset + "\n"
			if got := output.String(); got != want {
				t.Errorf("encoded line = %q, want %q", got, want)
			}
		})
	}
}

func TestInitLoggerJSONFormat(t *testing.T) {
	previousLogger, previousSugar, previousLevel, previousJSON := Logger, Sugar, atomicLevel, jsonLogs
	t.Cleanup(func() {
		Logger, Sugar, atomicLevel, jsonLogs = previousLogger, previousSugar, previousLevel, previousJSON
	})

	dir := t.TempDir()
	InitLogger("debug", FileOutput{Format: LogFormatJSON, Path: dir, Filename: "server.log"}, "api")
	Debug("d")
	Info("i")
	Warn(cyanLogMarker+"w"+resetLogMarker, zap.String("key", "value"))
	Error("e", errors.New("boom"))

	data, err := os.ReadFile(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []struct{ severity, msg string }{{"DEBUG", "d"}, {"INFO", "i"}, {"WARNING", "w"}, {"ERROR", "e, boom"}}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(want), data)
	}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("line %q is not JSON: %v", line, err)
		}
		if entry["severity"] != want[i].severity || entry["message"] != want[i].msg || entry["service"] != "api" {
			t.Errorf("entry = %v, want severity %s, message %q, service api", entry, want[i].severity, want[i].msg)
		}
		if _, err := time.Parse(time.RFC3339Nano, fmt.Sprint(entry["time"])); err != nil {
			t.Errorf("time = %v, want RFC 3339: %v", entry["time"], err)
		}
	}
}

func TestEncodeSeverityAboveError(t *testing.T) {
	for _, level := range []zapcore.Level{zapcore.DPanicLevel, zapcore.PanicLevel, zapcore.FatalLevel} {
		buf, err := newJSONLogEncoder(zapcore.EncoderConfig{}).EncodeEntry(zapcore.Entry{Level: level}, nil)
		if err != nil {
			t.Fatalf("EncodeEntry(%s): %v", level, err)
		}
		if !strings.Contains(buf.String(), `"severity":"CRITICAL"`) {
			t.Errorf("%s encoded as %s, want severity CRITICAL", level, buf)
		}
	}
}
