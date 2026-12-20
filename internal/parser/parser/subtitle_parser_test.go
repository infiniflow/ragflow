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

package parser

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func parseTextItem(t *testing.T, filename, content string) string {
	t.Helper()
	res := NewTextParser().ParseWithResult(context.Background(), filename, []byte(content))
	if len(res.JSON) != 1 {
		t.Fatalf("%s: got %d items, want 1", filename, len(res.JSON))
	}
	text, _ := res.JSON[0].ToMap()["text"].(string)
	return text
}

func TestSubtitleSRT(t *testing.T) {
	srt := "\ufeff1\r\n" +
		"00:00:01,000 --> 00:00:03,500\r\n" +
		"Welcome to the quarterly review.\r\n" +
		"\r\n" +
		"2\r\n" +
		"00:00:03,600 --> 00:00:06,000\r\n" +
		"{\\an8}Revenue grew <i>twelve</i> percent\r\n" +
		"\r\n" +
		"3\r\n" +
		"00:00:06,100 --> 00:00:08,000\r\n" +
		"compared with last year,\r\n" +
		"<font color=\"#ffff00\">mostly in Europe.</font>\r\n"
	want := "Welcome to the quarterly review.\n" +
		"Revenue grew twelve percent compared with last year, mostly in Europe."
	if got := parseTextItem(t, "review.srt", srt); got != want {
		t.Errorf("transcript:\n got %q\nwant %q", got, want)
	}
}

func TestSubtitleWebVTT(t *testing.T) {
	vtt := "WEBVTT - Team sync\n" +
		"Kind: captions\n" +
		"\n" +
		"STYLE\n" +
		"::cue { color: yellow }\n" +
		"\n" +
		"NOTE recorded 2026-12-01; the timing 00:00:00.000 --> 00:00:01.000 is a comment\n" +
		"\n" +
		"intro\n" +
		"00:01.000 --> 00:04.000 align:start position:10%\n" +
		"<v Alice>We shipped the <c.yellow>parser</c> fix</v>\n" +
		"\n" +
		"00:04.000 --> 00:06.000\n" +
		"<v Alice>on Friday.</v>\n" +
		"\n" +
		"00:00:06.500 --> 00:00:09.000\n" +
		"<v.loud Bob Smith>Great &amp; <00:00:07.000>thanks!</v>\n"
	want := "Alice: We shipped the parser fix on Friday.\n" +
		"Bob Smith: Great & thanks!"
	if got := parseTextItem(t, "sync.vtt", vtt); got != want {
		t.Errorf("transcript:\n got %q\nwant %q", got, want)
	}
}

func TestSubtitleTwoSpeakersInOneCue(t *testing.T) {
	vtt := "WEBVTT\n\n" +
		"00:01.000 --> 00:03.000\n" +
		"<v Alice>Ready?\n" +
		"<v Bob>Yes.\n"
	want := "Alice: Ready?\nBob: Yes."
	if got := parseTextItem(t, "a.vtt", vtt); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSubtitleVoiceSpans(t *testing.T) {
	cases := map[string]struct{ payload, want string }{
		"two spans on one line": {
			"<v Alice>Hello.</v> <v Bob>Goodbye.</v>\n",
			"Alice: Hello.\nBob: Goodbye.",
		},
		"voice-only opener line": {
			"<v Alice>\nHello.\n",
			"Alice: Hello.",
		},
		"text before the first span": {
			"Ahem. <v Alice>Hello.\n",
			"Ahem.\nAlice: Hello.",
		},
	}
	for name, tc := range cases {
		vtt := "WEBVTT\n\n00:01.000 --> 00:03.000\n" + tc.payload
		if got := parseTextItem(t, "a.vtt", vtt); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestSubtitleOutOfOrderCues(t *testing.T) {
	srt := "2\n00:00:05,000 --> 00:00:06,000\nSecond.\n\n" +
		"1\n00:00:01,000 --> 00:00:02,000\nFirst.\n\n" +
		"3\n00:00:05,000 --> 00:00:07,000\nThird, same start as second.\n"
	want := "First.\nSecond.\nThird, same start as second."
	if got := parseTextItem(t, "a.srt", srt); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSubtitleMalformedTimingKeepsText(t *testing.T) {
	// A start time that doesn't parse keeps the cue, in file order.
	srt := "1\n00:00:01,000 --> 00:00:02,000\nOne.\n\n" +
		"2\nbroken --> 00:00:03,000\nTwo.\n\n" +
		"3\n00:00:04,000 --> 00:00:05,000\nThree.\n"
	want := "One.\nTwo.\nThree."
	if got := parseTextItem(t, "a.srt", srt); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSubtitleBlocksWithoutTimingAreDropped(t *testing.T) {
	vtt := "WEBVTT\n\nREGION\nid:fred\n\nstray line with no timing\n\n" +
		"00:01.000 --> 00:02.000\nKept.\n\n\n\n" +
		"00:02.000 --> 00:03.000\n\n"
	if got := parseTextItem(t, "a.vtt", vtt); got != "Kept." {
		t.Errorf("got %q, want %q", got, "Kept.")
	}
}

func TestSubtitleUnpunctuatedCaptionsAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for i := 0; i < 200; i++ {
		b.WriteString("00:00:01.000 --> 00:00:02.000\nand then we talked about the plan\n\n")
	}
	got := parseTextItem(t, "auto.vtt", b.String())
	lines := strings.Split(got, "\n")
	if len(lines) < 2 {
		t.Fatalf("got one line of %d runes; want it split", utf8.RuneCountInString(got))
	}
	for i, l := range lines {
		// A line ends at the first cue that reaches the bound.
		if n := utf8.RuneCountInString(l); n > subtitleLineRunes+len("and then we talked about the plan") {
			t.Errorf("line %d has %d runes", i, n)
		}
	}
	if strings.Count(got, "plan") != 200 {
		t.Errorf("lost cue text: %d of 200 cues kept", strings.Count(got, "plan"))
	}
}

func TestSubtitleTimestamps(t *testing.T) {
	cases := map[string]int64{
		"00:00:01,000":  1000,
		"01:02:03.456":  3723456,
		"02:03.5":       123500,
		"00:00:00.000":  0,
		"100:00:00,000": 360000000,
	}
	for in, want := range cases {
		if got, ok := parseSubtitleTimestamp(in); !ok || got != want {
			t.Errorf("parseSubtitleTimestamp(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "broken", "1:2", "00:00:01"} {
		if _, ok := parseSubtitleTimestamp(in); ok {
			t.Errorf("parseSubtitleTimestamp(%q) parsed; want failure", in)
		}
	}
}

func TestTextParserKeepsNonSubtitleFilesVerbatim(t *testing.T) {
	// The same cue file named .txt stays raw text: only the extension opts in.
	content := "1\n00:00:01,000 --> 00:00:02,000\nHello.\n"
	if got := parseTextItem(t, "notes.txt", content); got != content {
		t.Errorf("got %q, want the input unchanged", got)
	}
	for _, name := range []string{"a.srt", "A.SRT", "dir/b.vtt", "c.VTT"} {
		if !isSubtitleFilename(name) {
			t.Errorf("isSubtitleFilename(%q) = false", name)
		}
	}
	for _, name := range []string{"a.txt", "srt", "a.srt.txt", "a.vtt.md"} {
		if isSubtitleFilename(name) {
			t.Errorf("isSubtitleFilename(%q) = true", name)
		}
	}
}
