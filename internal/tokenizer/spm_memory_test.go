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

// Memory guard for the XLM-R Unigram vocabulary.
//
// The vocabulary is the largest resident structure the tokenizer owns (250k
// pieces), and the reason the lookup structure is a compact double array rather
// than a per-node map: a map trie cost ~87-96 MB before this test existed, and
// the double array costs single-digit MB. Anything that trades that back for
// convenience has to change this test with numbers, not silently.

import (
	"testing"
)

// spmArrayBudget is the ceiling for the double array itself. It measures 4 bytes
// per slot over ~1.03M slots, i.e. 3.94 MB for the 250k-piece vocabulary - the
// same range as the darts-clone array it replaced (4.13 MB). 8 MB leaves room
// for a different but still compact packing, while staying an order of magnitude
// below a map trie, which is what must not come back.
const spmArrayBudget = 8 << 20

func TestSPMVocabularyStaysCompact(t *testing.T) {
	counter, ok := CounterByID(CounterXLMRSentence)
	if !ok {
		t.Skip("xlmr-spm asset not present in this environment")
	}
	spm, ok := counter.(*sentencePieceCounter)
	if !ok {
		t.Fatalf("xlmr-spm counter has unexpected type %T", counter)
	}
	if spm.model == nil || spm.model.vocab == nil {
		t.Fatal("xlmr-spm counter loaded without a vocabulary")
	}
	arrayBytes := spm.model.vocab.ArrayBytes()
	scoresBytes := spm.model.vocab.ScoresBytes()
	t.Logf("xlmr-spm vocabulary: %d pieces, %d slots, double array %d bytes (%.1f MB, %d bytes/slot), scores %d bytes, budget %d bytes",
		len(spm.model.pieces), spm.model.vocab.trie.Len(), arrayBytes, float64(arrayBytes)/(1<<20),
		arrayBytes/uint64(spm.model.vocab.trie.Len()), scoresBytes, spmArrayBudget)
	if arrayBytes == 0 {
		t.Fatal("double array reports zero bytes")
	}
	if arrayBytes > spmArrayBudget {
		t.Fatalf("double array is %d bytes, above the %d-byte budget; a map trie costs ~90 MB and must not come back",
			arrayBytes, spmArrayBudget)
	}
}
