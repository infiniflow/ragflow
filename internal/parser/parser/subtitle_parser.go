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

// Subtitle transcripts for SubRip (.srt) and WebVTT (.vtt) files.
//
// Both formats route through the text&code family. TextParser hands their
// decoded text to subtitleTranscript, which keeps only what is said: cue
// numbers and identifiers, timing lines, the WEBVTT header, NOTE, STYLE and
// REGION blocks and formatting tags are dropped. Cues are ordered by start
// time and joined into running text, so a sentence that crosses two cues
// stays on one line.

package parser

import (
	"html"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// subtitleLineRunes bounds a transcript line when the captions have no
// sentence punctuation (common in automatic captions). The text chunker
// splits on newlines, so an unbounded line would reach it as one unit.
const subtitleLineRunes = 400

var (
	// subtitleVoiceTag matches a WebVTT voice span opener such as
	// <v Alice>, <v.loud Alice> or <v Alice Smith>.
	subtitleVoiceTag = regexp.MustCompile(`<v(?:\.[^\s>]*)?\s+([^>]*)>`)
	// subtitleTag matches any remaining markup tag: <i>, </b>, <c.yellow>,
	// <font color="red">, <00:00:01.000> timestamp tags, </v>.
	subtitleTag = regexp.MustCompile(`<[^>]*>`)
	// subtitleASSOverride matches SubStation override codes that some SRT
	// files carry, such as {\an8} or {\i1}.
	subtitleASSOverride = regexp.MustCompile(`\{\\[^}]*\}`)
	// subtitleTimestamp matches [hh:]mm:ss followed by "," (SubRip) or "."
	// (WebVTT) and the milliseconds.
	subtitleTimestamp = regexp.MustCompile(`^(?:(\d+):)?(\d{1,2}):(\d{1,2})[,.](\d{1,3})$`)
)

// isSubtitleFilename reports whether filename is a SubRip or WebVTT file.
func isSubtitleFilename(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".srt", ".vtt":
		return true
	}
	return false
}

type subtitleCue struct {
	start   int64 // milliseconds; equal to the previous cue's when unparseable
	speaker string
	text    string
}

// subtitleTranscript returns the spoken text of a SubRip or WebVTT document.
// The input must already be decoded to UTF-8 with LF line endings.
func subtitleTranscript(text string) string {
	cues := parseSubtitleCues(strings.TrimPrefix(text, "\ufeff"))
	// Players accept out-of-order cues and show them by start time. A stable
	// sort keeps the file order for cues that start together.
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].start < cues[j].start })

	var out strings.Builder
	var line strings.Builder
	lineRunes := 0
	speaker := ""
	flush := func() {
		if line.Len() == 0 {
			return
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line.String())
		line.Reset()
		lineRunes = 0
	}
	for _, cue := range cues {
		if cue.speaker != speaker {
			flush()
			speaker = cue.speaker
		}
		if line.Len() == 0 {
			if speaker != "" {
				line.WriteString(speaker)
				line.WriteString(": ")
				lineRunes = utf8.RuneCountInString(speaker) + 2
			}
		} else {
			line.WriteByte(' ')
			lineRunes++
		}
		line.WriteString(cue.text)
		lineRunes += utf8.RuneCountInString(cue.text)
		if endsSentence(cue.text) || lineRunes >= subtitleLineRunes {
			flush()
		}
	}
	flush()
	return out.String()
}

