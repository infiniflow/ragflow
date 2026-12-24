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

package utility

import "testing"

func TestStripMarkdownImages(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"plain image", "![a](https://example.invalid/a.png)", ""},
		{"parenthesized filename", "![a](http://x/img_(1).png)", ""},
		{"multiple parentheses", "![a](http://x/(folder)/img_(1).png)", ""},
		{"surrounding text", "before ![a](http://x/img_(1).png) after", "before  after"},
		{"multiple images", "![a](a(1).png) ![b](b(2).png)", " "},
		{"html image", `<div><img src="a(1).png"></div>`, ""},
		{"quoted image alt", `before <img alt="x > y" src="plot.png"> after`, "before  after"},
		{"quoted wrapper and image", `<div title = 'x > y'><img alt='a > b' src="plot.png"></div>`, ""},
		{"unquoted apostrophe", `<img src=don't.png>Here's text <br>`, "Here's text <br>"},
		{"slash before attributes", `<div/class=figure><img/src=x></div>`, ""},
		{"unquoted less-than", `<img src=x<y> Keep`, " Keep"},
		{"less-than in wrapper", `<div class=x<y><img src=x></div>`, ""},
		{"regular link", "[a](http://x/img_(1).png)", "[a](http://x/img_(1).png)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripMarkdownImages(tc.text); got != tc.want {
				t.Fatalf("got=%q want=%q", got, tc.want)
			}
		})
	}
}
