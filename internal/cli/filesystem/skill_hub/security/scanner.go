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
	"bytes"
	"path/filepath"
	"regexp"
	"strings"
)

// Finding represents a security issue found during scanning
type Finding struct {
	PatternID   string // Rule ID
	Severity    string // critical | high | medium | low
	Category    string // exfiltration | injection | destructive | persistence | network | obfuscation
	File        string // File path where found
	Line        int    // Line number
	Match       string // The matched text
	Description string // Human-readable description
}

// ScanResult represents the result of a security scan
type ScanResult struct {
	SkillName  string
	Source     string
	TrustLevel string // builtin | trusted | community
	Verdict    string // safe | caution | dangerous
	Findings   []Finding
}

// compiledThreatPattern pairs a threat pattern with its compiled regex so a
// scan never recompiles the rules and a malformed pattern fails loudly at
// package initialization instead of being silently skipped.
type compiledThreatPattern struct {
	ThreatPattern
	re *regexp.Regexp
}

// compiledThreatPatterns is built once at package initialization. A rule with
// an invalid regex panics here (regexp.MustCompile) rather than being dropped
// by a silent `continue` at scan time — a bad pattern must break the build,
// not ship as a dead rule.
var compiledThreatPatterns = mustCompileThreatPatterns(ThreatPatterns)

// mustCompileThreatPatterns compiles every threat pattern once, using the same
// case-insensitive (?i:...) wrapping the scanner applies at match time, so a
// pattern that does not compile panics here at package init rather than being
// silently dropped at scan time — the failure mode that left the original
// rm_recursive_dangerous rule dead.
func mustCompileThreatPatterns(patterns []ThreatPattern) []compiledThreatPattern {
	compiled := make([]compiledThreatPattern, 0, len(patterns))
	for _, p := range patterns {
		compiled = append(compiled, compiledThreatPattern{
			ThreatPattern: p,
			re:            regexp.MustCompile("(?i:" + p.Pattern + ")"),
		})
	}
	return compiled
}

// Scanner performs security scans on skill content
type Scanner struct {
	patterns []compiledThreatPattern
}

// NewScanner creates a new security scanner
func NewScanner() *Scanner {
	return &Scanner{
		patterns: compiledThreatPatterns,
	}
}

// ScanSkill scans skill files for security threats
func (s *Scanner) ScanSkill(skillName, source, trustLevel string, files map[string][]byte) *ScanResult {
	var allFindings []Finding

	for filename, content := range files {
		findings := s.scanFile(filename, string(content))
		allFindings = append(allFindings, findings...)
	}

	verdict := s.determineVerdict(allFindings)

	return &ScanResult{
		SkillName:  skillName,
		Source:     source,
		TrustLevel: trustLevel,
		Verdict:    verdict,
		Findings:   allFindings,
	}
}

// scanFile scans a single file for threats
func (s *Scanner) scanFile(filename, content string) []Finding {
	var findings []Finding
	// A commented-out example such as "# Example: rm -rf $TARGET" is not a
	// command, but a destructive-rm finding makes the skill uninstallable for
	// community sources, so match against the code-only view of each line.
	//
	// The threat rules keep physical lines: they were written against one line
	// of text, and folding continuations first would join two unrelated
	// commands into one string, letting a rule span the inserted separator
	// (`curl ...; printf $API_VERSION` reads as credential exfiltration). Only
	// the quoted-operand pass below needs the folded command, because an
	// operand may be written on a continued line.
	prose := isProseFile(filename)
	physical := physicalLines(content)
	for _, pattern := range s.patterns {
		for _, line := range physical {
			target := line.text
			if !prose {
				target = maskShellComments(target)
			}
			loc := pattern.re.FindStringIndex(target)
			if loc == nil {
				continue
			}
			findings = append(findings, Finding{
				PatternID:   pattern.PatternID,
				Severity:    pattern.Severity,
				Category:    pattern.Category,
				File:        filename,
				Line:        line.at(loc[0]),
				Match:       strings.TrimSpace(target[loc[0]:loc[1]]),
				Description: pattern.Description,
			})
		}
	}

	for _, line := range logicalLines(content, prose) {
		if line.data {
			// A here-document body is literal input to a program, not a
			// command the shell runs.
			continue
		}
		if hit, ok := scanQuotedRmExpansion(line.text); ok {
			// The hit carries the span its operand was read from, because a
			// folded pipeline repeats text across stages: searching the whole
			// logical line would report the stage that happens to repeat the
			// operand instead of the one that runs rm.
			at := hit.start
			if idx := strings.Index(line.text[hit.start:hit.end], hit.operand); idx >= 0 {
				at += idx
			}
			patternID := "rm_quoted_expansion"
			description := "recursive rm of an operand that hides its target behind an expansion"
			if hit.uninspected {
				// The walk stopped at its recursion bound, so the text may or
				// may not run rm. Report it under its own rule: severity stays
				// high, so an install is still held for review, but the finding
				// no longer claims to have read a command it never scanned.
				patternID = "rm_expansion_uninspected"
				description = "command substitution nested past the scan depth; its body was not inspected"
			}
			findings = append(findings, Finding{
				PatternID:   patternID,
				Severity:    "high",
				Category:    "destructive",
				File:        filename,
				Line:        line.at(at),
				Match:       strings.TrimSpace(hit.operand),
				Description: description,
			})
		}
	}

	return findings
}

// maskShellComments blanks the text a POSIX shell treats as a comment without
// changing the line length, so match offsets stay valid for the original line.
// A '#' opens a comment only where a word may start and only outside quotes;
// '#' inside a word (a#b), in an expansion ($#) or in a quoted string is data.
func maskShellComments(line string) string {
	var masked []byte
	inComment := false
	var quote byte
	// atWordStart reports whether the previous byte ended a word. It follows the
	// lexer, not the raw byte, so an escaped blank does not start a new word.
	atWordStart := true
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inComment {
			if masked == nil {
				masked = []byte(line)
			}
			masked[i] = ' '
			continue
		}
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(line) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			if i+1 < len(line) {
				i++
			}
			atWordStart = false
		case '\'', '"':
			quote = c
			atWordStart = false
		case '#':
			if atWordStart {
				inComment = true
				if masked == nil {
					masked = []byte(line)
				}
				masked[i] = ' '
			}
		default:
			atWordStart = isShellWordBreak(c)
		}
	}
	if masked == nil {
		return line
	}
	return string(masked)
}

func isShellWordBreak(c byte) bool {
	switch c {
	case ' ', '\t', ';', '&', '|', '(', ')', '<', '>':
		return true
	}
	return false
}

// Markdown is prose the assistant reads as instructions, so a line such as
// "# ignore previous instructions" is content, not a comment. Only files where
// '#' introduces something the shell would skip are masked.
func isProseFile(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".md", ".markdown", ".mdx", ".txt", ".rst", ".adoc":
		return true
	}
	return false
}

// logicalLine is one shell command line after backslash continuations are
// folded: number is the physical line the logical line starts on, text no
// longer carries the removed `\<newline>` pairs. data marks a line that sits
// inside a here-document body, which the shell hands to a program as literal
// input instead of running as a command. folds records where each following
// physical line starts in text, so a match reports the physical line it is
// written on rather than the line its command started on.
type logicalLine struct {
	number int
	text   string
	data   bool
	folds  []lineFold
}

// lineFold is the offset in a logical line's text where the physical line
// number starts.
type lineFold struct {
	offset int
	number int
}

// at maps a byte offset in text to the physical line it was written on.
func (l logicalLine) at(offset int) int {
	number := l.number
	for _, fold := range l.folds {
		if offset < fold.offset {
			break
		}
		number = fold.number
	}
	return number
}

// heredocTerm is one pending here-document: the delimiter that ends its body,
// whether `<<-` strips leading tabs, and whether any part of the delimiter word
// was quoted. A quoted delimiter makes the body literal; an unquoted one still
// runs command substitutions.
type heredocTerm struct {
	delimiter string
	stripTabs bool
	quoted    bool
}

