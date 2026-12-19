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

import "regexp"

// Only a quote after '=' opens a quoted value. Its '>' is part of the value.
const imageTagEnd = `(?:[\s/](?:=\s*(?:"[^"]*"|'[^']*')|[^<>])*)?>`
const htmlImage = `<img` + imageTagEnd

var markdownImageMarkup = regexp.MustCompile(`(?is)!\[[^\]]*\]\(([^()]|\([^()]*\))*\)|<div` + imageTagEnd + `\s*` + htmlImage + `\s*</div>|` + htmlImage)

// StripMarkdownImages removes inline Markdown images and HTML image markup.
// Inline destinations may contain one level of balanced parentheses.
func StripMarkdownImages(text string) string {
	return markdownImageMarkup.ReplaceAllString(text, "")
}
