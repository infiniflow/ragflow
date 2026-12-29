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

// Double-array trie: the static lookup structure behind the SentencePiece
// (Unigram) counter.
//
// Why a double array and not a map trie: the XLM-R vocabulary has 250k pieces
// that expand to ~505k trie nodes, and a per-node map costs ~190 bytes, i.e.
// ~96 MB resident for the process lifetime. A double array stores one 4-byte
// unit per slot, so the same vocabulary occupies single-digit MB - the same
// order as the darts-clone double array the C++ side used, but in Go, without a
// cgo round trip per byte.
//
// The unit encoding is a single uint32, borrowing darts-clone's trick of keeping
// the edge label, the leaf flag and the child block offset in one word:
//
//	node unit:  bit 31 clear, bits 0..7 label, bit 8 has-terminal, bits 9..30 base
//	value unit: bit 31 set,   bits 0..30 value
//
// A node is a slot; its children live at base+label and its own terminal value
// (when the leaf flag is set) at base+0. The leaf flag lives in the node's own
// unit on purpose: deducing "is terminal" from the unit at base+0 would be wrong,
// because another node may legitimately own that slot.
//
// A child slot is validated by its label, which is only sound because every node
// gets its own base (see daBuilder.allocate): two nodes that shared a base would
// reach the same slot for the same byte, so a lookup for a byte a node does not
// have would report a child it does not have. The builder tracks bases
// separately from slots for exactly this reason.
//
// The trie is immutable after build and safe for concurrent readers.

import (
	"errors"
	"math/bits"
	"sort"
	"strings"
)

const (
	daValueFlag = uint32(1) << 31 // the unit holds a terminal value
	daValueMask = daValueFlag - 1
	daLeafFlag  = uint32(1) << 8 // the node has a terminal value at base+0
	// daBaseShift places the child-block offset above the label and leaf flag.
	daBaseShift = 9
	// daMaxBase is the largest offset the remaining 22 bits can hold. The
	// XLM-R vocabulary needs ~1M slots, a quarter of it.
	daMaxBase = daValueMask >> daBaseShift
	// daBlockSlots is the span a single base can reach: children sit at
	// base+label for a byte label, so base..base+255 belongs to that node.
	daBlockSlots = 256
	daInitCap    = 1024
	// daSearchWindow bounds how far back a node looks for a hole to sit in. The
	// build is DFS over sorted keys, so the holes worth reusing are the ones the
	// recent siblings left behind; scanning from slot 1 every time costs seconds
	// on the XLM-R vocabulary and saves a few percent of slots.
	daSearchWindow = 1024
)

var (
	errDATrieEmptyKey = errors.New("double-array trie: empty key")
	errDATrieNULKey   = errors.New("double-array trie: key contains NUL, which is reserved for the terminal edge")
	errDATrieMismatch = errors.New("double-array trie: key and value counts differ")
	errDATrieTooLarge = errors.New("double-array trie: slots exceed the 22-bit offset limit")
)

// daTrie is a built double-array trie.
type daTrie struct {
	units []uint32
}

// ArrayBytes is the resident size of the double array (4 bytes per unit).
func (t *daTrie) ArrayBytes() uint64 {
	if t == nil {
		return 0
	}
	return uint64(len(t.units)) * 4
}

// Len is the number of slots, for diagnostics and tests.
func (t *daTrie) Len() int {
	if t == nil {
		return 0
	}
	return len(t.units)
}

// child returns the slot reached from node by byte c.
func (t *daTrie) child(node uint32, c byte) (uint32, bool) {
	if c == 0 {
		return 0, false
	}
	next := (t.units[node] >> daBaseShift) + uint32(c)
	if next >= uint32(len(t.units)) {
		return 0, false
	}
	u := t.units[next]
	if u&daValueFlag != 0 || byte(u) != c {
		return 0, false
	}
	return next, true
}

