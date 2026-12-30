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

// The declared-TBox boundary type.
//
// The graph code reads a template's declaration through its own internal shape
// (declaredOntology and friends), whose field names read best next to the
// projection code. The retrieval layer in package service consumes the same
// declaration but lives on the other side of the datasetartifact boundary, so it
// gets this mirrored view: same data, exported names, converted once at parse
// time. Mirroring instead of exporting the internal struct keeps the graph code
// free to rename its own fields without touching the retrieval API.

package datasetartifact

// DeclaredOntology is a template's declared TBox: the classes and properties the
// compiler was told to produce, in declaration order.
type DeclaredOntology struct {
	// ClassOrder preserves the template's declaration order; Classes is keyed by
	// class name.
	ClassOrder []string
	Classes    map[string]DeclaredClass
	// PropOrder preserves the declaration order; Props is keyed by property name.
	PropOrder []string
	Props     map[string]DeclaredProperty
}

// DeclaredClass is one class of the TBox.
type DeclaredClass struct {
	Label       string
	Description string
	// Aliases are the other surface forms the template says name this class.
	Aliases []string
	// Parents is rdfs:subClassOf.
	Parents []string
}

// DeclaredProperty is one property of the TBox.
type DeclaredProperty struct {
	Label       string
	Description string
	Aliases     []string
	// Kind is "object" or "datatype" as declared; empty means it is inferred from
	// the endpoints.
	Kind     string
	Datatype string
	Domains  []string
	Ranges   []string
	// Required marks an acceptance rule: every instance of the domain class is
	// expected to carry this attribute.
	Required bool
	// Via names the class that reifies this relation, when the model declares one.
	Via string
}

// IsObject reports whether the property joins two individuals. A property with no
// declared range is not an object property: the template never said what it
// connects, and inventing an endpoint would fabricate an edge.
func (p DeclaredProperty) IsObject() bool {
	if p.Kind == "object" {
		return true
	}
	if p.Kind == "datatype" {
		return false
	}
	return len(p.Ranges) > 0
}

// IsDatatype reports whether the property's values are literals, which is what
// makes it a node attribute rather than an edge.
func (p DeclaredProperty) IsDatatype() bool {
	if p.Kind == "datatype" {
		return true
	}
	if p.Kind == "object" {
		return false
	}
	return p.Datatype != "" && len(p.Ranges) == 0
}

// AncestorChain lists the class's superclasses, nearest first, following
// rdfs:subClassOf. The internal type carries the same walk; the retrieval layer
// needs it to widen a constraint from a class to its superclasses.
func (d DeclaredOntology) AncestorChain(class string) []string {
	return d.mirror().ancestorChain(class)
}

// mirror converts the exported view back into the internal shape, which is what
// the graph helpers operate on.
func (d DeclaredOntology) mirror() declaredOntology {
	out := declaredOntology{
		classOrder: append([]string{}, d.ClassOrder...),
		classes:    make(map[string]declaredClass, len(d.Classes)),
		propOrder:  append([]string{}, d.PropOrder...),
		props:      make(map[string]declaredProperty, len(d.Props)),
	}
	for name, class := range d.Classes {
		out.classes[name] = declaredClass{
			label:       class.Label,
			description: class.Description,
			aliases:     append([]string{}, class.Aliases...),
			parents:     append([]string{}, class.Parents...),
		}
	}
	for name, property := range d.Props {
		out.props[name] = declaredProperty{
			label:       property.Label,
			description: property.Description,
			aliases:     append([]string{}, property.Aliases...),
			kind:        property.Kind,
			datatype:    property.Datatype,
			domains:     append([]string{}, property.Domains...),
			ranges:      append([]string{}, property.Ranges...),
			required:    property.Required,
			via:         property.Via,
		}
	}
	return out
}

// ParseDeclaredOntology reads the classes and properties a template declares and
// returns the exported view of them.
func ParseDeclaredOntology(cfg map[string]interface{}) DeclaredOntology {
	declared := parseDeclaredOntology(cfg)
	out := DeclaredOntology{
		ClassOrder: append([]string{}, declared.classOrder...),
		Classes:    make(map[string]DeclaredClass, len(declared.classes)),
		PropOrder:  append([]string{}, declared.propOrder...),
		Props:      make(map[string]DeclaredProperty, len(declared.props)),
	}
	for name, class := range declared.classes {
		out.Classes[name] = DeclaredClass{
			Label:       class.label,
			Description: class.description,
			Aliases:     append([]string{}, class.aliases...),
			Parents:     append([]string{}, class.parents...),
		}
	}
	for name, property := range declared.props {
		out.Props[name] = DeclaredProperty{
			Label:       property.label,
			Description: property.description,
			Aliases:     append([]string{}, property.aliases...),
			Kind:        property.kind,
			Datatype:    property.datatype,
			Domains:     append([]string{}, property.domains...),
			Ranges:      append([]string{}, property.ranges...),
			Required:    property.required,
			Via:         property.via,
		}
	}
	return out
}
