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

// spmVocab is a SentencePiece Unigram vocabulary: a double-array trie over the
// segmentable pieces plus the per-piece score table, with the Viterbi search
// that turns text into the model's tokens.
//
// The lookup structure is a double array (datrie.go), not a per-node map trie:
// the map trie cost ~87-96 MB for the 250k piece XLM-R vocabulary, the double
// array costs ~4 MB. The Viterbi loop lives here rather than behind a cgo
// boundary because every step of it is a trie transition, so leaving the Go side
// per byte (or per chunk) would cost more than the counting itself.
//
// A vocabulary is immutable after newSPMVocab, so Count and TokenIDs are safe
// for concurrent use; the only mutable state is the pooled Viterbi scratch.

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"unicode/utf8"
)

// Sentinel "piece ids" the Viterbi backtrace uses for the two shapes that do
// not map to one vocabulary piece. Real piece ids are non-negative.
const (
	spmViterbiUnk     = int32(-1) // the <unk> piece
	spmViterbiByteRun = int32(-2) // one "<0xXX>" piece per byte of the run
)

// spmNegInf stands in for -Inf: piece scores are small negative numbers, so the
// most negative float64 is unreachable by any real path.
const spmNegInf = -math.MaxFloat64

type spmVocab struct {
	trie   *daTrie
	scores []float32

	byteByValue  [256]int32 // "<0xXX>" piece index per byte, -1 when absent
	unkScore     float32
	unkID        int32
	byteFallback bool
}

var (
	errSPMEmptyVocab = errors.New("spm: vocabulary has no segmentable pieces")
	errSPMBadID      = errors.New("spm: piece id is outside the score table")
)

// newSPMVocab builds the vocabulary from the pieces that take part in
// segmentation. keys[i] is the UTF-8 piece text, ids[i] is its index into
// scores, and byteByValue maps a raw byte to its "<0xXX>" piece index (-1 when
// the vocabulary has none); byteByValue is only read when byteFallback is set.
func newSPMVocab(keys []string, ids []int32, scores []float32, unkScore float32,
	unkID int32, byteByValue *[256]int32, byteFallback bool) (*spmVocab, error) {
	if len(keys) == 0 || len(keys) != len(ids) || len(scores) == 0 {
		return nil, errSPMEmptyVocab
	}
	for _, id := range ids {
		if id < 0 || int(id) >= len(scores) {
			return nil, fmt.Errorf("%w: %d (scores=%d)", errSPMBadID, id, len(scores))
		}
	}
	trie, err := newDATrie(keys, ids)
	if err != nil {
		return nil, err
	}
	v := &spmVocab{
		trie:         trie,
		scores:       scores,
		unkScore:     unkScore,
		unkID:        unkID,
		byteFallback: byteFallback,
	}
	for i := range v.byteByValue {
		v.byteByValue[i] = -1
	}
	if byteByValue != nil {
		v.byteByValue = *byteByValue
	}
	return v, nil
}

// ArrayBytes is the resident size of the double array, for diagnostics and tests.
func (v *spmVocab) ArrayBytes() uint64 { return v.trie.ArrayBytes() }

// ScoresBytes is the resident size of the per-piece score table.
func (v *spmVocab) ScoresBytes() uint64 {
	if v == nil {
		return 0
	}
	return uint64(len(v.scores)) * 4
}

// Count returns the number of pieces in the highest-scoring segmentation.
func (v *spmVocab) Count(text string) int {
	if v == nil || len(text) == 0 {
		return 0
	}
	n, _ := v.viterbi(text, false)
	return n
}

// TokenIDs returns the piece ids of the chosen segmentation, one entry per token.
func (v *spmVocab) TokenIDs(text string) []int32 {
	if v == nil || len(text) == 0 {
		return nil
	}
	_, ids := v.viterbi(text, true)
	return ids
}

// hasPieceAt reports whether any piece starts at byte offset i, which is what
// decides whether an unknown-token run ends there.
func (v *spmVocab) hasPieceAt(s string, i int) bool {
	units := v.trie.units
	last := uint32(len(units)) - 1
	base := units[0] >> daBaseShift
	for j := i; j < len(s); j++ {
		c := s[j]
		if c == 0 {
			return false
		}
		next := base + uint32(c)
		if next > last {
			return false
		}
		u := units[next]
		if u&daValueFlag != 0 || byte(u) != c {
			return false
		}
		base = u >> daBaseShift
		if u&daLeafFlag != 0 {
			return true
		}
	}
	return false
}

