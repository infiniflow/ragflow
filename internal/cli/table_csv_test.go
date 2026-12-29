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

package cli

import (
	"encoding/csv"
	"io"
	"os"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stdout := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = stdout }()
	fn()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestParseArgsOutputFormatCSV(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want OutputFormat
	}{
		{"short flag", []string{"-o", "csv"}, OutputFormatCSV},
		{"long flag", []string{"--output", "csv"}, OutputFormatCSV},
		{"plain unchanged", []string{"-o", "plain"}, OutputFormatPlain},
		{"json unchanged", []string{"--output", "json"}, OutputFormatJSON},
		{"table unchanged", []string{"-o", "table"}, OutputFormatTable},
		{"unknown still table", []string{"-o", "yaml"}, OutputFormatTable},
		{"default plain", []string{}, OutputFormatPlain},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseArgs(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.OutputFormat != tc.want {
				t.Errorf("OutputFormat = %q, want %q", cfg.OutputFormat, tc.want)
			}
		})
	}
}

func TestParseArgsCommandModeStripsOutputFlag(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantCmd string
		wantFmt OutputFormat
	}{
		{"leading short", []string{"-o", "csv", "ls", "datasets"}, "ls datasets", OutputFormatCSV},
		{"leading long", []string{"--output", "csv", "ls", "datasets"}, "ls datasets", OutputFormatCSV},
		{"trailing short", []string{"ls", "datasets", "-o", "csv"}, "ls datasets", OutputFormatCSV},
		{"json also stripped", []string{"-o", "json", "ls", "datasets"}, "ls datasets", OutputFormatJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseArgs(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.OutputFormat != tc.wantFmt {
				t.Errorf("OutputFormat = %q, want %q", cfg.OutputFormat, tc.wantFmt)
			}
			if cfg.Command == nil {
				t.Fatal("Command is nil")
			}
			if *cfg.Command != tc.wantCmd {
				t.Errorf("Command = %q, want %q", *cfg.Command, tc.wantCmd)
			}
			cmd, err := NewParser(*cfg.Command).Parse(CommandMode)
			if err != nil {
				t.Fatalf("Parse(CommandMode) error = %v", err)
			}
			if cmd == nil || cmd.Type != "file_system_command" {
				t.Fatalf("parsed command = %#v, want file_system_command", cmd)
			}
		})
	}
}

func TestParseArgsAPIPreservesExplicitOutputFormat(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantFmt OutputFormat
		wantCmd string
	}{
		{"csv before api", []string{"-o", "csv", "--api", "LIST", "DATASETS"}, OutputFormatCSV, "LIST DATASETS"},
		{"csv after api", []string{"--api", "-o", "csv", "LIST", "DATASETS"}, OutputFormatCSV, "LIST DATASETS"},
		{"api default table", []string{"--api", "LIST", "DATASETS"}, OutputFormatTable, "LIST DATASETS"},
		{"json before api", []string{"-o", "json", "--api"}, OutputFormatJSON, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseArgs(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.CLIMode != APIMode {
				t.Errorf("CLIMode = %q, want %q", cfg.CLIMode, APIMode)
			}
			if cfg.OutputFormat != tc.wantFmt {
				t.Errorf("OutputFormat = %q, want %q", cfg.OutputFormat, tc.wantFmt)
			}
			if tc.wantCmd == "" {
				if cfg.Command != nil {
					t.Errorf("Command = %q, want nil", *cfg.Command)
				}
				return
			}
			if cfg.Command == nil {
				t.Fatal("Command is nil")
			}
			if *cfg.Command != tc.wantCmd {
				t.Errorf("Command = %q, want %q", *cfg.Command, tc.wantCmd)
			}
		})
	}
}

func TestPrintUsageMentionsCSV(t *testing.T) {
	out := captureStdout(t, PrintUsage)
	if !strings.Contains(out, "table, plain, json, csv") {
		t.Fatalf("usage missing csv format: %s", out)
	}
}

func TestPrintTableSimpleByFormat_CSVEmpty(t *testing.T) {
	out := captureStdout(t, func() {
		PrintTableSimpleByFormat(nil, OutputFormatCSV)
	})
	if out != "" {
		t.Errorf("empty CSV = %q, want empty document", out)
	}
	out = captureStdout(t, func() {
		PrintTableSimpleByFormat([]map[string]interface{}{}, OutputFormatCSV)
	})
	if out != "" {
		t.Errorf("empty slice CSV = %q, want empty document", out)
	}
}