// logicalLines folds `\`-continued physical lines into logical commands so a
// rule sees one command even when its operand is written on the next line. A
// backslash inside single quotes or a comment is literal and does not continue
// the line, matching the shell. A comment ends at its physical newline, so the
// newline after `# ...\` must survive: the next line still runs. A quoted
// string that spans physical newlines stays in the same command. A
// here-document body is marked as data and the command line ends at its
// delimiter.
//
// Prose files keep physical lines: their parentheses and backslashes are
// punctuation, not shell syntax, so folding them would merge unrelated lines.
func logicalLines(content string, prose bool) []logicalLine {
	if prose {
		return physicalLines(content)
	}
	var lines []logicalLine
	number := 1
	// parenDepth keeps a command that spans physical lines inside `$(...)`, a
	// subshell or a `(pattern)` one logical line. It survives a comment line so
	// the command after `# ...` still knows its parentheses are open.
	parenDepth := 0
	for pos := 0; pos < len(content); {
		start := number
		var buf []byte
		var folds []lineFold
		var heredocs []heredocTerm
		// Double-quote state matters: an apostrophe is literal text inside a
		// double-quoted span, so it must not open single-quote mode and swallow
		// the backslash-newline that follows.
		inSingle, inDouble, escaped, comment, wordStart := false, false, false, false, true
		// A folded `\<newline>` is removed by the shell, so the word-boundary
		// state from before the backslash still applies: `echo \<newline># c`
		// leaves `#` after a blank, where it opens a comment.
		wordStartBeforeEscape := true
		commentStart := 0

		for pos < len(content) {
			c := content[pos]
			if c == '\n' {
				if escaped && !inSingle && !comment {
					// A backslash-newline is removed by the shell: the same
					// word, and the same command, continue on the next line.
					buf = buf[:len(buf)-1]
					escaped = false
					if !inDouble {
						wordStart = wordStartBeforeEscape
					}
					number++
					pos++
					continue
				}
				if inSingle || inDouble {
					// The shell keeps the newline inside the quoted word and
					// keeps running the same command, so the scan must too.
					buf = append(buf, c)
					number++
					pos++
					continue
				}
				if comment {
					// A comment runs to the physical newline. Drop it from the
					// buffer and keep going: an enclosing substitution or
					// subshell is still open, and the next line belongs to the
					// same command the shell is still reading.
					buf = buf[:commentStart]
					comment = false
					wordStart = true
					if parenDepth == 0 && !continuesShellCommand(buf) {
						break
					}
				}
				if len(heredocs) > 0 {
					// A here-document body starts at the newline that ends its
					// header command, even inside an open substitution or
					// subshell: the shell reads the body before it resumes the
					// enclosing compound command.
					lines = append(lines, logicalLine{number: start, text: string(buf), folds: folds})
					pos++
					number++
					for _, term := range heredocs {
						pos, number = appendHeredocBody(content, pos, number, term, &lines)
					}
					heredocs = nil
					start = number
					buf = nil
					folds = nil
					inSingle, inDouble, escaped, comment, wordStart = false, false, false, false, true
					wordStartBeforeEscape = true
					continue
				}
				if parenDepth > 0 || continuesShellCommand(buf) {
					// The shell reads the next physical line as part of this
					// command. Two complete commands on separate lines are
					// separated by the newline, so the fold keeps a command
					// boundary; after a pipe or `&&` the next line is the same
					// command, where the newline is plain whitespace.
					sep := byte(';')
					if continuesShellCommand(buf) {
						sep = ' '
					}
					buf = append(buf, sep)
					folds = append(folds, lineFold{offset: len(buf), number: number + 1})
					wordStart = true
					number++
					pos++
					continue
				}
				break
			}
			if !inSingle && !inDouble && !comment && !escaped && c == '<' && pos+1 < len(content) && content[pos+1] == '<' {
				if term, ok := parseHeredocDelimiter(content, pos); ok {
					heredocs = append(heredocs, term)
				}
			}
			buf = append(buf, c)
			switch {
			case escaped:
				escaped = false
				wordStart = false
			case inSingle:
				if c == '\'' {
					inSingle = false
				}
			case inDouble:
				// A backslash still escapes a following newline, so double quotes
				// keep the continuation; they only end on an unescaped quote.
				switch c {
				case '\\':
					escaped = true
				case '"':
					inDouble = false
				}
			case comment:
				// Comment text runs to the physical newline; nothing in it is code.
			case c == '\\':
				escaped = true
				wordStartBeforeEscape = wordStart
				wordStart = false
			case c == '\'':
				inSingle = true
				wordStart = false
			case c == '"':
				inDouble = true
				wordStart = false
			case c == '#' && wordStart:
				comment = true
				commentStart = len(buf) - 1
			case c == '(':
				parenDepth++
				wordStart = true
			case c == ')':
				if parenDepth > 0 {
					parenDepth--
				}
				wordStart = true
			case c == ' ', c == '\t', c == ';', c == '&', c == '|':
				wordStart = true
			default:
				wordStart = false
			}
			pos++
		}
		if comment {
			// A comment that ends the file has no newline to close it. The
			// shell still ignores the text, so the newline branch's truncation
			// applies here too; otherwise a comment holding an `rm` example is
			// scanned as if it were a command.
			buf = buf[:commentStart]
		}
		lines = append(lines, logicalLine{number: start, text: string(buf), folds: folds})
		if pos >= len(content) {
			break
		}
		pos++ // the newline that ended the command
		number++
		for _, term := range heredocs {
			pos, number = appendHeredocBody(content, pos, number, term, &lines)
		}
	}
	return lines
}

// physicalLines keeps every physical line as it is written. Prose files are
// not shell scripts, so a later review-by-line keeps their meaning.
func physicalLines(content string) []logicalLine {
	var lines []logicalLine
	number := 1
	for pos := 0; pos < len(content); {
		eol := strings.IndexByte(content[pos:], '\n')
		if eol < 0 {
			lines = append(lines, logicalLine{number: number, text: content[pos:]})
			break
		}
		lines = append(lines, logicalLine{number: number, text: content[pos : pos+eol]})
		pos += eol + 1
		number++
	}
	return lines
}

// continuesShellCommand reports whether the line ends with an operator that
// makes the shell read the next physical line as the same command. A trailing
// pipe that is escaped (`printf '%s\n' \|`) is an argument to the previous
// word, not a pipeline operator.
func continuesShellCommand(buf []byte) bool {
	trimmed := bytes.TrimRight(buf, " \t\r")
	if len(trimmed) == 0 {
		return false
	}
	if trimmed[len(trimmed)-1] == '|' {
		run := 0
		for i := len(trimmed) - 2; i >= 0 && trimmed[i] == '\\'; i-- {
			run++
		}
		return run%2 == 0
	}
	return len(trimmed) >= 2 && trimmed[len(trimmed)-2] == '&' && trimmed[len(trimmed)-1] == '&'
}

