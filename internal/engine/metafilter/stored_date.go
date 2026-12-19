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

package metafilter

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A date field indexes an instant, not a day: a bare 2026-04-23 and a stored
// 2026-04-23T00:00:00 are the same point, so a range pinned to midnight
// selects both, while the in-memory filter this push-down stands in for
// compares a day only against a stored day and keeps only the first. No query
// can tell them apart - the stored value's own shape is in `_source` and
// nowhere else - so the range selects candidates and the stored value decides.
//
// The correction is to one branch's verdict, not to the filter: Elasticsearch
// names every branch and reports which ones matched each hit, so a candidate
// another branch admitted is never dropped, and the logic that combines the
// branches stays in one place - the index.

// storedDateCheck is what a candidate's stored value must be for the branch
// that selected it to really match: one of the values the condition named,
// compared as text.
type storedDateCheck struct {
	fieldPath string
	values    []string
	// fold compares ignoring case, the way the in-memory filter's "=" does
	// once its operand is not a bare day. Its membership test is exact, so
	// "in" leaves this false.
	fold bool
}

// satisfiedBy reads the stored value and compares it the way the in-memory
// filter does: text against text, and a document whose field holds a list
// counts under each of that list's own members - GetFlattedMetaByKBs records
// one map key per member - so one member is enough.
//
// Only "=" and "in" install a check. A negated operator on a date field is
// declined before a clause is built, because it cannot exclude a day without
// excluding that day's midnight, so "satisfied" here always means that one
// member matches. A negation that ever installed one would have to invert the
// rule - no member may match - and compare case-insensitively, the way the
// in-memory filter's own negations do.
func (c storedDateCheck) satisfiedBy(source map[string]interface{}) bool {
	stored, ok := nestedValue(source, c.fieldPath)
	if !ok {
		return false
	}
	for _, text := range comparableTexts(stored) {
		for _, named := range c.values {
			if text == named || (c.fold && strings.EqualFold(text, named)) {
				return true
			}
		}
	}
	return false
}

// comparableTexts is the set of texts a value is compared as, on either side
// of the comparison, spelled the way GetFlattedMetaByKBs spells them when it
// builds the in-memory filter's keys: a list contributes each of its own
// members, an empty string contributes nothing, and a shape that flattener
// drops - an object, a list inside a list, a boolean, a null - contributes
// nothing here either. A document it drops matches nothing in memory, so
// dropping it here is the same answer and not a guess.
func comparableTexts(value interface{}) []string {
	if list, ok := value.([]interface{}); ok {
		texts := make([]string, 0, len(list))
		for _, item := range list {
			// Not comparableTexts: the in-memory filter reads a list's own
			// members and stops, so a list inside a list is a shape it
			// ignores, and it stays ignored here.
			if text, ok := scalarText(item); ok {
				texts = append(texts, text)
			}
		}
		return texts
	}
	if text, ok := scalarText(value); ok {
		return []string{text}
	}
	return nil
}

// scalarText is how the in-memory filter spells one value it can compare.
func scalarText(value interface{}) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, v != ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case int:
		return strconv.Itoa(v), true
	}
	return "", false
}

// pointRangeDay reports the day a clause will pin to an instant as a range.
// equalClause and termsStringOrNumeric ask the same question, so the clause
// and its check cannot drift apart.
func pointRangeDay(value interface{}, kind FieldKind) (string, bool) {
	s, ok := value.(string)
	return s, ok && kind == FieldKindDate && isCalendarDay(s)
}

// instantCompared reports whether a clause compares this operand as an instant
// on a field that holds instants - as a pinned range for a bare day, as a term
// on the field for a timestamp. That is the case a stored value has to be read
// back for: the index holds a stored day and that day's midnight as the same
// point, and the in-memory filter does not.
func instantCompared(value interface{}, kind FieldKind) bool {
	s, ok := value.(string)
	return ok && kind == FieldKindDate && parsesAsInstant(s)
}

// instantLayouts are the shapes dateTimeRegex admits, in the order a value is
// tried against them.
var instantLayouts = []string{
	"2006-01-02",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	time.RFC3339,
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999",
}

// parsesAsInstant reports whether the engine will read this operand as a point
// in time. A value that only looks like one - 2026-02-30, say - is not one: a
// clause that sent it to a date field is rejected with a 400, and the engine
// answers that by abandoning the push-down for the whole filter.
func parsesAsInstant(text string) bool {
	if !dateTimeRegex.MatchString(text) {
		return false
	}
	for _, layout := range instantLayouts {
		if _, err := time.Parse(layout, text); err == nil {
			return true
		}
	}
	return false
}

// errUnnamedHit declines a push-down whose hits do not say which branch
// admitted them. Reading that silence as "no branch did" would drop documents
// the filter selected, so the whole result is handed back to the in-memory
// filter instead.
var errUnnamedHit = errors.New("metafilter: a hit came back with no matched branch")