func TestPrintTableSimpleByFormat_CSVQuoting(t *testing.T) {
	data := []map[string]interface{}{
		{"id": 1, "note": "hello, world", "title": "ok"},
		{"id": 2, "note": `say "hi"`, "title": "ok"},
		{"id": 3, "note": "line1\nline2", "title": "ok"},
	}
	out := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatCSV)
	})
	want := "id,note,title\r\n" +
		"1,\"hello, world\",ok\r\n" +
		"2,\"say \"\"hi\"\"\",ok\r\n" +
		"3,\"line1\nline2\",ok\r\n"
	if out != want {
		t.Errorf("CSV = %q, want %q", out, want)
	}
	records, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll: %v", err)
	}
	if len(records) != 4 {
		t.Fatalf("records = %d, want 4 (header + 3 rows)", len(records))
	}
	if got := records[1][1]; got != "hello, world" {
		t.Errorf("quoted comma field = %q", got)
	}
	if got := records[2][1]; got != `say "hi"` {
		t.Errorf("quoted quote field = %q", got)
	}
	if got := records[3][1]; got != "line1\nline2" {
		t.Errorf("quoted newline field = %q", got)
	}
}

func TestPrintTableSimpleByFormat_CSVTypedColumns(t *testing.T) {
	data := []map[string]interface{}{
		{"name": "alpha", "count": 2, "ratio": 1.5, "ok": true},
		{"name": "beta", "count": int64(10), "ratio": float64(0), "ok": false},
	}
	out := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatCSV)
	})
	want := "count,name,ok,ratio\r\n" +
		"2,alpha,true,1.5\r\n" +
		"10,beta,false,0\r\n"
	if out != want {
		t.Errorf("CSV = %q, want %q", out, want)
	}
}

func TestPrintTableSimpleByFormat_CSVUTF8(t *testing.T) {
	data := []map[string]interface{}{
		{"city": "München", "label": "中文"},
		{"city": "São Paulo", "label": "日本語"},
	}
	out := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatCSV)
	})
	want := "city,label\r\nMünchen,中文\r\nSão Paulo,日本語\r\n"
	if out != want {
		t.Errorf("CSV = %q, want %q", out, want)
	}
}

func TestPrintTableSimpleByFormat_CSVMatchesTableColumnOrder(t *testing.T) {
	data := []map[string]interface{}{
		{"zeta": "z", "alpha": "a", "mu": "m"},
	}
	csvOut := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatCSV)
	})
	plainOut := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatPlain)
	})
	csvHeader := strings.Split(strings.TrimSuffix(strings.Split(csvOut, "\n")[0], "\r"), ",")
	plainHeader := strings.Fields(strings.Split(plainOut, "\n")[0])
	if strings.Join(csvHeader, " ") != strings.Join(plainHeader, " ") {
		t.Errorf("csv columns %v, plain columns %v", csvHeader, plainHeader)
	}
}

func TestPrintTableSimpleByFormat_CSVLosslessFormulaLikeValues(t *testing.T) {
	data := []map[string]interface{}{
		{"name": "=1+1", "score": -1.5, "tag": "@mention", "note": "+ok"},
	}
	out := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatCSV)
	})
	want := "name,note,score,tag\r\n=1+1,+ok,-1.5,@mention\r\n"
	if out != want {
		t.Errorf("CSV = %q, want %q", out, want)
	}
	records, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2", len(records))
	}
	if records[1][0] != "=1+1" || records[1][1] != "+ok" || records[1][2] != "-1.5" || records[1][3] != "@mention" {
		t.Errorf("round-trip cells = %v", records[1])
	}
}

func TestPrintTableSimpleByFormat_CSVPreservesLineBreaksInCells(t *testing.T) {
	data := []map[string]interface{}{
		{"cr": "a\rb", "crlf": "a\r\nb", "lf": "a\nb"},
	}
	out := captureStdout(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatCSV)
	})
	want := "cr,crlf,lf\r\n\"a\rb\",\"a\r\nb\",\"a\nb\"\r\n"
	if out != want {
		t.Errorf("CSV = %q, want %q", out, want)
	}
}
