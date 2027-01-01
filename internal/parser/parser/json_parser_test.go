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

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

func jsonTexts(res ParseResult) []string {
	texts := make([]string, 0, len(res.JSON))
	for _, item := range ItemsToMaps(res.JSON) {
		text, _ := item["text"].(string)
		texts = append(texts, text)
	}
	return texts
}

func assertJSONTexts(t *testing.T, res ParseResult, want ...string) {
	t.Helper()
	got := jsonTexts(res)
	if len(got) != len(want) {
		t.Fatalf("got %d items %q, want %q", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("item %d = %q, want %q", i, got[i], want[i])
		}
	}
}

type jsonTextCase struct {
	name, file, data string
	want             []string
}

func runJSONTextCases(t *testing.T, cases []jsonTextCase) {
	p := NewJSONParser()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertJSONTexts(t, p.ParseWithResult(context.Background(), tc.file, []byte(tc.data)), tc.want...)
		})
	}
}

func TestJSONParser_SplitsArrayAndLines(t *testing.T) {
	p := NewJSONParser()
	res := p.ParseWithResult(context.Background(), "a.json", []byte(`[{"q":"a"},{"q":"b"}]`))
	assertJSONTexts(t, res, `{"q":"a"}`, `{"q":"b"}`)

	res = p.ParseWithResult(context.Background(), "a.jsonl", []byte("{\"q\":\"a\"}\n{\"q\":\"b\"}\n"))
	assertJSONTexts(t, res, `{"q":"a"}`, `{"q":"b"}`)
}