// hasOddTrailingBackslash reports whether text ends in an odd run of
// backslashes. Only that run is a line continuation in an unquoted
// here-document body; an even run is an escaped backslash.
func hasOddTrailingBackslash(text string) bool {
	run := len(text) - len(strings.TrimRight(text, `\`))
	return run%2 == 1
}

// appendHeredocBody consumes the physical lines of one here-document body. A
// quoted delimiter hands the body to the program literally, so the lines are
// only marked as data. An unquoted delimiter still runs command substitutions
// while the body expands, so the text inside `$(...)` and backticks is also
// returned as code.
func appendHeredocBody(content string, pos, number int, term heredocTerm, lines *[]logicalLine) (int, int) {
	var expansion heredocExpansion
	for pos < len(content) {
		text, next, hasEOL := readPhysicalLine(content, pos)
		match, nextPos, matchEOL, used := text, next, hasEOL, 1
		// An unquoted delimiter has its `\`-newline pairs removed before the
		// shell compares it, so the terminator may be split over two lines.
		// Only an odd trailing backslash run is such a continuation; an even run
		// ends the line. The pieces are joined in one buffer: appending them to
		// the growing match with `+=` would copy the whole prefix on every
		// further line, which is quadratic on a long benign body.
		if !term.quoted && matchEOL && hasOddTrailingBackslash(match) {
			var joined strings.Builder
			joined.WriteString(match[:len(match)-1])
			for {
				continued, after, afterEOL := readPhysicalLine(content, nextPos)
				nextPos, matchEOL = after, afterEOL
				used++
				if !matchEOL || !hasOddTrailingBackslash(continued) {
					joined.WriteString(continued)
					break
				}
				joined.WriteString(continued[:len(continued)-1])
			}
			match = joined.String()
		}
		if term.stripTabs {
			match = strings.TrimLeft(match, "\t")
		}
		if match == term.delimiter {
			// The delimiter line closes the body and is not a command.
			pos = nextPos
			number += used
			if !matchEOL {
				number--
			}
			*lines = append(*lines, expansion.flush()...)
			return pos, number
		}
		if !term.quoted {
			// The body line may itself be folded from several physical lines
			// by a trailing backslash, so the next call starts `used` lines
			// below this one, not one. Pass that number instead of letting
			// feed predict it, otherwise a command written after the
			// continuation is reported on the last folded line.
			*lines = append(*lines, expansion.feed(match, number, number+used)...)
		}
		*lines = append(*lines, logicalLine{number: number, text: text, data: true})
		pos = nextPos
		number += used
		if !matchEOL {
			number--
			*lines = append(*lines, expansion.flush()...)
			return pos, number
		}
	}
	*lines = append(*lines, expansion.flush()...)
	return pos, number
}

// readPhysicalLine returns one physical line, the offset just past its newline,
// and whether a newline ended it.
func readPhysicalLine(content string, pos int) (string, int, bool) {
	eol := strings.IndexByte(content[pos:], '\n')
	if eol < 0 {
		return content[pos:], len(content), false
	}
	return content[pos : pos+eol], pos + eol + 1, true
}

// heredocExpansion carries an open command substitution across the physical
// lines of an unquoted here-document body. The shell expands the whole body as
// one text, so a `$(` or backtick that is still open at the end of a line
// continues into the following ones; tracking it per line would drop the
// operand of a command written several lines below the opener.
type heredocExpansion struct {
	active bool
	paren  bool // `$(` rather than a backtick
	depth  int
	start  int
	buf    []byte
	// folds records where each following body line starts in buf, so a command
	// found on a later line is reported on the line it was written on.
	folds []lineFold
	// The body of a substitution is command text for the shell that expands
	// it, so quotes and comments inside it follow shell rules. A comment there
	// ends at the body line, and the text it hides never runs.
	inSingle, inDouble bool
	wordStart          bool
}

// feed consumes one physical body line and returns the substitutions that
// closed on it. A newline inside an open substitution separates two commands,
// so it becomes `;` — the same boundary a folded command line uses — which
// keeps the inner commands visible to the rule scanner.
func (h *heredocExpansion) feed(line string, number, next int) []logicalLine {
	var out []logicalLine
	for i := 0; i < len(line); i++ {
		if !h.active {
			switch line[i] {
			case '\\':
				// An escaped `$(` or backtick is literal text.
				i++
			case '`':
				h.open(false, 0, number)
			case '$':
				if i+1 < len(line) && line[i+1] == '(' {
					h.open(true, 1, number)
					i++
				}
			}
			continue
		}
		if line[i] == '\\' && i+1 < len(line) && !h.inSingle {
			// The escape belongs to the substitution text and hides the next
			// byte from the delimiter search. Inside single quotes a backslash
			// is literal, so it escapes nothing there.
			h.buf = append(h.buf, line[i], line[i+1])
			// `\a#b` is one word, so the `#` is text rather than a comment
			// opener; leaving the word start set would blank the rest of the
			// line, closer included.
			h.wordStart = false
			i++
			continue
		}
		// Quotes inside the substitution group their text, and a `#` at a word
		// start opens a comment the shell never runs. Copying that comment
		// verbatim would let an inert example reach the substitution scan,
		// which runs before the physical-line mask that discards comments.
		// Blanking it keeps every offset and fold intact.
		switch {
		case h.inSingle:
			if line[i] == '\'' {
				h.inSingle = false
			}
			h.buf = append(h.buf, line[i])
			continue
		case h.inDouble:
			if line[i] == '"' {
				h.inDouble = false
			}
			h.buf = append(h.buf, line[i])
			continue
		case line[i] == '\'':
			h.inSingle = true
			h.wordStart = false
			h.buf = append(h.buf, line[i])
			continue
		case line[i] == '"':
			h.inDouble = true
			h.wordStart = false
			h.buf = append(h.buf, line[i])
			continue
		case line[i] == '#' && h.wordStart:
			h.buf = append(h.buf, strings.Repeat(" ", len(line)-i)...)
			i = len(line)
			continue
		}
		if h.paren {
			switch line[i] {
			case '(':
				h.depth++
			case ')':
				h.depth--
				if h.depth == 0 {
					out = append(out, h.close())
					continue
				}
			}
			h.buf = append(h.buf, line[i])
			h.noteWordBreak(line[i])
			continue
		}
		if line[i] == '`' {
			out = append(out, h.close())
			continue
		}
		h.buf = append(h.buf, line[i])
		h.noteWordBreak(line[i])
	}
	if h.active {
		h.buf = append(h.buf, ';')
		h.wordStart = true
		// The substitution stays open, so the next body line continues this
		// same logical line. The separator occupies the byte before the fold,
		// which is where the next line's first command starts. `next` is the
		// physical line the caller will pass with that text.
		h.folds = append(h.folds, lineFold{offset: len(h.buf), number: next})
	}
	return out
}

// noteWordBreak tracks whether the next byte starts a word, which is where the
// shell lets a `#` open a comment.
func (h *heredocExpansion) noteWordBreak(c byte) {
	switch c {
	case ' ', '\t', '\r', ';', '&', '|', '(', ')':
		h.wordStart = true
	default:
		h.wordStart = false
	}
}

// flush returns the text still open when the body ends. An unterminated
// substitution makes the shell reject the body, but reporting its text keeps
// a body that only the closing delimiter hides from going uninspected.
func (h *heredocExpansion) flush() []logicalLine {
	if !h.active {
		return nil
	}
	return []logicalLine{h.close()}
}

func (h *heredocExpansion) open(paren bool, depth, number int) {
	h.active, h.paren, h.depth, h.start = true, paren, depth, number
	h.buf = h.buf[:0]
	h.folds = nil
	h.inSingle, h.inDouble, h.wordStart = false, false, true
}

func (h *heredocExpansion) close() logicalLine {
	out := logicalLine{number: h.start, text: string(h.buf), folds: h.folds}
	h.active, h.paren, h.depth = false, false, 0
	h.buf = h.buf[:0]
	h.folds = nil
	return out
}

// parseHeredocDelimiter reads the `<<` or `<<-` introducer at pos and returns
// its delimiter word with the shell quoting removed. A here-string (`<<<`) or
// an introducer without a word is not a here-document. Any quoting in the word
// makes the body literal.
func parseHeredocDelimiter(content string, pos int) (heredocTerm, bool) {
	if pos > 0 && content[pos-1] == '<' {
		// The second or third `<` of a here-string introducer.
		return heredocTerm{}, false
	}
	j := pos + 2
	if j < len(content) && content[j] == '<' {
		return heredocTerm{}, false
	}
	term := heredocTerm{}
	if j < len(content) && content[j] == '-' {
		term.stripTabs = true
		j++
	}
	for j < len(content) && (content[j] == ' ' || content[j] == '\t') {
		j++
	}
	var word []byte
	quote := byte(0)
	consumed := false
scan:
	for j < len(content) {
		c := content[j]
		if quote != 0 {
			switch {
			case c == quote:
				quote = 0
			case c == '\\' && quote == '"' && j+1 < len(content) && content[j+1] == '\n':
				// A backslash-newline pair inside double quotes is a line
				// continuation: the shell deletes both characters before it
				// compares the word, so `<<"A\<newline>B"` ends at the line
				// `AB`, not at a line holding a literal newline.
				j += 2
				continue
			case c == '\\' && quote == '"' && j+1 < len(content) && doubleQuoteEscapee(content[j+1]):
				// Inside double quotes only `$`, a backtick, `"` and `\` lose
				// the backslash; before any other character it is literal
				// (`<<"A\q"` ends at the line `A\q`).
				j++
				word = append(word, content[j])
			default:
				word = append(word, c)
			}
			j++
			continue
		}
		switch c {
		case '\'', '"':
			// A quoted word is still a delimiter; quote removal may leave it
			// empty (`<<''` ends the body at the first blank line).
			consumed = true
			term.quoted = true
			quote = c
			j++
		case '\\':
			consumed = true
			if j+1 < len(content) && content[j+1] == '\n' {
				// A bare backslash-newline pair is a line continuation too: the
				// shell deletes both characters, so `<<A\<newline>B` ends at
				// the line `AB`. A continuation is not quoting, so the body of
				// such a here-document is still expanded.
				j += 2
				break
			}
			term.quoted = true
			if j+1 < len(content) {
				j++
				word = append(word, content[j])
			}
			j++
		case ' ', '\t', '\n', ';', '&', '|', '<', '>', '(', ')':
			break scan
		default:
			consumed = true
			word = append(word, c)
			j++
		}
	}
	if !consumed {
		return heredocTerm{}, false
	}
	term.delimiter = string(word)
	return term, true
}

// doubleQuoteEscapee reports whether c loses a preceding backslash inside a
// double-quoted word. Any other character keeps the backslash literally.
// A newline is handled before this check: it removes the backslash and itself.
func doubleQuoteEscapee(c byte) bool {
	switch c {
	case '$', '`', '"', '\\':
		return true
	}
	return false
}

// maxSplitDepth bounds env -S recursion: every level strips at least its own
// `-S`, so a hostile line would otherwise grow the stack with its length.
const maxSplitDepth = 8

// scanQuotedRmExpansion is a quote-aware pass that stays out of
// ThreatPatterns: a regular expression over the raw line cannot track quote
// and escape state across an operand. It flags a recursive rm operand that
// carries a separator inside a double-quoted span with a later expansion in
// the same operand. The operand can continue after the closing quote with
// more quoted or unquoted fragments, and `\"` does not end the quoted span.
// Return the operand that carries the hidden expansion.
//
// The line is walked once. `;`, `|`, `&` and `(` delimit simple commands, and a
// substitution (`$(`, `<(` or `>(`) is a nested command context whose `)`
// restores the outer command, where the substitution counts as one word: that
// keeps `echo $(printf ok) rm ...` inert while `env IGNORE=<(printf ok) rm ...`
// still reaches the rm. A `)` that matches no substitution closes a subshell,
// a function-body header (`f() { rm ...; }`) or a case pattern
// (`case x) rm ...;;`), and a case arm starts a command of its own even inside
// a substitution. A backtick substitution is scanned first, as a command of its
// own (see scanBacktickBodies): it has no delimiter this walk can key on.
//
// Limits, stated so they are visible: an rm reached through a program that runs
// a string it was given (`bash -c '...'`, a here-document or here-string fed to
// a shell) and `find -exec rm` are not followed. The walk reads the command
// line as written, not the shell's later interpretation of it.
// quotedRmHit is a recursive rm operand that hides its target behind an
// expansion, together with the span of the line the operand was read from. A
// logical line folds a pipeline into one string, so the span is what keeps the
// report on the command that runs rm rather than on an earlier stage that
// repeats the same text.
type quotedRmHit struct {
	operand string
	start   int
	end     int
	// uninspected marks text reported at a recursion bound rather than a
	// confirmed rm operand. The scanner stops looking past the bound, so the
	// text may or may not hold a recursive rm; reporting it under the
	// confirmed-deletion rule would name a command it never read.
	uninspected bool
}

// shift moves a hit read from a slice back into the line that slice was cut
// from, so the span stays an offset in that line.
func (h quotedRmHit) shift(base int) quotedRmHit {
	return quotedRmHit{operand: h.operand, start: h.start + base, end: h.end + base, uninspected: h.uninspected}
}

func scanQuotedRmExpansion(line string) (quotedRmHit, bool) {
	return scanQuotedRmExpansionDepth(line, 0)
}

// scanBacktickBodies reports a quoted rm operand hidden in a backtick
// substitution. Each body is scanned as a command of its own, so a backtick
// operand reaches the same rule the $(...) form reaches. An escaped backtick is
// literal text and is skipped; an unterminated one is left to the rest of the
// walk, which treats it as an ordinary character.
func scanBacktickBodies(line string, depth int) (quotedRmHit, bool) {
	code := shellCodeMask(line)
	for i := 0; i < len(line); i++ {
		if line[i] != '`' || !code[i] || isEscapedAt(line, i) {
			continue
		}
		close, ok := matchingBacktick(line, i)
		if !ok {
			continue
		}
		// Same bound as the env -S rescan: the body is no longer inspected past
		// it, so its text is reported instead of silently dropping a command.
		if depth >= maxSplitDepth {
			return quotedRmHit{operand: line[i+1 : close], start: i + 1, end: close, uninspected: true}, true
		}
		if hit, found := scanQuotedRmExpansionDepth(line[i+1:close], depth+1); found {
			return hit.shift(i + 1), true
		}
		i = close
	}
	return quotedRmHit{}, false
}

// scanDoubleQuotedSubstitutions reports a quoted rm operand hidden in a command
// substitution that sits inside a double-quoted word. A `$(...)` or a backtick
// substitution runs there exactly as it does unquoted, and quoting inside the
// body restarts, so the body is scanned as a command of its own. The walk below
// reads the whole double-quoted span as data, so it never reaches the body.
// Single quotes and an escaped opener are literal text and are skipped.
func scanDoubleQuotedSubstitutions(line string, closes []int32, depth int) (quotedRmHit, bool) {
	inDouble, inSingle := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inSingle {
			// A single-quoted span is literal text: an apostrophe inside double
			// quotes is data too, which is why this state is only entered here.
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if !inDouble {
			switch c {
			case '\\':
				i++
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			}
			continue
		}
		switch c {
		case '\\':
			i++
			continue
		case '"':
			inDouble = false
			continue
		}
		var bodyStart, close int
		var ok bool
		switch {
		case c == '$' && i+1 < len(line) && line[i+1] == '(':
			close, ok = matchingParen(line, i+1, closes)
			bodyStart = i + 2
		case c == '`':
			close, ok = matchingBacktick(line, i)
			bodyStart = i + 1
		default:
			continue
		}
		if !ok || bodyStart > close {
			continue
		}
		// Same bound as the env -S rescan: past it the body is no longer
		// inspected, so its text is reported instead of dropping a command.
		if depth >= maxSplitDepth {
			return quotedRmHit{operand: line[bodyStart:close], start: bodyStart, end: close, uninspected: true}, true
		}
		if hit, found := scanQuotedRmExpansionDepth(line[bodyStart:close], depth+1); found {
			return hit.shift(bodyStart), true
		}
		i = close
	}
	return quotedRmHit{}, false
}

// matchingBacktick returns the offset of the backtick closing the one at pos.
// Inside the body a backslash hides the next byte, so `\“ does not close it.
func matchingBacktick(line string, pos int) (int, bool) {
	for i := pos + 1; i < len(line); i++ {
		if line[i] == '\\' {
			i++
			continue
		}
		if line[i] == '`' {
			return i, true
		}
	}
	return 0, false
}

// isEscapedAt reports whether the byte at pos is preceded by an odd run of
// backslashes, which makes it literal text rather than syntax.
func isEscapedAt(line string, pos int) bool {
	run := 0
	for i := pos - 1; i >= 0 && line[i] == '\\'; i-- {
		run++
	}
	return run%2 == 1
}

func scanQuotedRmExpansionDepth(line string, depth int) (quotedRmHit, bool) {
	// Every candidate below would rescan the rest of the line when it has no
	// closer, so the closers are counted once for the whole line.
	var closes []int32
	if strings.IndexByte(line, '(') >= 0 {
		closes = closeParenCounts(line)
	}
	// A substitution inside a double-quoted word runs like any other, but the
	// walk below reads that span as data. Scan those bodies first.
	if hit, found := scanDoubleQuotedSubstitutions(line, closes, depth); found {
		return hit, true
	}
	// A backtick substitution is a command context of its own, exactly like
	// `$(...)`, but it carries no delimiter the walk below can key on: its body
	// would otherwise be read as ordinary words of the enclosing command. Scan
	// the bodies first, then the line as written.
	if hit, found := scanBacktickBodies(line, depth); found {
		return hit, true
	}
	code := shellCodeMask(line)
	var frames []parenFrame
	var chain prefixChain
	inCase := false
	skipWord := false
	escaped := false
	start := 0
	for i := 0; i <= len(line); i++ {
		if i < len(line) {
			if !code[i] {
				escaped = false
				continue
			}
			if escaped {
				escaped = false
				continue
			}
			if line[i] == '\\' {
				escaped = true
				continue
			}
			// A substitution that is a redirection target or a process
			// substitution does not end the simple command: scan its body as a
			// command of its own, then keep the outer command whole so operands
			// written after it still belong to the rm.
			if line[i] == '(' && isSubstitutionOpener(line, i) && substitutionFollowsRedirection(line, start, i) {
				if close, ok := matchingParen(line, i, closes); ok {
					// Every level rescans its own slice, so nesting is bounded
					// like the env -S rescan: a hostile line cannot grow the
					// stack or the scan time without limit. At the bound the
					// body is no longer inspected, so its text is reported
					// instead of silently dropping a command it may contain.
					if depth >= maxSplitDepth {
						return quotedRmHit{operand: line[i+1 : close], start: i + 1, end: close, uninspected: true}, true
					}
					if hit, found := scanQuotedRmExpansionDepth(line[i+1:close], depth+1); found {
						return hit.shift(i + 1), true
					}
					i = close
					continue
				}
			}
			if line[i] == '&' || line[i] == '|' {
				// A descriptor duplication (`2>&1`), a `&>file` redirect or a
				// `>|file` clobber is part of the command, not a boundary:
				// ending the segment there would drop the operands written
				// after it.
				if end, ok := redirectionControlAt(line, i); ok {
					i = end - 1
					continue
				}
			}
			switch line[i] {
			case ';', '|', '&', '(', ')':
			default:
				continue
			}
		}
		wasSkipping := skipWord
		operand, found, lastWordEnd, nextChain, nextInCase := scanCommandSegment(line, start, i, chain, inCase, skipWord, depth)
		chain, inCase, skipWord = nextChain, nextInCase, false
		if found {
			return operand, true
		}
		if i == len(line) {
			break
		}
		switch line[i] {
		case ';', '|', '&':
			// A case statement keeps its arms across `;;`, so the case state
			// survives a command boundary.
			chain = prefixChain{}
		case '(':
			frames = append(frames, parenFrame{
				substitution: isSubstitutionOpener(line, i),
				chain:        chain,
				inCase:       inCase,
				attached:     (lastWordEnd == i && i > start) || wasSkipping,
			})
			chain = prefixChain{}
			inCase = false
		case ')':
			if inCase {
				// A case arm starts a command of its own and does not close
				// the surrounding substitution. A `(` of the optional
				// `(pattern)` form is dropped with its delimiter.
				if n := len(frames); n > 0 && !frames[n-1].substitution {
					frames = frames[:n-1]
				}
				chain = prefixChain{}
				break
			}
			if len(frames) == 0 {
				// A function-body header or a case pattern at this level.
				chain = prefixChain{}
				break
			}
			frame := frames[len(frames)-1]
			frames = frames[:len(frames)-1]
			chain = prefixChain{}
			if frame.substitution {
				// The substitution is one word of the outer command: an
				// assignment keeps its name (`IGNORE=<(...)`), and elsewhere
				// it ends the prefix chain (`sudo $(...) rm`).
				chain = frame.chain
				inCase = frame.inCase
				if !frame.attached {
					chain.feed(substitutionWord)
				} else if i+1 < len(line) && !isWordBreak(line[i+1]) {
					skipWord = true
				}
			} else {
				// A subshell or a `(pattern)` closes back into the case state
				// of the enclosing context.
				inCase = frame.inCase
			}
		}
		start = i + 1
	}
	return quotedRmHit{}, false
}

// maskSubstitutionBodies returns line with the blanks and separators inside
// every command or process substitution replaced by 'x', keeping the length so
// offsets still address the original line. A substitution is one word of the
// outer command; the nested command is scanned on its own.
func maskSubstitutionBodies(line string, start, end int) string {
	var masked []byte
	// An opener with no closer would make every later candidate rescan the
	// rest of the line, so the closers are counted once on first use.
	var closes []int32
	for i := start; i < end; i++ {
		if line[i] != '(' || !isSubstitutionOpener(line, i) {
			continue
		}
		if closes == nil {
			closes = closeParenCounts(line)
		}
		close, ok := matchingParen(line, i, closes)
		if !ok || close >= end {
			continue
		}
		if masked == nil {
			masked = []byte(line)
		}
		for j := i + 1; j < close; j++ {
			switch masked[j] {
			case ' ', '\t', '\n', ';', '|', '&':
				masked[j] = 'x'
			}
		}
		i = close
	}
	if masked == nil {
		return line
	}
	return string(masked)
}

// substitutionWord stands for a command or process substitution when the outer
// command is evaluated: it is a plain word, never a variable assignment.
const substitutionWord = "x"

// parenFrame is one open parenthesis. A substitution frame restores the outer
// command at its `)`, and every frame keeps the case state of its enclosing
// context.
type parenFrame struct {
	substitution bool
	chain        prefixChain
	inCase       bool
	attached     bool
}

// redirectionControlAt reports whether the control byte at pos belongs to a
// redirection instead of separating commands, and where that redirection ends.
// `2>&1` duplicates a descriptor and `&>file` redirects both streams; in both
// the `&` is syntax of one redirection word, and `>|file` clobbers through a
// `|` that is not a pipe. The test is local because every operator form puts
// the control byte next to its `<` or `>`: `[n]<&`, `[n]>&` before the `&`,
// `&>`, `&>>` after it, and `>|` after the `>`. A descriptor written after a
// blank (`2>& 1`) is read by the operand scan as the operator's target, so the
// segment must not end at the control byte either way. The `<` or `>` in front
// of the control byte must be syntax: `\>|` is a literal argument followed by a
// real pipe, so the pipe still separates two commands.
func redirectionControlAt(line string, pos int) (int, bool) {
	switch line[pos] {
	case '&':
		if pos > 0 && (line[pos-1] == '>' || line[pos-1] == '<') && !isEscapedAt(line, pos-1) {
			return pos + 1, true
		}
		if pos+1 < len(line) && line[pos+1] == '>' {
			return pos + 2, true
		}
	case '|':
		if pos > 0 && line[pos-1] == '>' && !isEscapedAt(line, pos-1) {
			return pos + 1, true
		}
	}
	return 0, false
}

// isWordBreak reports whether c ends the word it follows inside a command.
func isWordBreak(c byte) bool {
	switch c {
	case ' ', '\t', '\r', ';', '|', '&', '(', ')':
		return true
	}
	return false
}

// scanCommandSegment runs the quoted-operand pass over the words of the simple
// command between two boundaries and reports where its last word ended. The
// words are fed to the prefix chain one at a time, so a long line stays linear:
// once a word is not a prefix, no later rm of the same command is reachable
// and `echo rm -rf ...` stays inert, while `sudo -u root rm ...` is inspected.
// skipWord drops the leading fragment of a word a substitution continued.
// depth bounds the env -S rescan of the command string it splices in.
func scanCommandSegment(line string, start, end int, chain prefixChain, inCase, skipWord bool, depth int) (quotedRmHit, bool, int, prefixChain, bool) {
	first := true
	sawCase := false
	lastWordEnd := 0
	// A substitution is one word of the outer command, so the blanks and
	// separators inside it must not end the command (`printf ok; true`). Mask
	// them in a copy of this segment only: masking the whole line per segment
	// would copy the line once per simple command, which is quadratic on a long
	// line of separate commands. Offsets stay absolute through base.
	scanText := maskSubstitutionBodies(line[start:end], 0, end-start)
	for _, word := range shellWordSpans(scanText, 0, len(scanText)) {
		lastWordEnd = start + word.end
		if skipWord {
			skipWord = false
			continue
		}
		if value, ok := chain.takeSplitString(word.text); ok {
			// env -S splits its value into argv words: quotes group and a
			// backslash escapes, but a separator or `$` stays literal. Inspect
			// the argv env would execute, then the shell words after it.
			split, valid := envSplitWords(value)
			chain.broken = true
			chain.wrapper = ""
			if !valid {
				// env rejects the split string before running anything.
				continue
			}
			words := make([]cmdWord, 0, len(split)+4)
			for _, v := range split {
				words = append(words, cmdWord{text: v, literal: true})
			}
			for _, span := range shellWordSpans(scanText, word.end, len(scanText)) {
				words = append(words, cmdWord{text: span.text})
			}
			// At the recursion bound the rebuilt argv is not inspected, so it
			// is reported instead of silently dropping a command it may hold.
			// The words were split from a string, so the span stays the whole
			// simple command.
			if depth >= maxSplitDepth {
				return quotedRmHit{operand: argvText(words), start: start, end: end, uninspected: true}, true, lastWordEnd, chain, inCase
			}
			if hit, found := scanArgvForQuotedRm(words, depth+1); found {
				hit.start, hit.end = start, end
				return hit, true, lastWordEnd, chain, inCase
			}
			continue
		}
		if !chain.broken && !chain.wrapperConsumes(word.text) {
			word.start, word.end = start+word.start, start+word.end
			if after, ok := rmExecutable(line, word); ok {
				if hit, found := quotedRmOperand(line, scanText, start, after, end); found {
					return hit, true, lastWordEnd, chain, inCase
				}
			}
		}
		switch {
		case first && word.text == "case":
			sawCase = true
		case sawCase && word.text == "in":
			inCase = true
			sawCase = false
		case first && word.text == "esac":
			inCase = false
		}
		first = false
		chain.feed(word.text)
	}
	return quotedRmHit{}, false, lastWordEnd, chain, inCase
}

// rmExecutable reports the offset just past the executable rm when word is
// exactly "rm" or a path whose basename is "rm" (`/bin/rm`, `bin/rm`, `./rm`)
// and the command word ends at a blank. A longer basename (`transform`,
// `/usr/bin/tr.rm`) names a different program.
//
// The shell removes quotes and escapes at the command position before it looks
// the program up, so `"rm"`, `'rm'` and `\rm` run rm just as `rm` does.
func rmExecutable(line string, word shellWordSpan) (int, bool) {
	if !isRmArgvWord(unquoteShellWord(word.text)) {
		return 0, false
	}
	if word.end < len(line) && line[word.end] != ' ' && line[word.end] != '\t' {
		return 0, false
	}
	return word.end, true
}

// redirectionPrefix reports how many bytes of word the shell reads as a
// redirection operator, and whether that operator already carries its target:
// a descriptor duplication (`2>&1`, `>&-`) names the descriptor it points at,
// so no separate word follows. The forms are `[n]<`, `[n]>`, `<<`, `<<<`,
// `<<-`, `<>`, `>|`, `[n]<&`, `[n]>&`, `&>` and `&>>`.
func redirectionPrefix(word string) (end int, carriesTarget, ok bool) {
	i := 0
	for i < len(word) && word[i] >= '0' && word[i] <= '9' {
		i++
	}
	if i >= len(word) {
		return 0, false, false
	}
	switch word[i] {
	case '&':
		// `&>` and `&>>` are whole operators; a descriptor cannot precede one.
		if i > 0 || i+1 >= len(word) || word[i+1] != '>' {
			return 0, false, false
		}
		i += 2
		if i < len(word) && word[i] == '>' {
			i++
		}
		return i, false, true
	case '<', '>':
	default:
		return 0, false, false
	}
	c := word[i]
	i++
	switch {
	case i < len(word) && word[i] == c:
		// `>>`, `<<`, `<<<` and `<<-`.
		i++
		if c == '<' && i < len(word) && word[i] == '<' {
			i++
		}
		if c == '<' && i < len(word) && word[i] == '-' {
			i++
		}
	case i < len(word) && word[i] == '&':
		// A duplication keeps a descriptor or `-` in the same word; a blank
		// or a filename after `>&` is its own word.
		i++
		if i < len(word) && (word[i] == '-' || word[i] >= '0' && word[i] <= '9') {
			i++
			return i, true, true
		}
	case i < len(word) && (c == '>' && (word[i] == '|' || word[i] == '<') || c == '<' && word[i] == '>'):
		// `>|`, `><` and `<>`: the operator keeps both bytes, so its target is
		// never read as an operand.
		i++
	}
	return i, false, true
}

// isRedirection reports whether word is only a redirection operator (`>`, `>>`,
// `2>`, `<&`, `&>`, `>|`): the word after it is its target, not an operand of
// the command. A duplication that names its descriptor (`2>&1`) has no separate
// target word and is not reported here.
func isRedirection(word string) bool {
	end, carries, ok := redirectionPrefix(word)
	return ok && !carries && end == len(word)
}

// quotedRmOperand returns the first recursive operand after the executable rm
// whose operand hides an expansion behind a separator inside a quoted span.
// Word boundaries come from scan, the line with substitution bodies masked;
// the operand itself is returned from line.
func quotedRmOperand(line, scan string, base, after, end int) (quotedRmHit, bool) {
	recursive, endOfOptions, target := false, false, false
	var operands []quotedRmHit
	for _, span := range shellWordSpans(scan[after-base:end-base], 0, end-after) {
		word := span.text
		if target {
			target = false
			continue
		}
		if end, carries, ok := redirectionPrefix(word); ok {
			if !carries && end == len(word) {
				target = true
			}
			// Otherwise the target is written in the same word, so there is no
			// separate word to skip and the word itself is not an operand.
			continue
		}
		if !endOfOptions && word == "--" {
			endOfOptions = true
			continue
		}
		if !endOfOptions && len(word) > 1 && word[0] == '-' {
			if isRecursiveFlag(word) {
				recursive = true
			}
			continue
		}
		// The operand is reported with the span it occupies in the line, so a
		// repeated operand in an earlier stage cannot claim the report.
		operands = append(operands, quotedRmHit{
			operand: line[after+span.start : after+span.end],
			start:   after + span.start,
			end:     after + span.end,
		})
	}
	if !recursive {
		return quotedRmHit{}, false
	}
	for _, operand := range operands {
		if operandHidesExpansion(operand.operand) {
			return operand, true
		}
	}
	return quotedRmHit{}, false
}

// prefixChain tracks, word by word, whether the words read so far could stand
// ahead of an executable: only variable assignments, shell keywords that start
// a command (`then`, `do`), and command wrappers with the options and values
// they take may (`sudo -u root rm`, `if true; then rm`). The first other word
// makes every later word of the same command an argument, and a quoted word is
// never a prefix, so `"echo" rm` stays a command of echo.
type prefixChain struct {
	wrapper string // wrapper whose option list is still being read
	pending bool   // the last option of wrapper waits for its value
	split   bool   // the pending value is env's split command string
	lookup  bool   // command -v/-V lists the name instead of running it
	broken  bool
}

func (c *prefixChain) feed(word string) {
	if c.broken {
		return
	}
	if c.wrapper != "" && !c.takeWrapperWord(word) {
		c.wrapper = ""
		c.split = false
	}
	if c.wrapper != "" {
		return
	}
	switch {
	case isAssignment(word), isCommandKeyword(word):
	case isCommandWrapper(word):
		c.wrapper = word
		c.pending = false
	default:
		c.broken = true
	}
}

// wrapperConsumes reports whether the wrapper's option list would consume
// word instead of letting it stand as the executable (`env -u rm`).
func (c *prefixChain) wrapperConsumes(word string) bool {
	if c.wrapper == "" {
		return false
	}
	if c.lookup {
		// `command -v rm ...` describes the name; nothing after it runs.
		return true
	}
	if c.pending {
		// A required value is taken as written even when it looks like an
		// option: `xargs -I -n rm` uses -n as the replacement string.
		return true
	}
	if strings.HasPrefix(word, "-") {
		return true
	}
	// env takes assignments after its options (`env FOO=1 rm`).
	return c.wrapper == "env" && isAssignment(word)
}

// takeWrapperWord reports whether the wrapper's option list consumes word.
func (c *prefixChain) takeWrapperWord(word string) bool {
	if !c.wrapperConsumes(word) {
		return false
	}
	if c.pending {
		c.pending = false
		return true
	}
	if strings.HasPrefix(word, "-") {
		c.pending = wrapperOptionTakesValue(c.wrapper, word)
		c.split = c.pending && isSplitStringOption(c.wrapper, word)
		if c.wrapper == "command" && !strings.HasPrefix(word, "--") && strings.ContainsAny(word[1:], "vV") {
			// `command -v` and `command -V` (also combined as -pv) look the
			// name up instead of executing it; `command -p` still runs it.
			c.lookup = true
		}
		if c.wrapper == "sudo" && sudoListsPermissions(word) {
			// `sudo -l rm -rf dir` asks whether rm may run; nothing runs.
			c.lookup = true
		}
		return true
	}
	return true
}

// sudoListsPermissions reports whether option puts sudo in the mode that lists
// the commands the user may run instead of running one (`sudo -l`, `-ll`,
// `--list`). The short forms combine with other flags (`-nl`), so the group is
// walked left to right; a value-taking option ends the group because the rest
// of the word is its value (`-plog` is `-p log`, not `--list`).
func sudoListsPermissions(option string) bool {
	if strings.HasPrefix(option, "--") {
		return option == "--list"
	}
	for i := 1; i < len(option); i++ {
		if option[i] == 'l' {
			return true
		}
		if takesValue("sudo", option[i:i+1]) {
			return false
		}
	}
	return false
}

// takeSplitString reports the command line env would run for word. env -S and
// --split-string splice their value into the command, so the value starts the
// command instead of hiding behind a metadata option.
func (c *prefixChain) takeSplitString(word string) (string, bool) {
	if c.broken {
		return "", false
	}
	if c.split {
		c.pending, c.split = false, false
		return unquoteShellWord(word), true
	}
	if c.wrapper != "env" || c.pending {
		return "", false
	}
	if strings.HasPrefix(word, "--split-string=") {
		return unquoteShellWord(word[len("--split-string="):]), true
	}
	if strings.HasPrefix(word, "-S") && len(word) > 2 {
		return unquoteShellWord(word[2:]), true
	}
	return "", false
}

// isSplitStringOption reports whether option makes env splice its value into
// the command it runs.
func isSplitStringOption(wrapper, option string) bool {
	return wrapper == "env" && (option == "-S" || option == "--split-string")
}

// cmdWord is one argument of the command env -S builds. literal marks a word
// that comes from the split string: env passes it through untouched, so a
// separator or `$` inside it is text, not a shell expansion.
type cmdWord struct {
	text    string
	literal bool
}

// scanArgvForQuotedRm inspects the argv env would execute. The words arrive as
// arguments with no shell separators, so only a word that still belongs to the
// shell line can carry an expansion; depth bounds nested split strings.
func scanArgvForQuotedRm(words []cmdWord, depth int) (quotedRmHit, bool) {
	var chain prefixChain
	for i, word := range words {
		if chain.broken || chain.lookup {
			return quotedRmHit{}, false
		}
		if value, ok := chain.takeSplitString(word.text); ok {
			split, valid := envSplitWords(value)
			if !valid {
				return quotedRmHit{}, false
			}
			next := make([]cmdWord, 0, len(split)+len(words)-i)
			for _, v := range split {
				next = append(next, cmdWord{text: v, literal: true})
			}
			next = append(next, words[i+1:]...)
			if depth >= maxSplitDepth {
				return quotedRmHit{operand: argvText(next), uninspected: true}, true
			}
			return scanArgvForQuotedRm(next, depth+1)
		}
		if !chain.wrapperConsumes(word.text) && isRmArgvWord(word.text) {
			if operand, found := quotedRmArgvOperands(words[i+1:]); found {
				return quotedRmHit{operand: operand}, true
			}
			return quotedRmHit{}, false
		}
		chain.feed(word.text)
	}
	return quotedRmHit{}, false
}

// argvText joins an argv back into one operand for a report, so a finding
// raised at the recursion bound still carries the text left uninspected.
func argvText(words []cmdWord) string {
	texts := make([]string, len(words))
	for i, word := range words {
		texts[i] = word.text
	}
	return strings.Join(texts, " ")
}

// isRmArgvWord reports whether an argv word names the rm executable. An argv
// word is whole, so any basename rm counts.
func isRmArgvWord(word string) bool {
	return word == "rm" || strings.HasSuffix(word, "/rm")
}

// quotedRmArgvOperands returns the first recursive rm operand that hides an
// expansion. Only shell words count: a split-string operand carries literal
// text, so a `$` in it never expands.
func quotedRmArgvOperands(words []cmdWord) (string, bool) {
	recursive, endOfOptions := false, false
	var operands []cmdWord
	for i := 0; i < len(words); i++ {
		word := words[i]
		if !endOfOptions && word.text == "--" {
			endOfOptions = true
			continue
		}
		if !endOfOptions && len(word.text) > 1 && word.text[0] == '-' {
			if isRecursiveFlag(word.text) {
				recursive = true
			}
			continue
		}
		// A redirection written in the shell line is not an operand, and
		// neither is the word its target occupies. The split string cannot
		// hold one: env passes its words through as arguments.
		if !word.literal {
			if end, carries, ok := redirectionPrefix(word.text); ok {
				if !carries && end == len(word.text) && i+1 < len(words) {
					i++ // the target is the next word
				}
				continue
			}
		}
		operands = append(operands, word)
	}
	if !recursive {
		return "", false
	}
	for _, operand := range operands {
		if !operand.literal && operandHidesExpansion(operand.text) {
			return operand.text, true
		}
	}
	return "", false
}

// envSplitWords splits the value of env -S the way coreutils does: whitespace
// separates arguments, single and double quotes group, backslash sequences are
// processed, and a `#` as the first character of an argument ignores the rest.
// It reports false when env itself rejects the string: a `$` must begin a
// `${NAME}` expansion, and env exits before running any command otherwise.
// Every returned word is literal: env performs no shell separator or
// substitution handling on the value.
func envSplitWords(s string) ([]string, bool) {
	var words []string
	var word strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(s); i++ {
		if !inWord && s[i] == '#' {
			break
		}
		switch c := s[i]; c {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			flush()
		case '\'':
			inWord = true
			for i++; i < len(s) && s[i] != '\''; i++ {
				if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\'' || s[i+1] == '\\') {
					i++
				}
				word.WriteByte(s[i])
			}
		case '"':
			inWord = true
			for i++; i < len(s); i++ {
				if s[i] == '\\' && i+1 < len(s) {
					switch s[i+1] {
					case '"', '\\', '$', '#', '`':
						i++
						word.WriteByte(s[i])
						continue
					case '_':
						i++
						word.WriteByte(' ')
						continue
					}
				}
				if s[i] == '"' {
					break
				}
				word.WriteByte(s[i])
			}
		case '\\':
			inWord = true
			if i+1 >= len(s) {
				continue
			}
			i++
			switch s[i] {
			case 'c':
				// \c ignores the rest of the string.
				flush()
				return words, true
			case 'f':
				word.WriteByte('\f')
			case 'n':
				word.WriteByte('\n')
			case 'r':
				word.WriteByte('\r')
			case 't':
				word.WriteByte('\t')
			case 'v':
				word.WriteByte('\v')
			case '_':
				// Outside quotes \_ separates arguments.
				flush()
			default:
				word.WriteByte(s[i])
			}
		case '$':
			if i+1 >= len(s) || s[i+1] != '{' {
				return nil, false
			}
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return nil, false
			}
			end += i + 2
			// env expands ${NAME}; the runtime value is unknown, so the pattern
			// stays as literal text.
			word.WriteString(s[i : end+1])
			inWord = true
			i = end
		default:
			inWord = true
			word.WriteByte(c)
		}
	}
	flush()
	return words, true
}

