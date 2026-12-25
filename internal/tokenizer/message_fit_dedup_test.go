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

package tokenizer

import "testing"

// Message set that overflows budget and keeps many system messages, so the
// trimSystems path (the target of the count-reuse change) is exercised.
func fitOverflowMessages() []Message {
	msgs := make([]Message, 0, 25)
	for i := 0; i < 20; i++ {
		msgs = append(msgs, Message{Role: "system", Content: "You are a careful assistant. Follow the rules precisely and cite sources when needed. " + string(rune('a'+i%26))})
	}
	msgs = append(msgs, Message{Role: "user", Content: "Summarize the following document with detailed bullet points and references."})
	return msgs
}

func BenchmarkFitOverflowTrimSystems(b *testing.B) {
	msgs := fitOverflowMessages()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _, _ = Fit(msgs, 200)
	}
}