func TestJSONParser_LongJSONLRecord(t *testing.T) {
	want := []string{
		`{"id":1}`,
		`{"text":"` + strings.Repeat("a", 10<<20) + `"}`,
		`{"id":3}`,
	}
	data := []byte(strings.Join(want, "\r\n"))
	res := NewJSONParser().ParseWithResult(t.Context(), "records.jsonl", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	got := jsonTexts(res)
	if len(got) != len(want) {
		t.Fatalf("got %d records, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("record %d differs from input", i+1)
		}
	}
}

// Each number keeps the digits it was written with, and <, > and & stay
// readable. Decoded into a float64 and re-encoded with json.Marshal, an id
// above 2^53 changed digits and "a < b" became "a \u003c b".
func TestJSONParser_KeepsValuesAsWritten(t *testing.T) {
	runJSONTextCases(t, []jsonTextCase{
		{
			name: "object",
			file: "a.json",
			data: `{"id": 12345678901234567890, "price": 1.50, "note": "a < b && c > d"}`,
			want: []string{`{"id":12345678901234567890,"price":1.50,"note":"a < b && c > d"}`},
		},
		{
			name: "array",
			file: "a.json",
			data: `[{"id": 9007199254740993}, 1e5]`,
			want: []string{`{"id":9007199254740993}`, `1e5`},
		},
		{
			name: "lines",
			file: "a.jsonl",
			data: "{\"id\": 12345678901234567890}\n{\"html\": \"<b>x</b>\"}\n",
			want: []string{`{"id":12345678901234567890}`, `{"html":"<b>x</b>"}`},
		},
	})
}

// Object members keep the order the file wrote them in. Decoded into a Go map
// and re-encoded, every object came out sorted by key: "name" after
// "dependencies" in a package.json, "answer" before "question" in a record.
func TestJSONParser_KeepsObjectKeyOrder(t *testing.T) {
	runJSONTextCases(t, []jsonTextCase{
		{
			name: "object file",
			file: "package.json",
			data: "{\n  \"name\": \"my-app\",\n  \"version\": \"1.0.0\",\n  \"contributors\": [{\"name\": \"Ann\", \"email\": \"ann@example.com\"}],\n  \"dependencies\": {\"react\": \"^19.0.0\", \"axios\": \"^1.7.0\"}\n}\n",
			want: []string{`{"name":"my-app","version":"1.0.0","contributors":[{"name":"Ann","email":"ann@example.com"}],"dependencies":{"react":"^19.0.0","axios":"^1.7.0"}}`},
		},
		{
			name: "array records",
			file: "faq.json",
			data: `[{"question": "如何安装？", "answer": "使用 Docker。"}, {"title": "Zeta", "id": 1}]`,
			want: []string{`{"question":"如何安装？","answer":"使用 Docker。"}`, `{"title":"Zeta","id":1}`},
		},
		{
			name: "lines with cut-off records",
			file: "people.jsonl",
			data: "{\"age\": 30, \"name\": \"alice\"}\n{\"id\": 1, \"name\": \"bob\", \"id\": 2}\n[1, 2\n{\"q\": \"x\", \"a\": \"y\"}\n{\"cut\": 1",
			want: []string{`{"age":30,"name":"alice"}`, `{"id":2,"name":"bob"}`, `{"q":"x","a":"y"}`},
		},
	})
}

// Files saved by Windows editors and Excel start with a UTF-8 BOM. The shape
// detection looks at the first byte, so an undecoded BOM turned the whole
// file into a single raw text item.
func TestJSONParser_UTF8BOM(t *testing.T) {
	p := NewJSONParser()
	bom := "\xef\xbb\xbf"

	res := p.ParseWithResult(context.Background(), "a.json", []byte(bom+`[{"q":"a"},{"q":"b"}]`))
	assertJSONTexts(t, res, `{"q":"a"}`, `{"q":"b"}`)

	res = p.ParseWithResult(context.Background(), "a.jsonl", []byte(bom+"{\"q\":\"a\"}\n{\"q\":\"b\"}\n"))
	assertJSONTexts(t, res, `{"q":"a"}`, `{"q":"b"}`)
}

// Non-UTF-8 files are decoded before json.Unmarshal, which would otherwise
// replace every invalid byte with U+FFFD.
func TestJSONParser_DecodesNonUTF8(t *testing.T) {
	src := `[{"q":"中文问题"}]`
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("GBK encode: %v", err)
	}
	utf16le, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("UTF-16LE encode: %v", err)
	}
	cases := []struct {
		name     string
		data     []byte
		encoding string
	}{
		{"gbk", gbk, "gb18030"},
		{"utf-16le", utf16le, "utf-16le"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := NewJSONParser().ParseWithResult(context.Background(), "a.json", tc.data)
			assertJSONTexts(t, res, `{"q":"中文问题"}`)
			if res.File["encoding"] != tc.encoding {
				t.Errorf("encoding = %v, want %q", res.File["encoding"], tc.encoding)
			}
		})
	}
}

func TestJSONParser_JSONLinesKeepOneValuePerRecord(t *testing.T) {
	for _, test := range []struct {
		name, filename, input string
		want                  []string
	}{
		{
			name:     "array followed by scalars and objects",
			filename: "records.jsonl",
			input:    "[\"first\",1]\r\ntrue\r\n42\r\n\"text\"\r\nnull\r\n{\"a\":2}",
			want:     []string{`["first",1]`, "true", "42", "text", "null", `{"a":2}`},
		},
		{
			name:     "string before objects with a malformed line",
			filename: "records.ldjson",
			input:    "\"first\"\n{\"a\":1}\ninvalid\n{\"a\":2}",
			want:     []string{"first", `{"a":1}`, `{"a":2}`},
		},
		{
			name:     "single array record",
			filename: "records.JSONL",
			input:    `["first","second"]`,
			want:     []string{`["first","second"]`},
		},
		{
			name:     "ordinary JSON array",
			filename: "records.json",
			input:    `["first","second"]`,
			want:     []string{"first", "second"},
		},
		{
			name:     "raw text fallback when every line is malformed",
			filename: "records.jsonl",
			input:    "invalid\nstill invalid",
			want:     []string{"invalid\nstill invalid"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := NewJSONParser().ParseWithResult(t.Context(), test.filename, []byte(test.input))
			assertJSONTexts(t, result, test.want...)
		})
	}
}