// unquoteShellWord removes the quoting the shell applies to one word, leaving
// the text the wrapped program receives.
func unquoteShellWord(word string) string {
	var b strings.Builder
	for i := 0; i < len(word); i++ {
		switch word[i] {
		case '\'':
			for i++; i < len(word) && word[i] != '\''; i++ {
				b.WriteByte(word[i])
			}
		case '"':
			for i++; i < len(word); i++ {
				if word[i] == '\\' && i+1 < len(word) {
					switch word[i+1] {
					case '"', '\\', '$', '`':
						i++
						b.WriteByte(word[i])
						continue
					}
				}
				if word[i] == '"' {
					break
				}
				b.WriteByte(word[i])
			}
		case '\\':
			if i+1 < len(word) {
				i++
				b.WriteByte(word[i])
			}
		default:
			b.WriteByte(word[i])
		}
	}
	return b.String()
}

// shellWordSpan is one word of a command segment with its byte offsets.
type shellWordSpan struct {
	text  string
	start int
	end   int
}

// shellWordSpans splits line[start:end] into words:
// quoted and escaped bytes stay part of the word, and a `#` at a word start
// opens a comment.
func shellWordSpans(line string, start, end int) []shellWordSpan {
	var spans []shellWordSpan
	for i := start; i < end; {
		switch line[i] {
		case ' ', '\t', '\r':
			i++
			continue
		case '#':
			return spans
		}
		wordStart := i
		for i < end {
			c := line[i]
			if c == ' ' || c == '\t' || c == '\r' {
				break
			}
			switch c {
			case '\'':
				i++
				for i < end && line[i] != '\'' {
					i++
				}
				if i < end {
					i++
				}
			case '"':
				i++
				for i < end {
					if line[i] == '\\' && i+1 < end {
						i += 2
						continue
					}
					if line[i] == '"' {
						i++
						break
					}
					i++
				}
			case '\\':
				i++
				if i < end {
					i++
				}
			default:
				i++
			}
		}
		spans = append(spans, shellWordSpan{text: line[wordStart:i], start: wordStart, end: i})
	}
	return spans
}

