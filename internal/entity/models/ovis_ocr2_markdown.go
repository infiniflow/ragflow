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

import "strings"

const ovisOCR2VisualRegionPrefix = `<img src="images/bbox_`

// ovisOCR2Markdown applies the model card's default post-processing: visual
// region image tags are dropped and degenerate truncated repeats are trimmed.
func ovisOCR2Markdown(text string) string {
	text = strings.TrimSpace(text)
	blocks := strings.Split(text, "\n\n")
	kept := blocks[:0]
	for _, block := range blocks {
		if strings.HasPrefix(strings.TrimSpace(block), ovisOCR2VisualRegionPrefix) {
			continue
		}
		kept = append(kept, block)
	}
	return ovisOCR2CleanTruncatedRepeats(strings.Join(kept, "\n\n"))
}

func ovisOCR2CleanTruncatedRepeats(text string) string {
	const (
		minTextLen     = 8000
		minPeriod      = 1
		minRepeatChars = 100
		minRepeatTimes = 5
	)
	n := len(text)
	if n < minTextLen {
		return text
	}
	maxPeriod := min(200, n-1)
	for unitLen := minPeriod; unitLen <= maxPeriod; unitLen++ {
		if text[n-1] != text[n-1-unitLen] {
			continue
		}
		matchLen := 1
		idx := n - 2
		for idx >= unitLen && text[idx] == text[idx-unitLen] {
			matchLen++
			idx--
		}
		totalLen := matchLen + unitLen
		repeatTimes := totalLen / unitLen
		tailLen := totalLen % unitLen
		if repeatTimes >= minRepeatTimes && totalLen >= minRepeatChars {
			return text[:n-totalLen+unitLen] + text[n-tailLen:]
		}
	}
	return text
}