// Objects written one after another over several lines, as `jq '.[]'` prints
// them, are a stream of JSON values, not JSON Lines: reading them line by line
// failed on every line and left one empty item.
func TestJSONParser_PrettyPrintedStream(t *testing.T) {
	stream := "{\n  \"name\": \"alice\",\n  \"age\": 30\n}\n{\n  \"name\": \"bob\",\n  \"age\": 41\n}\n"
	for _, test := range []struct {
		name, filename, input string
		want                  []string
	}{
		{
			name:     "json file",
			filename: "people.json",
			input:    stream,
			want:     []string{`{"name":"alice","age":30}`, `{"name":"bob","age":41}`},
		},
		{
			name:     "jsonl file",
			filename: "people.jsonl",
			input:    stream,
			want:     []string{`{"name":"alice","age":30}`, `{"name":"bob","age":41}`},
		},
		{
			name:     "values of any type",
			filename: "values.json",
			input:    "{\n  \"a\": 1\n}\n[\n  1,\n  2\n]\n\"text\"\n",
			want:     []string{`{"a":1}`, `[1,2]`, "text"},
		},
		{
			name:     "jsonl file mixing compact and pretty-printed values",
			filename: "people.jsonl",
			input:    "{\"name\":\"alice\"}\n{\n  \"name\": \"bob\"\n}\n",
			want:     []string{`{"name":"alice"}`, `{"name":"bob"}`},
		},
		{
			name:     "jsonl file with a malformed line keeps the other lines",
			filename: "people.jsonl",
			input:    "{\"name\":\"alice\"}\n{\"name\":\n{\"name\":\"carol\"}\n",
			want:     []string{`{"name":"alice"}`, `{"name":"carol"}`},
		},
		{
			name:     "several values on one line",
			filename: "values.json",
			input:    `{"a":1} {"a":2}`,
			want:     []string{`{"a":1}`, `{"a":2}`},
		},
		{
			name:     "several values on one line of a jsonl file",
			filename: "values.jsonl",
			input:    "{\"a\":1} {\"a\":2}\n{\"a\":3}\n",
			want:     []string{`{"a":1}`, `{"a":2}`, `{"a":3}`},
		},
		{
			name:     "raw text when the stream is malformed",
			filename: "broken.json",
			input:    "{\n  \"a\": 1\n}\n{\n  \"b\": \n}\n",
			want:     []string{"{\n  \"a\": 1\n}\n{\n  \"b\": \n}"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := NewJSONParser().ParseWithResult(t.Context(), test.filename, []byte(test.input))
			assertJSONTexts(t, result, test.want...)
		})
	}
}

func TestJSONParser_StreamFirstValue(t *testing.T) {
	const array = "[\n  1,\n  2\n]"
	const object = `{"z": 9007199254740993, "a": 1.50}`
	const compact = `{"z":9007199254740993,"a":1.50}`
	const broken = "[1,2]\n{\"id\":"
	runJSONTextCases(t, []jsonTextCase{
		{"object first", "values.json", object + "\n" + array, []string{compact, "[1,2]"}},
		{"array first", "values.json", array + "\n" + object, []string{"[1,2]", compact}},
		{"empty array first", "values.json", "[]\n[1]", []string{"[]", "[1]"}},
		{"number first", "values.json", "1.50 9007199254740993", []string{"1.50", "9007199254740993"}},
		{"string first", "values.json", "\"text\"\r\n" + array, []string{"text", "[1,2]"}},
		{"scalars", "values.json", "null\tfalse 42", []string{"null", "false", "42"}},
		{"single string", "values.json", `"text"`, []string{`"text"`}},
		{"single empty array", "values.json", "[]", []string{""}},
		{"truncated", "values.json", broken, []string{broken}},
		{"invalid number", "values.json", "01", []string{"01"}},
		{"missing separator", "values.json", "true false42", []string{"true false42"}},
	})
}
