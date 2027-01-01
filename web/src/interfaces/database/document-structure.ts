/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { CompilationTemplateKind as PrivateCompilationTemplateKind } from '@/ee/constants/compilation';
import { CompilationTemplateKind } from '@/constants/compilation';

export type StructureTemplateKind =
  | CompilationTemplateKind
  | (typeof PrivateCompilationTemplateKind)[keyof typeof PrivateCompilationTemplateKind]
  | 'raptor';

export interface IStructureGraphEntity {
  id?: string;
  name?: string;
  aliases?: string[];
  description?: string;
  discription?: string;
  mention_count?: number;
  source_chunk_ids?: string[];
  type?: string;
  /**
   * The ontology's datatype attributes — the instance's actual VALUES
   * (`{ birth_date: '1815-12-10', alias: ['Ada Augusta Byron'] }`). Absent for a
   * row compiled by a template that declares no datatype properties.
   */
  attributes?: Record<string, unknown>;
  /** Leaf clusters only: claims sourced to this cluster's chunks. */
  claim_count?: number;
  /** page_index fact/conclusion only: gate-verified verbatim quotes. */
  evidence?: IClaimEvidence[];
  /**
   * Row identity: `scope` and `doc_id` say which row this instance IS
   * (dataset-level folded row vs document-level row), which is what the review
   * queue addresses. The ABox panel keys rows by them.
   */
  scope?: string;
  doc_id?: string;
  /** Every document the assertions behind this row were read from. */
  document_ids?: string[];
  /** The model version that extracted it; absent for an unversioned row. */
  version?: number;
  review_status?: string;
  review_by?: string;
  review_note?: string;
  review_at?: number;
  /**
   * Set by the structure graph's keyword mode on the entities the keywords
   * actually matched. The response also carries the neighbours/ancestors that
   * make the subgraph readable, and only this flag separates a hit from that
   * context.
   */
  matched?: boolean;
}

export interface IClaimEvidence {
  quote: string;
  chunk_id: string;
  start?: number;
  end?: number;
}

export interface IClaimItem {
  name: string;
  description?: string;
  source_chunk_ids?: string[];
  type?: string;
  evidence?: IClaimEvidence[];
}

export interface IClaimsResponse {
  claims: IClaimItem[];
  total: number;
  offset: number;
  limit: number;
}

export interface IStructureGraphRelation {
  from: string;
  to: string;
  /** The property name (the ontology's object property). */
  type?: string;
  id?: string;
  /** The row's own statement, when the compiler wrote one. */
  description?: string;
  /** `entity_type_kwd` of each endpoint: the edge's declared domain → range. */
  source_type?: string;
  target_type?: string;
  /**
   * The class this relation is reified through, when the model declares one.
   *
   * A reified relation is a fact with its own attributes — who approved what, in
   * which role, over which interval — so the edge is shorthand for an instance
   * of that class. Empty for a plain binary relation.
   */
  via?: string;
  source_chunk_ids?: string[];
  document_ids?: string[];
  doc_id?: string;
  scope?: string;
  version?: number;
  review_status?: string;
  review_by?: string;
  review_note?: string;
  /** Gate-verified quotes naming both endpoints. */
  evidence?: IClaimEvidence[];
}

/**
 * One class of the ontology model graph. `type` is the class name and is a
 * value, not a fixed column, so a user-edited template vocabulary needs no
 * client change. `declared` is false when the class shows up in the data but is
 * not declared by the template (vocabulary drift).
 */
export interface IOntologyClass {
  type: string;
  /** Display string; fall back to `type` when absent. */
  label?: string;
  description?: string;
  /** rdfs:subClassOf. Empty for a root class. */
  parent?: string[];
  /**
   * The class's effective DATATYPE properties: its own plus every ancestor's.
   * They are not edges (a datatype property has no class as its range), so this
   * is what the node detail panel lists.
   */
  attributes?: IOntologyAttribute[];
  entities: number;
  declared: boolean;
}

/** One datatype property as it applies to a specific class. */
export interface IOntologyAttribute {
  type: string;
  datatype?: string;
  label?: string;
  description?: string;
  /** The ancestor class that declares it; empty when the class declares it. */
  inherited_from?: string;
  /** How many instances of this class carry a value for it. */
  assertions: number;
}

/**
 * One OBJECT property edge of the ontology model graph. A property whose domain
 * or range is a "|"-separated list is expanded server-side into one edge per
 * domain x range combination.
 *
 * Datatype properties never appear here; see `IOntologyClass.attributes`.
 */
export interface IOntologyProperty {
  type: string;
  label?: string;
  description?: string;
  source: string;
  target: string;
  relations: number;
  declared: boolean;
  /**
   * The template declares this property BY NAME, but not this source → target
   * pair. Kept apart from `declared` because the edit differs: a name the
   * template already has cannot be declared again (the writer refuses it), so
   * this pair is fixed by widening the side the template left out.
   */
  declared_name?: boolean;
}