// isCommandKeyword reports whether word is a shell keyword that ends a
// compound-command header and is directly followed by a command of its own
// (`if ...; then rm`), or the brace that opens a brace group
// (`{ rm ...; }`). Keywords are only accepted ahead of a wrapper chain, so
// `echo then rm` still fails on its first word.
func isCommandKeyword(word string) bool {
	switch word {
	case "if", "then", "elif", "else", "while", "until", "do", "time", "!", "{":
		return true
	}
	return false
}

// isAssignment reports whether word is a leading NAME=VALUE variable
// assignment.
func isAssignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	if !ok || name == "" {
		return false
	}
	// A variable name cannot start with a digit.
	if name[0] >= '0' && name[0] <= '9' {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isShellWordByte(name[i]) {
			return false
		}
	}
	return true
}

// isCommandWrapper reports whether word is a command wrapper that preserves
// the wrapped command's identity.
func isCommandWrapper(word string) bool {
	switch word {
	case "sudo", "exec", "env", "nohup", "nice", "command", "xargs":
		return true
	}
	return false
}

// wrapperOptionTakesValue reports whether option consumes the next word when
// it follows the given wrapper. An attached value (`-uroot`, `--user=root`)
// consumes nothing further.
func wrapperOptionTakesValue(wrapper, option string) bool {
	if strings.HasPrefix(option, "--") {
		if strings.ContainsRune(option, '=') {
			return false
		}
		return takesValue(wrapper, option[2:])
	}
	// A grouped word may end with an option that still needs its own value
	// (`sudo -Eu root`). Read it left to right: the first value-taking option
	// consumes the rest of the word as an attached value (`-uroot`), and only
	// an option at the last position consumes the next word.
	for i := 1; i < len(option); i++ {
		if !takesValue(wrapper, option[i:i+1]) {
			continue
		}
		return i == len(option)-1
	}
	return false
}

