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

package agentic_rag

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Citation support for agentic deliverables.
//
// The naive pipeline earns its [ID:N] markers two probabilistic ways: a
// prompt asking the model to emit them, and an embedding-similarity pass
// (InsertCitations) guessing which sentence came from which chunk. The
// agentic deliverable needs neither: EVERY matrix/chain line already cites
// its provenance explicitly as `chunk_id: <id>` — fields the answer auditor
// verifies character-for-character against list_chunks output. So the port
// is deterministic: extract the cited ids, and let the caller (chat
// pipeline) fetch those chunks and number them; [ID:N] markers are then
// appended mechanically, N being the chunk's position in the reference
// payload the frontend already resolves ([ID:N] -> reference.chunks[N],
// N 0-based — the same contract naive answers ship).

// citedChunkIDRe matches an explicit `chunk_id: <id>` provenance field for a
// corpus chunk or web passage.
var citedChunkIDRe = regexp.MustCompile(`chunk_id:\s*([A-Za-z0-9_-]+)`)

// ExtractCitedChunkIDs returns the chunk ids the deliverable cites, in
// first-appearance order, deduplicated. Ids that appear on several lines
// (the same chunk backing a Tested and a Clue line) yield ONE entry: the
// reference payload lists each chunk once and every occurrence of the id
// gets the same [ID:N] marker.
func ExtractCitedChunkIDs(final string) []string {
	if final == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, m := range citedChunkIDRe.FindAllStringSubmatch(final, -1) {
		id := m[1]
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// RewriteProvenance rewrites each provenance tuple IN PLACE: the tuple (or a bare
// `chunk_id: <id>` field) becomes the canonical `[ID:N]` marker at the same position, N
// being the citation key's 0-based position in the reference payload. index maps a key — a
// corpus chunk_id, or a web url — to that position, and the caller builds the payload in
// the same order, so the client resolves the marker as reference.chunks[N].
//
// Nothing of the machine-readable field reaches the user: the whole tuple goes, including
// its doc/snippet columns. A tuple whose key is not in index keeps its text, so an
// unverifiable citation stays visible rather than silently vanishing or pointing at a
// wrong index; that also makes the pass idempotent (a rewritten line no longer holds a
// tuple).
func RewriteProvenance(answer string, index map[string]int) string {
	if answer == "" || len(index) == 0 {
		return answer
	}
	lines := strings.Split(answer, "\n")
	for li, line := range lines {
		if !strings.Contains(line, "chunk_id:") && !strings.Contains(line, "source: web") {
			continue
		}
		line = rewriteDocumentTuples(line, func(chunkID, _ string) string {
			if n, ok := index[chunkID]; ok && chunkID != "" {
				return fmt.Sprintf("[ID:%d]", n)
			}
			return ""
		})
		lines[li] = replaceProvenance(line, index)
	}
	return strings.Join(lines, "\n")
}

// replaceProvenance rewrites one line's resolvable provenance fields in place. A
// parenthesised tuple is replaced whole (so its doc/snippet columns disappear with it); a
// bare `chunk_id: <id>` field is replaced on its own, so an answer that never followed the
// tuple contract still gets markers.
func replaceProvenance(line string, index map[string]int) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] == '(' {
			if end, ok := tupleEnd(line, i); ok {
				if n, ok := tupleMark(line[i:end+1], index); ok {
					writeMarker(&b, n)
				} else {
					b.WriteString(line[i : end+1]) // not a provenance tuple, or unresolvable
				}
				i = end + 1
				continue
			}
		}
		if m := citedChunkIDRe.FindStringSubmatchIndex(line[i:]); m != nil && m[0] == 0 {
			if n, ok := index[line[i+m[2]:i+m[3]]]; ok {
				writeMarker(&b, n)
				i += m[1]
				continue
			}
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}

func writeMarker(b *strings.Builder, n int) {
	b.WriteString("[ID:")
	b.WriteString(strconv.Itoa(n))
	b.WriteString("]")
}

// tupleMark returns the payload position a provenance tuple cites, when it resolves: a
// corpus tuple by its chunk_id, a web tuple by its url.
func tupleMark(group string, index map[string]int) (int, bool) {
	if m := citedChunkIDRe.FindStringSubmatch(group); m != nil {
		n, ok := index[m[1]]
		return n, ok
	}
	if !strings.Contains(group, "source: web") {
		return 0, false
	}
	m := citedWebURLRe.FindStringSubmatch(group)
	if m == nil {
		return 0, false
	}
	n, ok := index[m[1]]
	return n, ok
}

var documentMarkerFieldRE = regexp.MustCompile(`^(?:\[ID:\d+\]\s*)+$`)

// rewriteDocumentTuples replaces single-line document tuples with recognized sources.
func rewriteDocumentTuples(line string, replacement func(string, string) string) string {
	if !strings.Contains(line, "doc_id:") {
		return line
	}
	var out strings.Builder
	copied := 0
	for i := 0; i < len(line); {
		offset := strings.IndexAny(line[i:], "(（")
		if offset < 0 {
			break
		}
		start := i + offset
		_, width := utf8.DecodeRuneInString(line[start:])
		i = start + width
		end, chunkID, markers := parseDocumentTuple(line[i:])
		if end == 0 {
			continue
		}
		rewritten := replacement(chunkID, markers)
		if rewritten == "" {
			continue
		}
		out.WriteString(line[copied:start])
		out.WriteString(rewritten)
		i += end
		copied = i
	}
	out.WriteString(line[copied:])
	return out.String()
}

// parseDocumentTuple scans top-level fields and returns the offset after the
// closing parenthesis, measured from the first byte inside the group.
func parseDocumentTuple(s string) (end int, chunkID, markers string) {
	var fields []string
	depth, fieldStart := 0, 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '"', '“':
			size = scanDocumentQuote(s[i:])
			if size == 0 {
				return 0, "", ""
			}
		case '(', '（':
			depth++
		case ')', '）':
			if depth == 0 {
				fields = append(fields, s[fieldStart:i])
				chunkID, markers := parseDocumentSources(fields)
				return i + size, chunkID, markers
			}
			depth--
		case ',', '，':
			if depth == 0 {
				fields = append(fields, s[fieldStart:i])
				fieldStart = i + size
			}
		}
		i += size
	}
	return 0, "", ""
}

