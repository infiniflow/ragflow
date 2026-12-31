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
	"time"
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
			findings := scanLine(line)
			var operands []string
			for _, finding := range findings {
				if finding.PatternID == "rm_quoted_expansion" {
					operands = append(operands, finding.Match)
				}
			}
			// A redirection target written in the same word as its operator
			// (`>"log; $T"`) is not an operand of the rm, so the report must
			// name the operand the command actually deletes.
			if len(operands) != 1 || operands[0] != `"a; $T"` {
				t.Fatalf("%q reported operands %v, want only %q", line, operands, `"a; $T"`)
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

// A comment that ends the file has no newline to close it. The shell ignores
// the text either way, so a substitution written there is not a command. The
// double-quoted substitution pass runs before the code mask, which is why the
// comment has to be dropped from the logical line itself.
func TestScanSkillIgnoresACommentThatEndsTheFile(t *testing.T) {
	for _, content := range []string{
		"#!/bin/sh\nprintf outer # \"$(rm -rf \"a; $T\")\"\n",
		"#!/bin/sh\nprintf outer # \"$(rm -rf \"a; $T\")\"",
	} {
		if findings := scanContent(content); hasPattern(findings, "rm_quoted_expansion") {
			t.Fatalf("comment text %q raised rm_quoted_expansion: %v", content, findings)
		}
	}
}

// A substitution that spans the physical lines of a here-document body is
// reported on the line its operand was written on, not on the opener's line.
func TestScanSkillReportsTheHereDocumentLineOfTheOperand(t *testing.T) {
	content := "#!/bin/sh\ncat <<EOF\n$(\nrm -rf \"a; $T\"\n)\nEOF\n"
	got := 0
	for _, finding := range scanContent(content) {
		if finding.PatternID == "rm_quoted_expansion" {
			got = finding.Line
		}
	}
	if got != 4 {
		t.Fatalf("rm_quoted_expansion line = %d, want 4: %v", got, scanContent(content))
	}
}

// A body line that is itself `\`-continued spans several physical lines, so the
// next body line does not start one line below the folded one. The operand must
// still be reported on the line it was written on.
func TestScanSkillReportsTheOperandLineAfterAFoldedHeredocLine(t *testing.T) {
	content := "#!/bin/sh\ncat <<EOF\n$(\nprintf ok \\\nignored\nrm -rf \"a; $T\"\n)\nEOF\n"
	got := 0
	for _, finding := range scanContent(content) {
		if finding.PatternID == "rm_quoted_expansion" {
			got = finding.Line
		}
	}
	if got != 6 {
		t.Fatalf("rm_quoted_expansion line = %d, want 6: %v", got, scanContent(content))
	}
}

// A descriptor duplication keeps the segment open in every spelling the shell
// accepts: either direction, a blank before the descriptor, a closed descriptor
// and the `>|` clobber operator. An operand written after one of them still
// belongs to the rm, and the redirection target is never the deletion target.
func TestScanSkillKeepsOperandsAfterEveryDescriptorForm(t *testing.T) {
	for _, line := range []string{
		`rm -rf 2>& 1 "a; $T"`,
		`rm -rf 1>& 2 "a; $T"`,
		`rm -rf 2>&- "a; $T"`,
		`rm -rf <& 0 "a; $T"`,
		`rm -rf >| "log; $T" "a; $T"`,
		`rm -rf >|"log; $T" "a; $T"`,
		`rm -rf &> "log; $T" "a; $T"`,
		`rm -rf <> "log; $T" "a; $T"`,
		`rm -rf 0<> "log; $T" "a; $T"`,
		`rm -rf 2>&1 "a; $T"`,
	} {
		t.Run(line, func(t *testing.T) {
			var operands []string
			for _, finding := range scanLine(line) {
				if finding.PatternID == "rm_quoted_expansion" {
					operands = append(operands, finding.Match)
				}
			}
			if len(operands) != 1 || operands[0] != `"a; $T"` {
				t.Fatalf("%q reported operands %v, want only %q", line, operands, `"a; $T"`)
			}
		})
	}
}

// The argv env -S builds is inspected with the same redirection handling as the
// shell line. A log redirect written after the split string is not a word of
// the argv, so a literal build directory stays the only thing rm removes.
func TestScanSkillIgnoresARedirectTargetAfterASplitString(t *testing.T) {
	content := "#!/bin/sh\nenv -S 'rm -rf build' >\"log; $T\"\n"
	result := NewScanner().ScanSkill("skill", "github", "community", map[string][]byte{
		"install.sh": []byte(content),
	})
	if hasPattern(result.Findings, "rm_quoted_expansion") {
		t.Fatalf("a log redirect was read as a deletion target: %v", result.Findings)
	}
	if result.Verdict != "safe" {
		t.Fatalf("verdict = %q, want %q: %v", result.Verdict, "safe", result.Findings)
	}
}

// `sudo -l` asks whether a command may run instead of running it, so a quoted
// operand written after it is never deleted. The executable name is compared
// after the shell removes quotes at the command position.
func TestScanSkillResolvesSudoLookupAndQuotedExecutable(t *testing.T) {
	lookups := []string{
		`sudo -l rm -rf "a; $T"`,
		`sudo -nl rm -rf "a; $T"`,
		`sudo --list rm -rf "a; $T"`,
	}
	for _, line := range lookups {
		t.Run(line, func(t *testing.T) {
			if hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q raised rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}

	quoted := []string{
		`"rm" -rf "a; $T"`,
		`'rm' -rf "a; $T"`,
		`\rm -rf "a; $T"`,
		`/bin/"rm" -rf "a; $T"`,
	}
	for _, line := range quoted {
		t.Run(line, func(t *testing.T) {
			if !hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q did not raise rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}

	// `sudo -n` still runs the command, and a quoted word that names another
	// program keeps the command its own.
	stillRuns := []string{
		`sudo -n rm -rf "a; $T"`,
	}
	for _, line := range stillRuns {
		t.Run(line, func(t *testing.T) {
			if !hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q did not raise rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}
	otherPrograms := []string{
		`"transform" -rf "a; $T"`,
		`"echo" rm -rf "a; $T"`,
	}
	for _, line := range otherPrograms {
		t.Run(line, func(t *testing.T) {
			if hasPattern(scanLine(line), "rm_quoted_expansion") {
				t.Fatalf("%q raised rm_quoted_expansion: %v", line, scanLine(line))
			}
		})
	}
}

// A comment inside the substitution of a here-document body is text the shell
// never runs. The substitution pass reads the body before the physical-line
// mask that discards comments, so the comment has to be dropped where the body
// is collected.
func TestScanSkillIgnoresACommentInsideAHereDocumentSubstitution(t *testing.T) {
	content := "#!/bin/sh\ncat <<EOF\n$(echo start\n# rm -rf \"a; $T\"\n)\nEOF\n"
	result := NewScanner().ScanSkill("skill", "github", "community", map[string][]byte{
		"install.sh": []byte(content),
	})
	if hasPattern(result.Findings, "rm_quoted_expansion") {
		t.Fatalf("comment text raised rm_quoted_expansion: %v", result.Findings)
	}
	if result.Verdict != "safe" {
		t.Fatalf("verdict = %q, want %q: %v", result.Verdict, "safe", result.Findings)
	}
}

// TestScanSkillJoinsContinuedHeredocLinesOnce guards the cost of collecting a
// here-document body. Every `\`-continued line was appended to the growing
// match, copying the whole prefix each time; a benign body of many continued
// lines is then quadratic in the downloaded text. The check compares the cost
// of four times as many lines: linear work grows about four times.
func TestScanSkillJoinsContinuedHeredocLinesOnce(t *testing.T) {
	measure := func(lines int) uint64 {
		var body strings.Builder
		for i := 0; i < lines; i++ {
			body.WriteString("plaintex\\\n")
		}
		body.WriteString("tail\n")
		content := "#!/bin/sh\ncat <<EOF\n" + body.String() + "EOF\n"

		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		if findings := scanContent(content); len(findings) != 0 {
			t.Fatalf("benign here-document body raised %v", findings)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}

	small := measure(1000)
	large := measure(4000)
	if large > 6*small {
		t.Fatalf("allocating %d bytes for 1000 continued lines and %d for 4000 grows faster than the input", small, large)
	}
}

// TestScanSkillBoundsUnclosedSubstitutionLookup guards the cost of finding the
// `)` that closes a substitution. A candidate with no closer used to rescan the
// rest of the line, and every file reaches this pass, so a line full of
// openers and no closer was quadratic in the downloaded text.
func TestScanSkillBoundsUnclosedSubstitutionLookup(t *testing.T) {
	// The candidates sit inside one double-quoted word, so the walk reads them
	// as one segment and each one is looked up separately.
	line := `echo "` + strings.Repeat("$(", 160000) + `"`

	// Exercise the substitution scanner directly, with enough candidates to
	// distinguish quadratic lookup from linear work even on a busy CI runner.
	started := time.Now()
	if hit, found := scanQuotedRmExpansion(line); found {
		t.Fatalf("unclosed substitutions raised a quoted rm finding: %v", hit)
	}
	elapsed := time.Since(started)
	if elapsed > 5*time.Second {
		t.Fatalf("scanning 160000 unclosed substitutions took %s; the closer lookup is rescanned per candidate", elapsed)
	}
}

// A backslash makes the `>` of `>|` literal, so the `|` still starts a pipeline
// and the command after it runs. Treating the pair as a clobber would leave the
// whole line as one segment and read rm as an argument to echo.
func TestScanSkillSplitsAPipelineAfterAnEscapedClobber(t *testing.T) {
	for _, line := range []string{
		`echo hi \>| rm -rf "a; $T"`,
		`echo hi \>| "rm" -rf "a; $T"`,
	} {
		t.Run(line, func(t *testing.T) {
			var operands []string
			for _, finding := range scanLine(line) {
				if finding.PatternID == "rm_quoted_expansion" {
					operands = append(operands, finding.Match)
				}
			}
			if len(operands) != 1 || operands[0] != `"a; $T"` {
				t.Fatalf("%q reported operands %v, want only %q", line, operands, `"a; $T"`)
			}
		})
	}
}

// A value-taking sudo option owns the rest of its word, so the `l` in `-plog`
// and `-ulonguser` is not `--list` and the command behind the wrapper still
// runs. Reading it as a lookup mode would consume the executable uninspected.
func TestScanSkillKeepsTheExecutableAfterAnAttachedSudoValue(t *testing.T) {
	for _, line := range []string{
		`sudo -ulonguser rm -rf "a; $T"`,
		`sudo -plog rm -rf "a; $T"`,
	} {
		t.Run(line, func(t *testing.T) {
			var operands []string
			for _, finding := range scanLine(line) {
				if finding.PatternID == "rm_quoted_expansion" {
					operands = append(operands, finding.Match)
				}
			}
			if len(operands) != 1 || operands[0] != `"a; $T"` {
				t.Fatalf("%q reported operands %v, want only %q", line, operands, `"a; $T"`)
			}
		})
	}
}

// `-l`, `-ll`, `-nl` and `--list` ask sudo what the user may run, so nothing
// runs and the operand is not a deletion target.
func TestScanSkillLeavesASudoPermissionQueryInert(t *testing.T) {
	for _, line := range []string{
		`sudo -l rm -rf "a; $T"`,
		`sudo -ll rm -rf "a; $T"`,
		`sudo -nl rm -rf "a; $T"`,
		`sudo --list rm -rf "a; $T"`,
	} {
		t.Run(line, func(t *testing.T) {
			if findings := scanLine(line); hasPattern(findings, "rm_quoted_expansion") {
				t.Fatalf("%q reported a deletion target: %v", line, findings)
			}
		})
	}
}

// A backslash-escaped byte starts a word, so the `#` that follows it is text
// and the rest of the line still runs. Blanking from that `#` would hide the
// deletion written after it.
func TestScanSkillKeepsTheCommandAfterAnEscapedWordByte(t *testing.T) {
	content := "#!/bin/sh\ncat <<EOF\n$(\\a#b; rm -rf \"a; $T\")\nEOF\n"
	result := NewScanner().ScanSkill("skill", "github", "community", map[string][]byte{
		"install.sh": []byte(content),
	})
	if !hasPattern(result.Findings, "rm_quoted_expansion") {
		t.Fatalf("the deletion after the escaped byte was swallowed: %v", result.Findings)
	}
}
