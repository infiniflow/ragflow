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

package common

// EstimateTokens is a lightweight, dependency-free token estimate used when no
// real Tokenizer is injected (≈4 chars/token, matching common LLM tokenizers'
// order of magnitude). Production wiring should inject a real Tokenizer.
func EstimateTokens(s string) int {
	n := (len(s) + 3) / 4
	if n == 0 {
		return 0
	}
	return n
}

// numTokens returns the token count of s using tok when non-nil, else EstimateTokens.
func numTokens(tok Tokenizer, s string) int {
	if tok != nil {
		return tok.NumTokens(s)
	}
	return EstimateTokens(s)
}