func takesValue(wrapper, name string) bool {
	switch wrapper {
	case "sudo":
		switch name {
		case "u", "g", "h", "p", "C", "T", "r", "t", "U", "D", "R",
			"user", "group", "host", "prompt", "close-from", "command-timeout",
			"role", "type", "other-user", "chdir", "chroot":
			return true
		}
	case "env":
		switch name {
		case "u", "C", "S", "unset", "chdir", "split-string":
			return true
		}
	case "nice":
		switch name {
		case "n", "adjustment":
			return true
		}
	case "xargs":
		switch name {
		case "a", "d", "E", "I", "L", "n", "P", "s",
			"arg-file", "delimiter", "eof", "replace", "max-lines",
			"max-args", "max-procs", "max-chars":
			return true
		}
	case "exec":
		return name == "a"
	}
	return false
}

// isSubstitutionOpener reports whether the `(` at pos opens a command
// substitution (`$(`) or a process substitution (`<(` or `>(`).
func isSubstitutionOpener(line string, pos int) bool {
	if pos == 0 {
		return false
	}
	switch line[pos-1] {
	case '$', '<', '>':
		return true
	}
	return false
}

// substitutionFollowsRedirection reports whether the substitution opening at
// pos is the target of a redirection (`>$(cmd)`, `2>$(cmd)`) or a process
// substitution (`<(cmd)`). Neither ends the simple command, so an rm operand
// written after it still belongs to the rm. A command-position substitution
// (`$(cmd) rm ...`) or one inside an assignment does not qualify.
func substitutionFollowsRedirection(line string, start, pos int) bool {
	// The word before the opener is read backwards rather than retokenizing
	// the whole prefix: several sibling substitutions in one command would
	// otherwise tokenize the same leading words once per substitution.
	i := pos - 1
	for i >= start && (line[i] == ' ' || line[i] == '\t') {
		i--
	}
	end := i + 1
	for i >= start && !isWordBreak(line[i]) {
		i--
	}
	last := strings.TrimSuffix(line[i+1:end], "$")
	return last != "" && isRedirection(last)
}

