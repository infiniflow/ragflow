//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package chunk

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// backtickWrappedRE matches a backtick-wrapped multi-character token.
// Case-sensitive on purpose (see #17384).
var backtickWrappedRE = regexp.MustCompile("`([^`]+)`")

// HasWrappedDelimiter reports whether the delimiter field contains at least
// one backtick-wrapped token. Used to decide the historical "custom delimiter"
// mode that bypasses chunk_token_num. Separate from whether any delimiter is
// present after parsing (bare single-character delimiters still split).
func HasWrappedDelimiter(s string) bool {
	if s == "" {
		return false
	}
	return backtickWrappedRE.MatchString(s)
}

// ParseDelimiterField converts the legacy Python delimiter string into the
// canonical delimiter list used by the Go pipeline. Characters outside
// backticks are individual Unicode delimiters; a backtick-wrapped token stays
// as one list entry so multi-character delimiters remain lossless.
//
// CRLF / CR line endings inside the field are normalized to LF before parsing,
// mirroring Python's parse_delimiter_field (rag/nlp/delim.py): a user typing
// "`\r\n`" and a user typing "`\n`" get the same effective delimiter. This has
// to happen here, on the delimiter side, because the chunkers normalize the
// document text before splitting: a delimiter that still carries "\r" would
// never match the normalized text and the whole document would stay one chunk.
func ParseDelimiterField(value string) []string {
	if value == "" {
		return []string{}
	}
	value = normalizeFieldNewlines(value)
	var delimiters []string
	var wrapped strings.Builder
	inWrapped := false
	for _, r := range value {
		if r == '`' {
			if inWrapped {
				wrapped.WriteRune(r)
				delimiters = append(delimiters, wrapped.String())
				wrapped.Reset()
				inWrapped = false
			} else {
				inWrapped = true
				wrapped.WriteRune(r)
			}
			continue
		}
		if inWrapped {
			wrapped.WriteRune(r)
			continue
		}
		delimiters = append(delimiters, string(r))
	}
	if wrapped.Len() > 0 {
		delimiters = append(delimiters, wrapped.String())
	}
	return delimiters
}

// normalizeFieldNewlines turns CRLF and standalone CR into LF, matching
// normalize_text_newlines on the delimiter field in Python's
// parse_delimiter_field. Chunkers normalize the document text the same way, so
// the delimiter must be normalized too or a "`\r\n`" delimiter would stop
// matching the (now LF) text.
func normalizeFieldNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// CompileDelimiterPattern builds an alternation regex from delimiter strings.
//
// Each delimiter is regexp.QuoteMeta'd so whitespace and metacharacters match
// literally. Returns nil when delimiters is empty or yields no non-empty
// entries. The pattern is intended for use with a capturing split (so
// delimiters appear in the split output) or FindAllStringIndex.
func CompileDelimiterPattern(delimiters []string) *regexp.Regexp {
	if len(delimiters) == 0 {
		return nil
	}
	escaped := make([]string, 0, len(delimiters))
	for _, d := range delimiters {
		if d == "" {
			continue
		}
		escaped = append(escaped, regexp.QuoteMeta(d))
	}
	if len(escaped) == 0 {
		return nil
	}
	return regexp.MustCompile(strings.Join(escaped, "|"))
}

// CompileDelimiterPatternList builds an alternation regex from a
// TokenChunker-style []string delimiter list, with a shared policy for how
// backtick-wrapped and bare entries are treated. Every non-empty entry is
// regexp.QuoteMeta'd and the result is sorted longest-first (stable by rune
// count) so a longer delimiter always wins over a shorter prefix inside it.
//
//   - Backtick-wrapped entries (“ `abc` “) contribute their INNER content as
//     the split pattern; the backticks are stripped. The wrapping is the
//     delimiter-list quoting syntax that opts an entry into the active set.
//   - Bare entries (e.g. ". ") behave according to keepBare:
//     keepBare=false (the main `delimiters` list): a bare entry is IGNORED for
//     the active pattern — it only influences merge paths when no custom
//     pattern exists.
//     keepBare=true (the `children_delimiters` list): a bare entry is KEPT
//     active, because every non-empty children delimiter splits — including
//     bare ones.
//
// Returns nil when no active entry remains. This helper exists for the
// dataflow list API. Call ParseDelimiterField before it when consuming the
// legacy single-string parser_config field.
func CompileDelimiterPatternList(delims []string, keepBare bool) *regexp.Regexp {
	var out []string
	seen := make(map[string]struct{})
	for _, d := range delims {
		if d == "" {
			continue
		}
		if strings.HasPrefix(d, "`") && strings.HasSuffix(d, "`") && len(d) >= 2 {
			inner := d[1 : len(d)-1]
			if inner == "" {
				continue
			}
			if _, ok := seen[inner]; ok {
				continue
			}
			seen[inner] = struct{}{}
			out = append(out, inner)
			continue
		}
		if !keepBare {
			continue
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		return utf8.RuneCountInString(out[i]) > utf8.RuneCountInString(out[j])
	})
	escaped := make([]string, 0, len(out))
	for _, d := range out {
		escaped = append(escaped, regexp.QuoteMeta(d))
	}
	return regexp.MustCompile(strings.Join(escaped, "|"))
}

// CompileDelimiterListPattern compiles a TokenChunker-style []string delimiter
// list. It is CompileDelimiterPatternList with keepBare=false: backtick entries
// contribute their inner content and bare entries are ignored for the active
// pattern (they only steer merge paths when no custom pattern exists).
//
// This helper exists for the dataflow list API.
func CompileDelimiterListPattern(delims []string) *regexp.Regexp {
	return CompileDelimiterPatternList(delims, false)
}

// HasCustomDelimiterList reports whether any entry in a TokenChunker-style
// delimiter list uses backtick syntax.
func HasCustomDelimiterList(delims []string) bool {
	for _, d := range delims {
		if strings.HasPrefix(d, "`") && strings.HasSuffix(d, "`") && len(d) >= 2 {
			return true
		}
	}
	return false
}

// CustomDelimiterPrefixes returns the inner text of every backtick-wrapped
// entry in a TokenChunker-style delimiter list, longest-first and deduplicated.
// Used when a custom delimiter marks record boundaries across DOCX paragraphs.
func CustomDelimiterPrefixes(delims []string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, d := range delims {
		if !strings.HasPrefix(d, "`") || !strings.HasSuffix(d, "`") || len(d) < 2 {
			continue
		}
		inner := d[1 : len(d)-1]
		if inner == "" {
			continue
		}
		if _, ok := seen[inner]; ok {
			continue
		}
		seen[inner] = struct{}{}
		out = append(out, inner)
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		return utf8.RuneCountInString(out[i]) > utf8.RuneCountInString(out[j])
	})
	return out
}