// parseSubtitleCues splits the document into blank-line separated blocks and
// keeps the cues. A block is a cue when one of its lines holds "-->"; the
// lines before it are the cue number or identifier and the lines after it are
// the payload. Blocks without a timing line (the WEBVTT header, NOTE, STYLE
// and REGION blocks, stray text) carry nothing that is said and are skipped.
func parseSubtitleCues(text string) []subtitleCue {
	var cues []subtitleCue
	var last int64
	for _, block := range strings.Split(text, "\n\n") {
		lines := strings.Split(strings.Trim(block, "\n"), "\n")
		timing := -1
		for i, l := range lines {
			if strings.Contains(l, "-->") {
				timing = i
				break
			}
		}
		if timing < 0 || isWebVTTMetadataBlock(lines[0]) {
			continue
		}
		start, ok := parseSubtitleTimestamp(strings.TrimSpace(strings.SplitN(lines[timing], "-->", 2)[0]))
		if !ok {
			start = last
		}
		last = start
		for _, seg := range cuePayloadSegments(lines[timing+1:]) {
			seg.start = start
			cues = append(cues, seg)
		}
	}
	return cues
}

// isWebVTTMetadataBlock reports whether a block's first line opens a WebVTT
// header or metadata block. NOTE blocks may contain "-->" in their comment
// text, so they are rejected by name rather than by the missing timing line.
func isWebVTTMetadataBlock(first string) bool {
	for _, kw := range []string{"WEBVTT", "NOTE", "STYLE", "REGION"} {
		if first == kw || strings.HasPrefix(first, kw+" ") || strings.HasPrefix(first, kw+"\t") {
			return true
		}
	}
	return false
}

// cuePayloadSegments cleans a cue's payload lines and splits it where a WebVTT
// voice span names a new speaker. Lines without a voice span continue the
// segment before them.
func cuePayloadSegments(lines []string) []subtitleCue {
	var segs []subtitleCue
	speaker := ""
	add := func(raw string) {
		t := cleanCueText(raw)
		if t == "" {
			return
		}
		if len(segs) > 0 && segs[len(segs)-1].speaker == speaker {
			segs[len(segs)-1].text += " " + t
			return
		}
		segs = append(segs, subtitleCue{speaker: speaker, text: t})
	}
	for _, l := range lines {
		// A voice span lasts until the next one, so a line without one, or a
		// voice-only line such as "<v Alice>", keeps or sets the speaker for
		// the text after it. Each span in a line gets its own speaker.
		prev := 0
		for _, m := range subtitleVoiceTag.FindAllStringSubmatchIndex(l, -1) {
			add(l[prev:m[0]])
			speaker = strings.TrimSpace(html.UnescapeString(l[m[2]:m[3]]))
			prev = m[1]
		}
		add(l[prev:])
	}
	return segs
}

// cleanCueText removes markup from one payload line and collapses whitespace.
func cleanCueText(l string) string {
	l = subtitleASSOverride.ReplaceAllString(l, "")
	l = subtitleTag.ReplaceAllString(l, "")
	l = html.UnescapeString(l)
	// &lrm; and &rlm; decode to invisible direction marks; drop them so they
	// don't end up inside words.
	l = strings.NewReplacer("\u200e", "", "\u200f", "").Replace(l)
	return strings.Join(strings.Fields(l), " ")
}

// parseSubtitleTimestamp parses [hh:]mm:ss,mmm or [hh:]mm:ss.mmm into
// milliseconds.
func parseSubtitleTimestamp(s string) (int64, bool) {
	// WebVTT cue settings follow the end time, not the start, but a few
	// writers put a space-separated field after the start too.
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		s = s[:i]
	}
	m := subtitleTimestamp.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	var h int64
	if m[1] != "" {
		h, _ = strconv.ParseInt(m[1], 10, 64)
	}
	mi, _ := strconv.ParseInt(m[2], 10, 64)
	sec, _ := strconv.ParseInt(m[3], 10, 64)
	ms, _ := strconv.ParseInt((m[4] + "00")[:3], 10, 64)
	return ((h*60+mi)*60+sec)*1000 + ms, true
}

// endsSentence reports whether cue text ends a sentence, so the transcript can
// start a new line there.
func endsSentence(t string) bool {
	t = strings.TrimRight(t, `"')]”’»`)
	r, _ := utf8.DecodeLastRuneInString(t)
	switch r {
	case '.', '!', '?', '…', '。', '！', '？':
		return true
	}
	return false
}
