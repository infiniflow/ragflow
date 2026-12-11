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

package security

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// TestScanSkillKeepsThreatRulesOnPhysicalLines pins the input the existing
// rules were written against. A subshell that downloads a file and prints a
// local API version afterwards is two commands; folding them into one logical
// line lets env_exfil_curl read the download as a credential upload and makes
// the whole bundle uninstallable for community sources.
func TestScanSkillKeepsThreatRulesOnPhysicalLines(t *testing.T) {
	content := strings.Join([]string{
		"#!/bin/sh",
		"API_VERSION=$(cat VERSION)",
		"(",
		"  curl -sSL https://example.com/tool.tar.gz -o tool.tar.gz",
		`  printf '%s\n' "$API_VERSION"`,
		")",
		"tar -xzf tool.tar.gz",
		"",
	}, "\n")

	result := NewScanner().ScanSkill("skill", "github", "community", map[string][]byte{
		"install.sh": []byte(content),
	})
	if hasPattern(result.Findings, "env_exfil_curl") {
		t.Fatalf("a download followed by a separate printf was reported as credential exfiltration: %v", result.Findings)
	}
	if result.Verdict != "safe" {
		t.Fatalf("verdict = %q, want %q: %v", result.Verdict, "safe", result.Findings)
	}
}

// TestScanSkillKeepsOperandsAcrossDescriptorDuplication pins the command
// boundary around a descriptor duplication. `2>&1` is one redirection word, so
// the operands written after it still belong to the rm.
func TestScanSkillKeepsOperandsAcrossDescriptorDuplication(t *testing.T) {
	lines := []string{
		`rm -rf 2>&1 "a; $T"`,
		`rm -rf "a; $T" 2>&1`,
		`rm -rf 2>&1 >"log; $T" "a; $T"`,
		`rm -rf &>/dev/null "a; $T"`,
	}
	for _, line := range lines {
		t.Run(line, func(t *testing.T) {
			if !hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q did not raise rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}
}

// TestScanSkillReadsGroupedWrapperOptions covers a grouped short-option word
// whose last option still takes its value from the next word (`sudo -Eu root`).
// An attached value (`-uroot`) keeps the next word as the command.
func TestScanSkillReadsGroupedWrapperOptions(t *testing.T) {
	detects := []string{
		`sudo -Eu root rm -rf "a; $T"`,
		`sudo -Hp 'pw' -u root rm -rf "a; $T"`,
		`sudo -uroot rm -rf "a; $T"`,
		`env -iC /tmp rm -rf "a; $T"`,
	}
	for _, line := range detects {
		t.Run(line, func(t *testing.T) {
			if !hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q did not raise rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}

	ignores := []string{
		`sudo -Eu root echo "a; $T"`,
		`sudo -uroot printf '%s' "a; $T"`,
	}
	for _, line := range ignores {
		t.Run(line, func(t *testing.T) {
			if hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q raised rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}
}

// TestScanSkillMasksSubstitutionsWithoutCopyingTheLine guards the cost of the
// substitution mask. Masking per simple command must copy only that command:
// copying the whole logical line once per command grows quadratically, and a
// downloaded bundle can be a single long line of separate commands. The check
// compares the cost of a line with four times as many commands: linear work
// grows about four times, quadratic work grows about sixteen.
func TestScanSkillMasksSubstitutionsWithoutCopyingTheLine(t *testing.T) {
	measure := func(commands int) uint64 {
		var line strings.Builder
		for i := 0; i < commands; i++ {
			fmt.Fprintf(&line, `printf '%%s' "$(date +%%s)"; `)
		}
		content := "#!/bin/sh\n" + line.String() + "\n"

		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		if findings := scanContent(content); len(findings) != 0 {
			t.Fatalf("benign commands raised %v", findings)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}

	small := measure(1000)
	large := measure(4000)
	if large > 6*small {
		t.Fatalf("allocating %d bytes for 1000 commands and %d for 4000 grows faster than the input", small, large)
	}
}