// value returns the terminal value of node, if node ends a key.
func (t *daTrie) value(node uint32) (int32, bool) {
	u := t.units[node]
	if u&daLeafFlag == 0 {
		return 0, false
	}
	return int32(t.units[u>>daBaseShift] & daValueMask), true
}

// newDATrie builds a double-array trie over keys, associating keys[i] with
// values[i]. Duplicate keys keep the first occurrence in input order.
//
// The build is a first-fit double-array construction directly over the keys
// sorted in place: no temporary trie or map is created, so the builder's own
// footprint is a couple of slot bitmaps plus the slot array itself.
func newDATrie(keys []string, values []int32) (*daTrie, error) {
	if len(keys) == 0 {
		return nil, errDATrieEmptyKey
	}
	if len(keys) != len(values) {
		return nil, errDATrieMismatch
	}

	order := make([]int32, len(keys))
	for i := range order {
		order[i] = int32(i)
	}
	// Go compares strings byte-wise and unsigned, which is the order the builder
	// needs; std::string's operator< would have compared signed chars. Equal keys
	// fall back to the input order so deduplication is deterministic.
	sort.Slice(order, func(a, b int) bool {
		ka, kb := keys[order[a]], keys[order[b]]
		if ka != kb {
			return ka < kb
		}
		return order[a] < order[b]
	})

	sortedKeys := make([]string, 0, len(keys))
	sortedValues := make([]int32, 0, len(keys))
	for _, idx := range order {
		key := keys[idx]
		if key == "" {
			return nil, errDATrieEmptyKey
		}
		if strings.IndexByte(key, 0) >= 0 {
			return nil, errDATrieNULKey
		}
		if n := len(sortedKeys); n > 0 && sortedKeys[n-1] == key {
			continue
		}
		sortedKeys = append(sortedKeys, key)
		sortedValues = append(sortedValues, values[idx])
	}

	b := &daBuilder{
		units: make([]uint32, daInitCap),
		used:  make([]uint64, daInitCap/64),
		bases: make([]uint64, daInitCap/64),
		end:   1,
	}
	b.markUsed(0) // the root slot is never allocated
	if err := b.fill(0, sortedKeys, sortedValues, 0); err != nil {
		return nil, err
	}
	// Copy to the exact size: the builder grows its buffers in strides and the
	// slack must not survive into the resident structure.
	units := make([]uint32, b.end)
	copy(units, b.units)
	return &daTrie{units: units}, nil
}

// daBuilder is the mutable side of the construction, discarded afterwards.
type daBuilder struct {
	units []uint32
	used  []uint64 // 1 = slot holds a unit (or is a terminal's leaf slot)
	bases []uint64 // 1 = offset already taken by some node
	end   uint32   // one past the highest slot any node can reach
}

// fill allocates the children of node. keys all share the prefix of length
// depth, which is exactly the path to node.
func (b *daBuilder) fill(node uint32, keys []string, values []int32, depth int) error {
	// Sorted keys put the one that ends here first, so the terminal test is a
	// single length comparison.
	terminal := len(keys[0]) == depth
	rest := 0
	if terminal {
		rest = 1
	}
	labels := make([]byte, 0, 8)
	for i := rest; i < len(keys); i++ {
		if label := keys[i][depth]; len(labels) == 0 || labels[len(labels)-1] != label {
			labels = append(labels, label)
		}
	}

	base, err := b.allocate(labels, terminal)
	if err != nil {
		return err
	}
	b.units[node] |= base << daBaseShift
	if terminal {
		b.units[node] |= daLeafFlag
		b.units[base] = daValueFlag | uint32(values[0])
	}
	for _, label := range labels {
		b.units[base+uint32(label)] = uint32(label)
	}

	// Each label group is contiguous in the sorted range.
	for i := rest; i < len(keys); {
		label := keys[i][depth]
		end := i + 1
		for end < len(keys) && keys[end][depth] == label {
			end++
		}
		if err := b.fill(base+uint32(label), keys[i:end], values[i:end], depth+1); err != nil {
			return err
		}
		i = end
	}
	return nil
}