// scanDocumentQuote returns the byte offset after a quoted value, or zero if
// it cannot find a matching closing quote.
func scanDocumentQuote(s string) int {
	open, size := utf8.DecodeRuneInString(s)
	closeQuote := open
	switch open {
	case '"':
	case '“':
		closeQuote = '”'
	default:
		return 0
	}
	depth := 1
	for i := size; i < len(s); {
		r, width := utf8.DecodeRuneInString(s[i:])
		i += width
		switch {
		case open == '"' && r == '\\':
			_, escapedWidth := utf8.DecodeRuneInString(s[i:])
			i += escapedWidth
		case open == '“' && r == open:
			depth++
		case r == closeQuote:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return 0
}

func parseDocumentSources(fields []string) (chunkID, citationMarkers string) {
	var hasDocID bool
	var markers strings.Builder
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		key, value, _ := strings.Cut(field, ":")
		switch key {
		case "doc", "doc_name":
		case "doc_id":
			hasDocID = strings.TrimSpace(value) != ""
		case "chunk_id":
			match := citedChunkIDRe.FindStringSubmatch(field)
			if match == nil || match[0] != field {
				return "", ""
			}
			chunkID = match[1]
		case "snippet":
			snippet := strings.TrimSpace(value)
			if end := scanDocumentQuote(snippet); end == 0 || end != len(snippet) {
				return "", ""
			}
		default:
			if !documentMarkerFieldRE.MatchString(field) {
				return "", ""
			}
			markers.WriteString(field)
		}
	}
	if !hasDocID {
		return "", ""
	}
	return chunkID, markers.String()
}

// CitedWebSource is a web passage the answer cites, exactly as the model declared it. The
// turn keeps no record of what a search served, so a web citation is the model's own
// claim: its url, title and snippet all come from the answer's provenance tuple.
type CitedWebSource struct {
	URL     string
	Title   string
	Snippet string
}

var (
	// citedWebURLRe matches the `url:` field of a web provenance tuple; the group is only
	// treated as web when it also says `source: web` (see tupleMark / ExtractCitedWebSources).
	citedWebURLRe = regexp.MustCompile(`url:\s*([^\s,)]+)`)
	// citedWebTitleRe and citedWebSnippetRe carry the other two fields the client shows.
	citedWebTitleRe   = regexp.MustCompile(`title:\s*([^,)]+)`)
	citedWebSnippetRe = regexp.MustCompile(`snippet:\s*"([^"]*)"`)
)

// ExtractCitedWebSources returns the web passages the answer cites, in first-appearance
// order, deduplicated by url.
func ExtractCitedWebSources(final string) []CitedWebSource {
	if final == "" || !strings.Contains(final, "source: web") {
		return nil
	}
	var out []CitedWebSource
	seen := make(map[string]bool)
	for i := 0; i < len(final); {
		if final[i] != '(' {
			i++
			continue
		}
		end, ok := tupleEnd(final, i)
		if !ok {
			i++
			continue
		}
		group := final[i : end+1]
		i = end + 1
		if !strings.Contains(group, "source: web") {
			continue
		}
		u := citedWebURLRe.FindStringSubmatch(group)
		if u == nil || seen[u[1]] {
			continue
		}
		seen[u[1]] = true
		src := CitedWebSource{URL: u[1]}
		if t := citedWebTitleRe.FindStringSubmatch(group); t != nil {
			src.Title = strings.TrimSpace(t[1])
		}
		if s := citedWebSnippetRe.FindStringSubmatch(group); s != nil {
			src.Snippet = s[1]
		}
		out = append(out, src)
	}
	return out
}

// tupleEnd returns the index of the ')' closing the '(' at start, ignoring parentheses
// inside a double-quoted span (a snippet routinely contains them). ok is false when the
// group is never closed, in which case the caller must not treat it as a tuple.
func tupleEnd(s string, start int) (int, bool) {
	inQuote := false
	for i := start + 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if inQuote {
				i++ // an escaped char inside the snippet cannot close the quote
			}
		case '"':
			inQuote = !inQuote
		case ')':
			if !inQuote {
				return i, true
			}
		}
	}
	return 0, false
}