// viterbi is the Unigram search. It mirrors the reference implementation
// exactly: same float64 accumulator, same strict-greater tie handling, same
// unknown-run rules.
//
// The accumulator is float64 even though the piece scores are float32: summing a
// few hundred float32s loses enough precision to flip ties between equal-scoring
// segmentations, and the reference implementation resolves those ties the other
// way (a run of 99 "a"s is the case that exposed it).
func (v *spmVocab) viterbi(s string, wantIDs bool) (int, []int32) {
	n := len(s)
	sc := spmViterbiPool.Get().(*spmViterbiScratch)
	defer spmViterbiPool.Put(sc)

	best := resliceFloat64(&sc.best, n+1)
	count := resliceInt32(&sc.count, n+1)
	var prev, pieceAt []int32
	if wantIDs {
		prev = resliceInt32(&sc.prev, n+1)
		pieceAt = resliceInt32(&sc.pieceAt, n+1)
	}
	for i := range best {
		best[i] = spmNegInf
		count[i] = 0
	}
	best[0] = 0

	units := v.trie.units
	last := uint32(len(units)) - 1

	for i := 0; i < n; i++ {
		if best[i] == spmNegInf {
			continue
		}
		matched := false
		base := units[0] >> daBaseShift
		for j := i; j < n; j++ {
			c := s[j]
			if c == 0 {
				break
			}
			next := base + uint32(c)
			if next > last {
				break
			}
			u := units[next]
			if u&daValueFlag != 0 || byte(u) != c {
				break
			}
			base = u >> daBaseShift
			if u&daLeafFlag == 0 {
				continue
			}
			matched = true
			id := int32(units[base] & daValueMask)
			if cand := best[i] + float64(v.scores[id]); cand > best[j+1] {
				best[j+1] = cand
				count[j+1] = count[i] + 1
				if wantIDs {
					prev[j+1], pieceAt[j+1] = int32(i), id
				}
			}
		}
		if matched {
			continue
		}

		// No piece starts here: the reference tokenizer consumes the whole RUN of
		// characters that have no piece and bills it as ONE unknown token.
		runEnd := i
		for runEnd < n {
			_, size := utf8.DecodeRuneInString(s[runEnd:])
			if size <= 0 || v.hasPieceAt(s, runEnd) {
				break
			}
			runEnd += size
		}
		if runEnd == i {
			// Unreachable: the loop above always advances by at least one rune.
			return int(count[i]), nil
		}
		if v.byteFallback {
			score := float64(0)
			for k := i; k < runEnd; k++ {
				if idx := v.byteByValue[s[k]]; idx >= 0 {
					score += float64(v.scores[idx])
				} else {
					score += float64(v.unkScore)
				}
			}
			if cand := best[i] + score; cand > best[runEnd] {
				best[runEnd] = cand
				count[runEnd] = count[i] + int32(runEnd-i) // one <0xXX> per byte
				if wantIDs {
					prev[runEnd], pieceAt[runEnd] = int32(i), spmViterbiByteRun
				}
			}
			continue
		}
		if cand := best[i] + float64(v.unkScore); cand > best[runEnd] {
			best[runEnd] = cand
			count[runEnd] = count[i] + 1
			if wantIDs {
				prev[runEnd], pieceAt[runEnd] = int32(i), spmViterbiUnk
			}
		}
	}

	if best[n] == spmNegInf {
		// Should not happen (the fallback always advances), but never claim 0
		// tokens for non-empty text: an under-count is the dangerous direction.
		return n, nil
	}
	if !wantIDs {
		return int(count[n]), nil
	}

	ids := make([]int32, 0, count[n])
	for pos := n; pos > 0; {
		switch pieceAt[pos] {
		case spmViterbiUnk:
			ids = append(ids, v.unkID)
		case spmViterbiByteRun:
			// The backtrace walks the text backwards, so the run's bytes are
			// emitted last-byte-first here; the reverse below turns them back into
			// text order. Emitting them first-byte-first (as the native version
			// did) reversed every byte fallback run in the returned ids.
			for k := pos - 1; k >= int(prev[pos]); k-- {
				if idx := v.byteByValue[s[k]]; idx >= 0 {
					ids = append(ids, idx)
				} else {
					ids = append(ids, v.unkID)
				}
			}
		default:
			ids = append(ids, pieceAt[pos])
		}
		pos = int(prev[pos])
	}
	for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
		ids[i], ids[j] = ids[j], ids[i]
	}
	return len(ids), ids
}

// spmViterbiScratch is the per-call working set of the Viterbi loop. Counting
// runs per chunk on the ingest hot path, so the buffers are pooled instead of
// allocated per call; the pool hands one buffer set to each concurrent caller.
type spmViterbiScratch struct {
	best    []float64
	count   []int32
	prev    []int32
	pieceAt []int32
}

var spmViterbiPool = sync.Pool{
	New: func() any { return &spmViterbiScratch{} },
}

func resliceFloat64(buf *[]float64, n int) []float64 {
	if cap(*buf) < n {
		*buf = make([]float64, n)
	} else {
		*buf = (*buf)[:n]
	}
	return *buf
}

func resliceInt32(buf *[]int32, n int) []int32 {
	if cap(*buf) < n {
		*buf = make([]int32, n)
	} else {
		*buf = (*buf)[:n]
	}
	return *buf
}