// errUnusableResponse declines a push-down whose response shape cannot be
// read. ExtractDocIDs answers nil for the same reason, and a verified result
// has even less to go on.
var errUnusableResponse = errors.New("metafilter: the search response shape was unusable")

// branchName is the name a branch is known by in the query and in the hits.
func branchName(index int) string {
	return fmt.Sprintf("c%d", index)
}

// needsStoredDates reports whether any branch's verdict has to be checked
// against a stored value. Nothing else in the query changes when it is false.
func (p *MetaFilterPushdownPlan) needsStoredDates() bool {
	for _, t := range p.translated {
		if t.storedDate != nil {
			return true
		}
	}
	return false
}

// SourceFields are the document fields the search has to return: the id the
// caller needs, plus every field whose stored value decides a branch.
func (p *MetaFilterPushdownPlan) SourceFields() []string {
	fields := []string{"id"}
	seen := make(map[string]bool)
	for _, t := range p.translated {
		if t.storedDate == nil || seen[t.storedDate.fieldPath] {
			continue
		}
		seen[t.storedDate.fieldPath] = true
		fields = append(fields, t.storedDate.fieldPath)
	}
	return fields
}

// VerifiedDocIDs reads the hits and drops the candidates whose only matching
// branches are date ranges their stored value does not really satisfy. With
// nothing to check it is ExtractDocIDs, and the query it read was the same one
// as before.
//
// A result it judged is never nil, not even when nothing survives: the query
// ran and every hit was weighed, which is as definitive as a search that
// matched nothing. nil comes back only with an error, which means the hits
// could not be judged at all and the caller declines the push-down rather than
// return a pruned result it cannot vouch for.
func (p *MetaFilterPushdownPlan) VerifiedDocIDs(response map[string]interface{}) ([]string, error) {
	if !p.needsStoredDates() {
		docIDs := ExtractDocIDs(response)
		if docIDs == nil {
			return nil, errUnusableResponse
		}
		return docIDs, nil
	}

	hits, _, usable := searchHits(response)
	if !usable {
		return nil, errUnusableResponse
	}
	docIDs := make([]string, 0, len(hits))
	for _, hit := range hits {
		docID := docIDOfHit(hit)
		if docID == "" {
			continue
		}
		matched := matchedBranches(hit)
		if len(matched) == 0 {
			return nil, errUnnamedHit
		}
		source, _ := hit["_source"].(map[string]interface{})

		// A branch really matched when the index says it did and, for a date
		// range pinned to an instant, the stored value is one of the values
		// the condition names. Under "and" every branch has to; under "or"
		// one is enough, which is what keeps a candidate another branch
		// admitted.
		keep := p.Logic == "and"
		for _, t := range p.translated {
			if t.name == "" {
				continue
			}
			satisfied := matched[t.name] && (t.storedDate == nil || t.storedDate.satisfiedBy(source))
			if p.Logic == "and" && !satisfied {
				keep = false
				break
			}
			if p.Logic != "and" && satisfied {
				keep = true
			}
		}
		if keep {
			docIDs = append(docIDs, docID)
		}
	}
	return docIDs, nil
}

// matchedBranches is the set of branches the index says admitted this hit.
func matchedBranches(hit map[string]interface{}) map[string]bool {
	raw, ok := hit["matched_queries"].([]interface{})
	if !ok {
		return nil
	}
	matched := make(map[string]bool, len(raw))
	for _, name := range raw {
		if text, ok := name.(string); ok {
			matched[text] = true
		}
	}
	return matched
}

// nestedValue reads a dotted path out of a `_source` document.
func nestedValue(source map[string]interface{}, path string) (interface{}, bool) {
	node := source
	parts := strings.Split(path, ".")
	for i, part := range parts {
		if node == nil {
			return nil, false
		}
		value, ok := node[part]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return value, true
		}
		node, _ = value.(map[string]interface{})
	}
	return nil, false
}

// everyMemberIsAnInstant reports whether a query can stand for every member of
// a membership on a field that holds instants. A member it cannot - a word, a
// number, a day that does not exist - names no document in the index, because
// the index refused that value when the document was written, while the filter
// this stands in for reads the stored metadata and can still name one by it.
func everyMemberIsAnInstant(value interface{}, kind FieldKind) bool {
	members := namedMembers(value)
	if len(members) == 0 {
		return false
	}
	for _, member := range members {
		if !instantCompared(member, kind) {
			return false
		}
	}
	return true
}

// scalarMember reports whether a membership member is a value the stored
// metadata can hold. It is the shape the metadata condition validator demands
// and the shape the in-memory filter can render; anything else - a list, an
// object - reads as the empty string there, which no stored value is.
func scalarMember(value interface{}) bool {
	switch value.(type) {
	case string, bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return true
	}
	return false
}