//
// The tool results the model reads carry a `ref="n"` attribute on every passage
// (see EvidenceRegistry), and the prompt asks it to end each corpus-backed line
// with that handle: `[ID:n]`. The number names the passage the model was SHOWN,
// so it is checkable against what actually reached the context — unlike a chunk
// id the model could invent. The two helpers below turn those handles into the
// reference list the client resolves.

// citedRefRE matches the canonical `[ID:n]` handle and the bare `[n]` form
// accepted by the agentic citation contract. Bare numeric markers are bounded
// by the evidence registry before they can resolve, so ordinary bracketed
// numbers such as years remain untouched when they do not name a passage.
var citedRefRE = regexp.MustCompile(`(?i)\[(?:id\s*:\s*)?(\d+)\]`)

var citedURLRE = regexp.MustCompile(`(?i)\bhttps?://`)

// citationMarkerSpans excludes bare numbers inside URLs, where [1] can be a
// path or query component. Balanced URL parentheses are kept, while prose
// terminators and unmatched Markdown closing parentheses end a span.
// Explicit [ID:n] handles remain citation syntax.
func citationMarkerSpans(answer string) [][]int {
	matches := citedRefRE.FindAllStringSubmatchIndex(answer, -1)
	urls := citedURLRE.FindAllStringIndex(answer, -1)
	for _, span := range urls {
		end, depth := span[1], 0
		for end < len(answer) {
			r, width := utf8.DecodeRuneInString(answer[end:])
			if unicode.IsSpace(r) || strings.ContainsRune("<>\"`。！？；，、（）", r) || (r == ')' && depth == 0) {
				break
			}
			switch r {
			case '(':
				depth++
			case ')':
				depth--
			}
			end += width
		}
		span[1] = end
	}
	kept := matches[:0]
	urlIndex := 0
	for _, m := range matches {
		for urlIndex < len(urls) && urls[urlIndex][1] <= m[0] {
			urlIndex++
		}
		if m[2] == m[0]+1 && urlIndex < len(urls) && m[0] >= urls[urlIndex][0] {
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

// commaCitationRE matches a handle group the model compressed into ONE marker
// ("[ID:47, ID:115]") instead of writing one marker per passage.
var commaCitationRE = regexp.MustCompile(`\[\s*ID\s*:\s*[0-9]+(?:\s*,\s*ID\s*:\s*[0-9]+)+\s*\]`)

var handleNumberRE = regexp.MustCompile(`[0-9]+`)

// ExpandCommaCitations splits a merged handle marker into one canonical marker
// per passage, so both this package's scanner and the client's citation pass
// can resolve it.
//
// A grouped marker matches neither `\[ID:(\d+)\]` nor the client's marker
// regex — both stop at the comma — so it survives every citation pass and
// reaches the UI as literal text instead of a citation. A handle naming a
// passage the registry never published (n >= maxIndex) is dropped rather than
// left pointing out of range. maxIndex <= 0 means the caller has no registry
// to bound against, and the text is left untouched.
func ExpandCommaCitations(answer string, maxIndex int) string {
	if answer == "" || maxIndex <= 0 || !strings.Contains(answer, ",") {
		return answer
	}
	return commaCitationRE.ReplaceAllStringFunc(answer, func(m string) string {
		var b strings.Builder
		for _, num := range handleNumberRE.FindAllString(m, -1) {
			n, err := strconv.Atoi(num)
			if err != nil || n < 0 || n >= maxIndex {
				continue
			}
			b.WriteString("[ID:")
			b.WriteString(strconv.Itoa(n))
			b.WriteString("]")
		}
		return b.String()
	})
}

// CitedIDsFromMarkers maps the answer's [ID:n] handles back to chunk ids, in
// first-citation order, deduplicated. A handle naming a passage the registry
// never published is ignored. Returns nil when the answer carries no handle
// (or no registry is available), which is the caller's signal to fall back to
// the raw `chunk_id:` path.
func CitedIDsFromMarkers(answer string, registry *EvidenceRegistry) []string {
	if answer == "" || registry == nil {
		return nil
	}
	ids := registry.IDs()
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, m := range citationMarkerSpans(answer) {
		n, err := strconv.Atoi(answer[m[2]:m[3]])
		if err != nil || n < 0 || n >= len(ids) {
			continue
		}
		id := ids[n]
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// ResolveCitations rewrites the answer's [ID:n] handles so they index the
// reference list the caller publishes, and returns the cited ids in that order.
//
// publishable is the id list (in order) the caller will ship as
// reference.chunks — already narrowed to the passages that resolved. The first
// passage the answer cites becomes [ID:0], the next new one [ID:1], and so on;
// a handle naming a passage absent from publishable is dropped rather than left
// pointing at a wrong index. A document tuple with standalone handles becomes
// the compacted markers after resolution.
func ResolveCitations(answer string, registry *EvidenceRegistry, publishable []string) (string, []string) {
	if answer == "" || registry == nil || len(publishable) == 0 {
		return answer, nil
	}
	ids := registry.IDs()
	pos := make(map[string]int, len(publishable))
	for i, id := range publishable {
		if _, dup := pos[id]; !dup {
			pos[id] = i
		}
	}
	seen := make(map[int]struct{})
	var cited []string
	var b strings.Builder
	b.Grow(len(answer))
	last := 0
	for _, m := range citationMarkerSpans(answer) {
		b.WriteString(answer[last:m[0]])
		last = m[1]
		marker := answer[m[0]:m[1]]
		n, err := strconv.Atoi(answer[m[2]:m[3]])
		if err != nil || n < 0 || n >= len(ids) {
			if !strings.Contains(strings.ToLower(marker), "id") {
				b.WriteString(marker)
			}
			continue
		}
		k, ok := pos[ids[n]]
		if !ok {
			if !strings.Contains(strings.ToLower(marker), "id") {
				b.WriteString(marker)
			}
			continue
		}
		if _, dup := seen[k]; !dup {
			seen[k] = struct{}{}
			cited = append(cited, ids[n])
		}
		writeMarker(&b, k)
	}
	b.WriteString(answer[last:])
	out := b.String()
	if !strings.Contains(out, "doc_id:") {
		return out, cited
	}
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		lines[i] = rewriteDocumentTuples(line, func(chunkID, markers string) string {
			if chunkID != "" {
				return ""
			}
			return markers
		})
	}
	return strings.Join(lines, "\n"), cited
}