/** rdfs:subClassOf, drawn as its own edge type so it can be toggled. */
export interface IOntologyInheritance {
  source: string;
  target: string;
}

/** One declaration-level finding, the equivalent of a pitfalls panel. */
export interface IOntologyPitfall {
  code: string;
  /**
   * The group the finding belongs to (logical / structural / naming / semantic),
   * the way the reference detector reports. Optional: a finding from an older
   * backend has none, and the panel then files it under `structural`.
   */
  category?: string;
  severity: 'error' | 'warning';
  /** The service's own sentence, kept as the tooltip next to the translated one. */
  message: string;
  subjects: string[];
}

/** One assertion the declared domain / range rejected, as the compiler recorded it. */
export interface IOntologyDroppedRelation {
  property: string;
  from?: string;
  to?: string;
  from_type?: string;
  to_type?: string;
  /** The compiler's own sentence, naming the declaration that was violated. */
  reason?: string;
  doc_id?: string;
  /**
   * Which half of the declaration the compiler blamed. The compiler writes it on
   * the row; reading it beats inferring the side by comparing endpoints, which
   * picks the domain whenever both ends are wrong.
   */
  side?: 'domain' | 'range';
}

/**
 * The compile-quality ledger: the numbers a reader checks to decide whether this
 * scope is good enough yet. Every one of them is acted on by editing the TEMPLATE
 * or re-reading the documents — never by editing a row.
 */
export interface IOntologyQuality {
  /** Property names the data carries that the template never declared. */
  undeclared_properties: number;
  /** Assertions the declared domain / range rejected (kept as their own rows). */
  dropped_relations: number;
  /** Compiled entities whose class stamp is missing, so they are off the graph. */
  untyped_entities: number;
  /** Declared classes this scope produced no instance for. */
  classes_without_instances: number;
  /** Declared object properties this scope produced no assertion for. */
  properties_without_assertions: number;
  /** Declaration findings, mirroring the pitfalls list. */
  pitfalls: number;
  dropped_samples?: IOntologyDroppedRelation[];
  /** Only a page of the rejections is included; the count above is complete. */
  samples_truncated: boolean;
}

export interface IOntologyGraph {
  classes: IOntologyClass[];
  properties: IOntologyProperty[];
  inheritance?: IOntologyInheritance[];
  pitfalls?: IOntologyPitfall[];
  total_entities: number;
  total_relations: number;
  /** The count scan hit its row cap, so the counts are lower bounds. */
  counts_truncated: boolean;
  /** Relations whose endpoints carry no class, so they are off the model graph. */
  unattributed_relations: number;
  quality?: IOntologyQuality;
}

/**
 * One page of a class's instances, the drill-down behind a class node of the
 * ontology model graph.
 */
export interface IOntologyEntityPage {
  class: string;
  total: number;
  offset: number;
  limit: number;
  entities: IStructureGraphEntity[];
}

/**
 * One page of a property edge's assertions. `source` / `target` echo the edge
 * the page was asked for (empty when every domain -> range combination was
 * requested).
 */
export interface IOntologyRelationPage {
  property: string;
  source?: string;
  target?: string;
  total: number;
  offset: number;
  limit: number;
  relations: IStructureGraphRelation[];
}

export interface IStructureGraphTemplate {
  kind: StructureTemplateKind;
  template_id: string;
  template_name: string;
  entities: IStructureGraphEntity[];
  relations: IStructureGraphRelation[];
  /** Set for kind=ontology only: the class-level model graph. */
  ontology?: IOntologyGraph;
}

export interface IStructureGraphResponse {
  templates: IStructureGraphTemplate[];
  total_entities?: number;
  returned_entities?: number;
  version?: number;
}

/**
 * One canvas of the ABox: a bounded subgraph rather than a page of rows.
 *
 * A list can say "12–30 of 240" and still let the reader reach row 240; a canvas
 * has to decide up front how much it draws. So the response carries the budget
 * it spent (`drawn`) next to the scope it was drawn from (`total`), and
 * `truncated` says the two differ — the UI has to offer the list at that point
 * instead of implying the graph is the whole ABox.
 */
export interface IOntologyGraphPage {
  /** The class the canvas was asked for; empty means the whole scope. */
  class: string;
  /** How many hops the walk spent widening to neighbouring classes. */
  hop: number;
  /** Instances of `class` in scope — the denominator, not what was drawn. */
  total: number;
  drawn: number;
  truncated: boolean;
  /** The classes drawn, in walk order: the requested one first. */
  classes: string[];
  entities: IStructureGraphEntity[];
  relations: IStructureGraphRelation[];
}