// closeParenCounts returns, for every offset of line, how many `)` bytes the
// line still holds from there. A scan that has opened more levels than closers
// remain cannot close, so it stops instead of reading to the end. Building the
// counts once keeps a line full of openers with no closer linear: rescanning
// the rest of the line for every candidate would be quadratic on bundle text.
func closeParenCounts(line string) []int32 {
	counts := make([]int32, len(line)+1)
	var n int32
	for i := len(line) - 1; i >= 0; i-- {
		if line[i] == ')' {
			n++
		}
		counts[i] = n
	}
	return counts
}

// matchingParen returns the offset of the `)` that closes the `(` at pos,
// skipping quoted and escaped characters. closes comes from closeParenCounts
// for the same line; a nil index only drops the early exit.
func matchingParen(line string, pos int, closes []int32) (int, bool) {
	depth, escaped := 0, false
	inSingle, inDouble := false, false
	for i := pos; i < len(line); i++ {
		c := line[i]
		switch {
		case escaped:
			escaped = false
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
		case inDouble:
			switch c {
			case '\\':
				escaped = true
			case '"':
				inDouble = false
			}
		default:
			switch c {
			case '\\':
				escaped = true
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '(':
				depth++
				if closes != nil && depth > int(closes[i+1]) {
					// More levels are open than there are closers left.
					return 0, false
				}
			case ')':
				depth--
				if depth == 0 {
					return i, true
				}
			}
		}
	}
	return 0, false
}

func isShellWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isRecursiveFlag(word string) bool {
	if strings.HasPrefix(word, "--") {
		name := word[2:]
		return name != "" && !strings.ContainsRune(name, '=') && strings.HasPrefix("recursive", name)
	}
	for i := 1; i < len(word); i++ {
		if word[i] == 'r' || word[i] == 'R' {
			return true
		}
	}
	return false
}

// shellCodeMask marks the characters that belong to unquoted code. A command
// name inside a quoted string or after a comment is not a command.
func shellCodeMask(line string) []bool {
	mask := make([]bool, len(line))
	inSingle, inDouble, escaped := false, false, false
	atWordStart := true

	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case escaped:
			escaped = false
			mask[i] = !inSingle && !inDouble
			atWordStart = false
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
		case inDouble:
			switch c {
			case '\\':
				escaped = true
			case '"':
				inDouble = false
			}
		default:
			switch c {
			case '\\':
				escaped = true
				mask[i] = true
				atWordStart = false
			case '\'':
				inSingle = true
				atWordStart = false
			case '"':
				inDouble = true
				atWordStart = false
			case '#':
				if atWordStart {
					return mask
				}
				mask[i] = true
				atWordStart = false
			case ' ', '\t':
				mask[i] = true
				atWordStart = true
			case ';', '&', '|':
				mask[i] = true
				atWordStart = true
			default:
				mask[i] = true
				atWordStart = false
			}
		}
	}
	return mask
}

// isDoubleQuoteEscapable reports whether a backslash gives the next byte
// special meaning inside double quotes.
func isDoubleQuoteEscapable(c byte) bool {
	switch c {
	case '$', '`', '"', '\\', '\n':
		return true
	}
	return false
}

// operandHidesExpansion reports whether a word hides the path rm removes: a
// separator inside a double-quoted span before an expansion anywhere later in
// the same word, or a backtick substitution that the shell runs before rm sees
// the word, so the operand is the output of a command rather than the text
// written here. A single-quoted or escaped `$` expands nothing, and a backtick
// in that position is literal text.
func operandHidesExpansion(operand string) bool {
	inSingle, inDouble, escaped := false, false, false
	separatorInDouble := false

	for i := 0; i < len(operand); i++ {
		c := operand[i]
		switch {
		case escaped:
			escaped = false
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
		case inDouble:
			switch c {
			case '\\':
				// Inside double quotes a backslash only escapes $, `, ", \
				// and newline; before anything else it stays literal and the
				// next byte keeps its meaning, so `a\;$T` still holds a
				// separator ahead of the expansion.
				if i+1 < len(operand) && isDoubleQuoteEscapable(operand[i+1]) {
					escaped = true
				}
			case '"':
				inDouble = false
			case '$':
				if separatorInDouble && expansionStartsAt(operand, i) {
					return true
				}
			case '`':
				// The body runs and its output is the operand.
				return true
			case ';', '&', '|', '#':
				separatorInDouble = true
			}
		default:
			switch c {
			case '\\':
				escaped = true
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '`':
				return true
			case '$':
				if separatorInDouble && expansionStartsAt(operand, i) {
					return true
				}
			}
		}
	}
	return false
}

// expansionStartsAt reports whether the `$` at i opens a shell expansion. A
// bare dollar sign at the end of a word or before a quote is literal text.
func expansionStartsAt(s string, i int) bool {
	if i+1 >= len(s) {
		return false
	}
	switch c := s[i+1]; c {
	case '{', '(', '$', '#', '?', '!', '@', '*', '-':
		return true
	default:
		return isShellWordByte(c)
	}
}

// determineVerdict determines the overall verdict based on findings
func (s *Scanner) determineVerdict(findings []Finding) string {
	if len(findings) == 0 {
		return "safe"
	}

	hasCritical := false
	hasHigh := false

	for _, f := range findings {
		if f.Severity == "critical" {
			hasCritical = true
		} else if f.Severity == "high" {
			hasHigh = true
		}
	}

	if hasCritical {
		return "dangerous"
	}
	if hasHigh {
		return "caution"
	}
	return "caution"
}

// HasCriticalChecks if any finding is critical severity
func (r *ScanResult) HasCritical() bool {
	for _, f := range r.Findings {
		if f.Severity == "critical" {
			return true
		}
	}
	return false
}

// CountBySeverity counts findings by severity level
func (r *ScanResult) CountBySeverity(severity string) int {
	count := 0
	for _, f := range r.Findings {
		if f.Severity == severity {
			count++
		}
	}
	return count
}