// allocate reserves an offset for a node whose children carry labels (ascending,
// no zero) and, when terminal, whose value unit sits at offset 0. It returns the
// base of the block.
func (b *daBuilder) allocate(labels []byte, terminal bool) (uint32, error) {
	// Anchoring the search on one edge that must be free turns the scan over
	// candidate offsets into a scan over free slots, which is what keeps a dense
	// packing affordable.
	anchor := uint32(0)
	if len(labels) > 0 && !terminal {
		anchor = uint32(labels[0])
	}
	start := uint32(1)
	if b.end > daSearchWindow {
		start = b.end - daSearchWindow
	}
	for s := start; ; {
		free, ok := b.nextFree(s)
		if !ok {
			break
		}
		if free >= anchor {
			base := free - anchor
			if base >= 1 && b.validBase(base, labels, terminal) {
				return b.take(base, labels, terminal), nil
			}
		}
		s = free + 1
	}
	// No hole in the window fits, so the node goes at the frontier.
	base := b.end
	if base < 1 {
		base = 1
	}
	if base > daMaxBase {
		return 0, errDATrieTooLarge
	}
	return b.take(base, labels, terminal), nil
}

// validBase reports whether base is still unused and its block free.
func (b *daBuilder) validBase(base uint32, labels []byte, terminal bool) bool {
	if base > daMaxBase || b.baseUsed(base) {
		return false
	}
	if terminal && !b.slotFree(base) {
		return false
	}
	for _, label := range labels {
		if !b.slotFree(base + uint32(label)) {
			return false
		}
	}
	return true
}

func (b *daBuilder) take(base uint32, labels []byte, terminal bool) uint32 {
	b.grow(base + daBlockSlots)
	b.bases[base>>6] |= uint64(1) << (base & 63)
	if terminal {
		b.markUsed(base)
	}
	for _, label := range labels {
		b.markUsed(base + uint32(label))
	}
	if end := base + daBlockSlots; end > b.end {
		b.end = end
	}
	return base
}

func (b *daBuilder) baseUsed(base uint32) bool {
	return b.bases[base>>6]&(uint64(1)<<(base&63)) != 0
}

func (b *daBuilder) slotFree(slot uint32) bool {
	word := slot >> 6
	if word >= uint32(len(b.used)) {
		return true
	}
	return b.used[word]&(uint64(1)<<(slot&63)) == 0
}

func (b *daBuilder) markUsed(slot uint32) {
	b.grow(slot + 1)
	b.used[slot>>6] |= uint64(1) << (slot & 63)
}

// nextFree returns the first free slot at or after s and before the frontier.
func (b *daBuilder) nextFree(s uint32) (uint32, bool) {
	if s >= b.end {
		return 0, false
	}
	word := s >> 6
	free := ^b.used[word] &^ (uint64(1)<<(s&63) - 1)
	for {
		if free != 0 {
			slot := word<<6 | uint32(bits.TrailingZeros64(free))
			if slot < b.end {
				return slot, true
			}
			return 0, false
		}
		word++
		if word<<6 >= b.end {
			return 0, false
		}
		free = ^b.used[word]
	}
}

// grow makes sure slot n is addressable. Growth is additive rather than
// doubling: the array is already megabytes by the time it matters, and doubling
// it for one block would waste that much memory on a structure whose whole point
// is compactness. The slack is trimmed by newDATrie.
func (b *daBuilder) grow(n uint32) {
	if uint32(len(b.units)) >= n {
		return
	}
	size := uint32(len(b.units))
	for size < n {
		size += size/8 + daBlockSlots
	}
	size = (size + 255) &^ 255
	if size > uint32(len(b.used))*64 {
		words := size / 64
		used := make([]uint64, words)
		copy(used, b.used)
		b.used = used
		bases := make([]uint64, words)
		copy(bases, b.bases)
		b.bases = bases
	}
	units := make([]uint32, size)
	copy(units, b.units)
	b.units = units
}
