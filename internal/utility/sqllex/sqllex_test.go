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

package sqllex

import (
	"strings"
	"testing"
)

func TestTrimTerminator(t *testing.T) {
	// Each example gives the source SQL and the exact text following it. Only
	// the statement delimiter between them should disappear.
	tests := []struct {
		name      string
		dialect   Dialect
		statement string
		trailing  string
		mode      string
	}{
		{"plain", MySQL, "SELECT 1", "", ""},
		{"line and block comments", PostgreSQL, "SELECT 1", " -- ;\r\n/* more; */", ""},
		{"quoted markers", MySQL, `SELECT 'it''s; --', "a; /*"`, " -- exported;", ""},
		{"quoted identifier", MySQL, "SELECT `id;--` FROM products", " # exported;", ""},
		{"mysql subtraction", MySQL, "SELECT 5--2", " -- exported", ""},
		{"mysql escape", MySQL, `SELECT 'it\'s; #'`, " # exported", ""},
		{"postgres dollar quote", PostgreSQL, `SELECT $tag$it'; -- /*$tag$`, " -- exported", ""},
		{"postgres UTF-8 dollar quote", PostgreSQL, `SELECT $标签$query'; --$标签$`, " -- exported", ""},
		{"postgres escape", PostgreSQL, `SELECT E'it\'s; --'`, " /* outer /* inner */ end */", ""},
		{"postgres operator", PostgreSQL, "SELECT 6 # 3", " -- exported", ""},
		{"mysql no backslash escapes", MySQL, `SELECT id, 'C:\' AS path FROM products ORDER BY id`, " -- exported;", "STRICT_TRANS_TABLES,NO_BACKSLASH_ESCAPES"},
		{"mysql ansi quoted identifier", MySQL, `SELECT "path\"`, " -- exported", "ANSI_QUOTES"},
		{"postgres ordinary escape string", PostgreSQL, `SELECT 'it\'s; --'`, " -- exported", "off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.statement + tt.trailing
			for _, delimiter := range []string{"", ";"} {
				input := tt.statement + delimiter + tt.trailing
				if got := tt.dialect.TrimTerminator(input, tt.mode); got != want {
					t.Errorf("TrimTerminator(%q) = %q, want %q", input, got, want)
				}
			}
		})
	}
}

func TestMaskLiteralsAndComments_BacktickDoesNotEscapeBackslash(t *testing.T) {
	for _, dbType := range []string{"mysql", "mariadb", "oceanbase"} {
		t.Run(dbType+"/outfile_after_trailing_backslash", func(t *testing.T) {
			sql := "SELECT `col\\` INTO OUTFILE '/tmp/pwn' -- `"
			masked, execComment := MaskLiteralsAndComments(sql, dbType)
			if execComment {
				t.Fatalf("executableComment = true, want false")
			}
			if len(masked) != len(sql) {
				t.Fatalf("len(masked) = %d, want %d", len(masked), len(sql))
			}
			if !strings.Contains(masked, "INTO OUTFILE") {
				t.Fatalf("MaskLiteralsAndComments(%q, %q) = %q, expected INTO OUTFILE to remain visible", sql, dbType, masked)
			}
		})

		t.Run(dbType+"/second_statement_after_trailing_backslash", func(t *testing.T) {
			sql := "SELECT `col\\`; DROP TABLE users -- `"
			masked, _ := MaskLiteralsAndComments(sql, dbType)
			if !strings.Contains(masked, "; DROP TABLE users") {
				t.Fatalf("MaskLiteralsAndComments(%q, %q) = %q, expected second statement to remain visible", sql, dbType, masked)
			}
		})

		t.Run(dbType+"/executable_comment_after_trailing_backslash", func(t *testing.T) {
			sql := "SELECT `col\\` /*!50000 DROP TABLE users */ -- `"
			_, execComment := MaskLiteralsAndComments(sql, dbType)
			if !execComment {
				t.Fatalf("MaskLiteralsAndComments(%q, %q) executableComment = false, want true", sql, dbType)
			}
		})

		t.Run(dbType+"/doubled_backtick_still_masked", func(t *testing.T) {
			sql := "SELECT `col``; DROP` FROM t; SELECT 2"
			want := "SELECT               FROM t; SELECT 2"
			masked, execComment := MaskLiteralsAndComments(sql, dbType)
			if execComment {
				t.Fatalf("executableComment = true, want false")
			}
			if masked != want {
				t.Fatalf("MaskLiteralsAndComments(%q, %q) = %q, want %q", sql, dbType, masked, want)
			}
		})

		t.Run(dbType+"/single_quote_backslash_still_escapes", func(t *testing.T) {
			sql := `SELECT 'it\'; DROP TABLE users' AS note`
			want := "SELECT                          AS note"
			masked, _ := MaskLiteralsAndComments(sql, dbType)
			if masked != want {
				t.Fatalf("MaskLiteralsAndComments(%q, %q) = %q, want %q", sql, dbType, masked, want)
			}
		})
	}
}
