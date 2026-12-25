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

package service

import (
	"context"
	"fmt"
	"ragflow/internal/service/datasetartifact"
	"sort"
	"strings"

	"ragflow/internal/dao"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// OntologyModelRef names the model a declared structure was read from, so a
// result can always say which version of the model produced it. A question
// asked either side of a publish may legitimately get different answers, and
// nothing else can explain that.
type OntologyModelRef struct {
	ID            string
	Name          string
	Version       int
	PublishStatus string
}

// OntologyAssertionKindFilter pins retrieval to compiled assertions.
//
// It is a filter in its own right because the knowledge layer's default
// request carries no type constraint: asking the knowledge scope what it says
// about a question is a complete request, and the row-kind pin is what keeps
// navigation clusters, wiki pages and build markers out of the answer.
//
// type_kwd is the canonical row-kind column. The ontology branch has no
// historical rows to stay compatible with, so the legacy knowledge_graph_kwd
// alias is deliberately not used here.
func OntologyAssertionKindFilter() map[string]interface{} {
	return map[string]interface{}{"type_kwd": []string{"entity", "relation"}}
}

// OntologyAssertionScopeFilter pins assertion searches to the dataset-level
// folded rows.
//
// A compiled document produces both doc-level rows (provenance, document graph)
// and one dataset-level folded row per entity/relation. Searching without the
// scope pin returns both and counts one assertion twice; the dataset row is the
// canonical instance and the one the UI/review/action paths also read.
func OntologyAssertionScopeFilter() map[string]interface{} {
	return map[string]interface{}{"scope_kwd": []string{"dataset"}}
}

// OntologyAssertionExclusionFilter removes rows that must never be returned as
// answerable assertions: rejected review verdicts and action entities (actions
// are listed/executed by the action layer, not cited as knowledge assertions).
//
// The exclusions are a list so every engine negates each clause independently;
// a single map with two fields would be read as "exclude rows satisfying both"
// and would let one of the two kinds through.
func OntologyAssertionExclusionFilter() map[string]interface{} {
	return map[string]interface{}{
		"must_not": []interface{}{
			map[string]interface{}{"review_status_kwd": []string{"rejected"}},
			map[string]interface{}{"entity_type_kwd": []string{"action"}},
		},
	}
}

// OntologyAssertionBaseFilter combines the conditions every assertion lookup
// carries: row kind, model scope, compiled version, canonical dataset scope and
// the hard exclusions. Callers may add structure narrowing on top.
func OntologyAssertionBaseFilter(templateID string, version int) map[string]interface{} {
	base := mergeOntologyFilters(OntologyAssertionKindFilter(), OntologyScopeFilter(templateID))
	base = mergeOntologyFilters(base, OntologyVersionFilter(version))
	base = mergeOntologyFilters(base, OntologyAssertionScopeFilter())
	base = mergeOntologyFilters(base, OntologyAssertionExclusionFilter())
	return base
}

// OntologyScopeFilter pins a knowledge-layer search to the rows one model
// produced.
//
// The knowledge scope is a set of datasets, not a set of models, and one dataset
// may hold rows from more than one published model: a document compiled under
// model A keeps A's rows until it is recompiled, and a document compiled under B
// sits beside them. Nothing in the row-kind pin tells those apart, so a class
// name becomes ambiguous — `Person` declared by the organization model would
// narrow a search performed against the contract model that never declared it,
// and the digest would report those rows as the contract model's assertions. That
// is not a ranking error: it is a false attribution, and the citation contract
// ("the quotation is what this model states") rests on attribution.
//
// An empty model id yields no condition, which is the case of a caller that never
// bound a model: pinning to "" would match nothing and turn a working search into
// an empty one.
func OntologyScopeFilter(templateID string) map[string]interface{} {
	id := strings.TrimSpace(templateID)
	if id == "" {
		return nil
	}
	return map[string]interface{}{"compilation_template_ids": []string{id}}
}

// OntologyVersionFilter pins a knowledge-layer search to the rows one published
// model version compiled.
//
// The scope pin alone is not enough: after v2 is published, documents that were
// not recompiled keep their v1 rows, and a receipt that names v2 while citing
// v1 assertions would attribute an old declaration's statements to the new one.
// The compiled rows carry the version they were written under, so the search
// asks for exactly that version. A zero version means no version was resolved
// (an unreadable or unpublished model), which yields no condition: the rows are
// then graded schema-free and cannot be attributed to a model version anyway.
func OntologyVersionFilter(version int) map[string]interface{} {
	if version <= 0 {
		return nil
	}
	return map[string]interface{}{"compilation_template_version_int": version}
}

// OntologyStructureConstraints is the structural narrowing a caller asks of a
// retrieval: which classes the compiled entities must be typed with, which
// object properties the assertions must use, and which endpoint classes those
// assertions may join.
//
// Every field is explicit input on purpose. A structure filter derived from the
// question's prose would narrow retrieval to whatever the reader happened to
// say, and the project's convention forbids parsing structure out of natural
// language: the caller (a UI, a tool with typed arguments, an API client) states
// the structure, and the service only applies it.
type OntologyStructureConstraints struct {
	EntityTypes []string
	Properties  []string
	FromTypes   []string
	ToTypes     []string
}

// IsZero reports whether nothing was asked for, which is the case that must
// leave retrieval exactly as it was.
func (c OntologyStructureConstraints) IsZero() bool {
	return len(c.EntityTypes) == 0 &&
		len(c.Properties) == 0 &&
		len(c.FromTypes) == 0 &&
		len(c.ToTypes) == 0
}

// loadOntologyTemplate reads one ontology model's declared structure together
// with the identity of the version it was read from.
//
// The config a published model is read through is the IMMUTABLE SNAPSHOT, never
// the working config, exactly as compilation reads it: the rows being searched
// were produced under the snapshot, so narrowing by a draft edited since would
// filter on classes the rows do not carry and the mismatch would surface only
// as a silently emptier result set. A model that has never been published has
// no snapshot, and its working config is the only structure there is.
//
// A missing model, a foreign tenant's model, a kind that is not an ontology and
// an unreadable snapshot are all errors rather than nils: the caller asked for
// a structure, and the caller has to say that it could not be had instead of
// quietly searching without it.
func loadOntologyTemplate(ctx context.Context, tenantID, templateID string, version int) (datasetartifact.DeclaredOntology, OntologyModelRef, error) {
	var declared datasetartifact.DeclaredOntology
	ref := OntologyModelRef{}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(templateID) == "" {
		return declared, ref, fmt.Errorf("ontology model %q could not be read: a tenant and a model id are both required", strings.TrimSpace(templateID))
	}
	tpl, err := dao.NewCompilationTemplateDAO().GetTemplate(ctx, dao.DB, tenantID, templateID)
	if err != nil || tpl == nil {
		return declared, ref, fmt.Errorf("ontology model %q not found", strings.TrimSpace(templateID))
	}
	if !kccommon.IsOntologyKind(tpl.Kind) {
		return declared, ref, fmt.Errorf("template %q is not an ontology model (kind %q)", strings.TrimSpace(templateID), tpl.Kind)
	}
	ref = OntologyModelRef{
		ID:            tpl.ID,
		Name:          tpl.Name,
		Version:       tpl.Version,
		PublishStatus: tpl.PublishStatus,
	}
	cfg := map[string]interface{}(tpl.Config)
	effective := tpl.Version
	if version > 0 {
		effective = version
	}
	if effective > 0 {
		snapshot, snapErr := dao.NewCompilationTemplateVersionDAO().GetByVersion(ctx, dao.DB, tenantID, templateID, effective)
		if snapErr != nil || snapshot == nil {
			return declared, ref, fmt.Errorf("ontology model %q version %d could not be read; the rows compiled under it cannot be narrowed reliably", strings.TrimSpace(templateID), effective)
		}
		if !kccommon.IsOntologyKind(snapshot.Kind) {
			return declared, ref, fmt.Errorf("ontology model %q version %d is not an ontology model (kind %q)", strings.TrimSpace(templateID), effective, snapshot.Kind)
		}
		cfg = map[string]interface{}(snapshot.Config)
		ref.Version = effective
		if strings.TrimSpace(snapshot.Name) != "" {
			ref.Name = snapshot.Name
		}
	}
	return datasetartifact.ParseDeclaredOntology(cfg), ref, nil
}

// declaredChildren inverts the declared parent links into a child list per
// class, in declaration order so the expansion is reproducible run to run.
func declaredChildren(declared datasetartifact.DeclaredOntology) map[string][]string {
	children := make(map[string][]string, len(declared.Classes))
	for _, name := range declared.ClassOrder {
		for _, parent := range declared.Classes[name].Parents {
			parent = strings.TrimSpace(parent)
			if parent == "" {
				continue
			}
			if !containsStringValue(children[parent], name) {
				children[parent] = append(children[parent], name)
			}
		}
	}
	return children
}

func containsStringValue(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// expandDeclaredClasses returns each requested class together with every
// declared descendant of it.
//
// This IS the ontology guiding retrieval: a reader who asks for `agent` means
// the instances typed `person` and `organization` too, and without the
// expansion the filter would return nothing at all for the abstract class —
// exactly the case that made the declared hierarchy worth writing down. A class
// the template does not declare is kept verbatim rather than dropped: the caller
// named it, and a filter for a name that matches nothing is more honest than
// silently searching for something else.
func expandDeclaredClasses(classes []string, children map[string][]string) []string {
	out := make([]string, 0, len(classes))
	seen := make(map[string]bool, len(classes))
	var walk func(string)
	walk = func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
		for _, child := range children[name] {
			walk(child)
		}
	}
	for _, name := range classes {
		walk(name)
	}
	return out
}

// dedupeStrings keeps first-seen order, which is the order the caller wrote.
func dedupeStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// OntologyStructureFilter turns the constraints into the row columns the
// compiled rows already carry (applyStructureGraphColumns writes them), so the
// narrowing needs no new storage:
//
//	entity_type_kwd  the class of a compiled entity
//	prop_kwd         the object property of a compiled assertion
//	from_type_kwd    the class at the assertion's from side
//	to_type_kwd      the class at the assertion's to side
//
// The clauses are grouped per ROW KIND and OR-ed, because the columns live on
// different rows: an entity row carries entity_type_kwd and no prop_kwd, an
// assertion row carries prop_kwd/from_type_kwd/to_type_kwd and no
// entity_type_kwd. Emitted as one flat map — which the engines AND — a request
// naming both a class and a property matched nothing at all: entity rows failed
// the property clause, assertion rows failed the class clause, and the caller got
// `no_match` plus a second, unnarrowed search. Grouping keeps each kind's clauses
// in their own branch, which is what "these classes OR assertions using this
// property" was always meant to say.
//
// Each branch also pins its own row kind. A constraint on a class means compiled
// entity rows, a constraint on a property or an endpoint means compiled
// assertions — without that, `prop_kwd` would also match hypernode rows (a
// hypernode carries its leaf attribute in the same column) and the reader would
// get retrieval units that are not the thing they asked for.
func OntologyStructureFilter(declared datasetartifact.DeclaredOntology, c OntologyStructureConstraints) map[string]interface{} {
	if c.IsZero() {
		return nil
	}
	children := declaredChildren(declared)

	entity := map[string]interface{}{}
	if types := dedupeStrings(c.EntityTypes); len(types) > 0 {
		entity["entity_type_kwd"] = expandDeclaredClasses(types, children)
		entity["type_kwd"] = []string{"entity"}
	}
	assertions := map[string]interface{}{}
	if properties := dedupeStrings(c.Properties); len(properties) > 0 {
		assertions["prop_kwd"] = properties
	}
	if from := dedupeStrings(c.FromTypes); len(from) > 0 {
		assertions["from_type_kwd"] = expandDeclaredClasses(from, children)
	}
	if to := dedupeStrings(c.ToTypes); len(to) > 0 {
		assertions["to_type_kwd"] = expandDeclaredClasses(to, children)
	}
	if len(assertions) > 0 {
		assertions["type_kwd"] = []string{"relation"}
	}

	switch {
	case len(entity) > 0 && len(assertions) > 0:
		return map[string]interface{}{"or": []interface{}{entity, assertions}}
	case len(entity) > 0:
		return entity
	default:
		return assertions
	}
}

// ontologyConstraintLadder orders the relaxations tried when a constraint set
// matches nothing: the endpoint classes go first (a caller rarely means them
// exactly), then either half of a class+property request on its own, then no
// narrowing at all.
//
// The order is by decreasing information: each step drops the clause most likely
// to be an over-specification, and keeps the ones the question's own words
// justified. Dropping everything at once — the previous behaviour — turned a
// partially wrong request into a schema-free search even when the class half
// would have answered it.
func ontologyConstraintLadder(c OntologyStructureConstraints) []OntologyStructureConstraints {
	steps := make([]OntologyStructureConstraints, 0, 4)
	add := func(step OntologyStructureConstraints) {
		if step.IsZero() {
			return
		}
		for _, seen := range steps {
			if !ontologyConstraintsDiffer(seen, step) {
				return
			}
		}
		steps = append(steps, step)
	}
	add(c)
	if len(c.FromTypes) > 0 || len(c.ToTypes) > 0 {
		add(OntologyStructureConstraints{EntityTypes: c.EntityTypes, Properties: c.Properties})
	}
	if len(c.EntityTypes) > 0 && len(c.Properties) > 0 {
		// Each step is a strict subset of the one before it, including the
		// endpoint clauses already dropped above: a ladder that re-adds a clause
		// is not a relaxation, and a caller reading the degrade reason could not
		// tell which clauses were actually in force.
		add(OntologyStructureConstraints{EntityTypes: c.EntityTypes})
		add(OntologyStructureConstraints{Properties: c.Properties})
	}
	return steps
}

// ontologyConstraintsDiffer reports whether two constraint sets ask for
// different narrowing, ignoring order and repetition.
func ontologyConstraintsDiffer(a, b OntologyStructureConstraints) bool {
	return !ontologySameStringSet(a.EntityTypes, b.EntityTypes) ||
		!ontologySameStringSet(a.Properties, b.Properties) ||
		!ontologySameStringSet(a.FromTypes, b.FromTypes) ||
		!ontologySameStringSet(a.ToTypes, b.ToTypes)
}

func ontologySameStringSet(a, b []string) bool {
	left, right := dedupeStrings(a), dedupeStrings(b)
	if len(left) != len(right) {
		return false
	}
	left = append([]string(nil), left...)
	right = append([]string(nil), right...)
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
