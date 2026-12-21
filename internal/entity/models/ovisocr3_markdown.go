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

package models

import (
	"fmt"
	"strings"
)

// The upstream document parsing prompt from ATH-MaaS/OvisOCR3.
const ovisOCR3PagePrompt = "Extract all readable content from the image in natural human reading order and output the result as a single Markdown document. For charts or images, represent them using an HTML image tag: <img src=\"images/bbox_{left}_{top}_{right}_{bottom}.jpg\" />, where left, top, right, bottom are bounding box coordinates scaled to [0, 1000). Format formulas as LaTeX. Format tables as HTML: <table>...</table>. Transcribe all other text as standard Markdown. Preserve the original text without translation or paraphrasing."

// ovisOCR3Markdown applies the upstream document_markdown post-processing:
// trim, drop image-region reference blocks, and remove a repeated tail.
func ovisOCR3Markdown(text string) string {
	text = strings.TrimSpace(text)
	blocks := strings.Split(text, "\n\n")
	kept := blocks[:0]
	for _, block := range blocks {
		if strings.HasPrefix(strings.TrimSpace(block), `<img src="images/bbox_`) {
			continue
		}
		kept = append(kept, block)
	}
	return ovisOCR3CleanTruncatedRepeats(strings.Join(kept, "\n\n"))
}

func ovisOCR3CleanTruncatedRepeats(text string) string {
	const (
		minTextLen     = 8000
		maxPeriod      = 200
		minPeriod      = 1
		minRepeatChars = 100
		minRepeatTimes = 5
	)
	runes := []rune(text)
	n := len(runes)
	if n < minTextLen {
		return text
	}
	periodLimit := min(maxPeriod, n-1)
	for unitLen := minPeriod; unitLen <= periodLimit; unitLen++ {
		if runes[n-1] != runes[n-1-unitLen] {
			continue
		}
		matchLen := 1
		idx := n - 2
		for idx >= unitLen && runes[idx] == runes[idx-unitLen] {
			matchLen++
			idx--
		}
		totalLen := matchLen + unitLen
		repeatTimes := totalLen / unitLen
		tailLen := totalLen % unitLen
		if repeatTimes >= minRepeatTimes && totalLen >= minRepeatChars {
			out := make([]rune, 0, n-totalLen+unitLen+tailLen)
			out = append(out, runes[:n-totalLen+unitLen]...)
			out = append(out, runes[n-tailLen:]...)
			return string(out)
		}
	}
	return text
}

func ovisOCR3PageError(format string, args ...any) error {
	return fmt.Errorf("OvisOCR3 "+format, args...)
}
