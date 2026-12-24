# Knowledge compilation storage

## Scheduling queues

`knowledge_compile_docs` stores one scheduling row per dataset, including its
lease, lifecycle state, progress, and diagnostics. Events live in two tables:

- `knowledge_compile_docs_backlog`: events waiting to be claimed.
- `knowledge_compile_docs_inflight`: events claimed by a worker.

Both tables contain `dataset_id`, `doc_id`, `queue_position`, `event_type`,
`variants`, and `task_types`. They have no `id`, primary key, or unique
constraint. Duplicate events are retained. A non-unique index on
`(dataset_id, queue_position)` supports ordered batch reads. Routing metadata
is stored as JSON arrays in `variants` and `task_types`.

Publish, claim, acknowledgment, and recovery lock the parent dataset row and
change queue rows in the same transaction. A failed merge returns its batch
to the front of the backlog so a later enable or completion for the same
document still wins on retry. Queue positions are signed and can reach zero
or become negative when prepending a batch. Cancellation and expired lease
recovery append inflight events after the existing backlog. The dataset lease
and claim token control worker ownership. NATS only wakes workers.

For an existing database, stop all services that publish or consume compilation
events, then run `bin/ragflow_server --migrate` before restarting them. The
migration copies each dataset's JSON queues into ordered rows, retains
duplicates and routing metadata, and drops `backlog_doc_ids` and
`inflight_doc_ids`. An interrupted migration can be rerun while services remain
stopped. Server startup rejects a database that still has either source column.

## Compiled products

`compile_kwd` identifies the producing knowledge compilation kind. New rows use
`graph`, `mind_map`, `page_index`, `tree`, `timeline`, or `wiki`. The existing
session kinds remain `memory_facts` and `memory_notes`.

`type_kwd` identifies the row's role:

| Compilation | Roles |
| --- | --- |
| Graph, mind map, page index | `entity`, `relation`, `kg_build_meta` |
| Tree | Existing entity/relation roles; root/summary metadata remains in `raptor_kwd` |
| Navigation from tree/page index | `nav_doc`, `nav_cluster` |
| Wiki | `wiki_page`, `wiki_section`, `wiki_entity`, `wiki_relation`, `wiki_contribution_state`, `wiki_map_active`, `wiki_map_extract` |

Wiki page categories such as `concept`, `entity`, and `topic` are stored in
`entity_type_kwd`. Inferred structure extraction types such as `list`, `set`,
and `hypergraph` guide extraction but are not persisted. Compilation products do
not write `extra`.

New writes omit `compilation_template_kind_kwd` and `page_type_kwd`.
Their engine columns remain available for reading existing data.

Navigation document leaves retain the source compilation kind. Topic clusters
retain the kind of the compilation that created them; clusters can contain
documents compiled by both tree and page index. Navigation selection uses the
row role, so these clusters remain accessible across both kinds. Navigation
rows remain hidden from ordinary retrieval with `available_int=0`.

Elasticsearch and Infinity translate compilation predicates into one query
covering both stored generations. For example, selecting the `wiki_page` role
matches either `(compile_kwd=wiki AND type_kwd=wiki_page)` or the old
`compile_kwd=wiki_page`. Compilation-kind reads prefer canonical `compile_kwd`
values on rows without the retired template-kind stamp. Stamped rows retain
their original template kind, including when their inferred type happens to
equal a canonical kind. Wiki category reads prefer `entity_type_kwd` and
otherwise read `page_type_kwd`. Tenant/dataset and document constraints remain
outside the alternative branches.

Rebuild cleanup selects navigation by role and merged structure rows by dataset
scope. It must not delete all rows sharing a compilation kind, since document
inputs and dataset outputs now use the same canonical value.
