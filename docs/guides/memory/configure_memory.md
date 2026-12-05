---
sidebar_position: 3
slug: /configure_memory
title: Configure Memory
sidebar_label: Configure Memory
sidebar_custom_props: {
  categoryIcon: LucideMonitorCog
}
---

# Configure Memory

The configuration page is used to maintain a memory's basic information, model configuration, capacity configuration, and advanced settings. After making changes, click **Confirm** to save them, or click **Cancel** to discard unsaved content.

On the memory page, click the target memory **> Configuration** to view and update its settings.

### Basic Information

The name, avatar, and description are mainly used to distinguish memories. Fill them in according to the page prompts. The avatar image must not exceed 4 MB.

The embedding model and large language model are the basic configuration for memory extraction and retrieval. The embedding model is used to convert memory content into vectors and supports subsequent similarity retrieval. The large language model is used to analyze conversation content and extract structured memories.

Once a memory contains messages, you cannot change its embedding model, the associated embedding model instance, or its memory types. Saving a change to any of these settings is rejected. Choose these settings before writing messages; create a new memory if you need a different configuration while retaining the existing memory's messages. The large language model can still be changed, but changing it does not automatically re-extract existing messages.

![Memory basic information and model configuration](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/basic_information.jpg)

### Memory Types

**Raw** messages are always stored. On top of that a memory runs two built-in compilation pipelines, each with its own extraction shape, and each shape can be selected on its own:

- **Raw (`raw`)**: Saves the original conversation content between the user and the Agent. It is suitable for scenarios where the complete context needs to be traced, and it is also the basis for extracting other types of memory.
- **Semantic (`semantic`)**: Time-invariant knowledge — identity, role, background, stable preferences and habits, skills, certifications, relationships, constraints and definitions, including what the user states about themselves. Each row carries `valid_at` (when it became true; the conversation time for a timeless fact) and, when it applies, `invalid_at` (when it was repealed, corrected or disproven).
- **Episodic (`episodic`)**: Time-bound events and experiences — what happened, with an absolute date inside the statement. `valid_at` is when the event started and `invalid_at` when it ended (equal to `valid_at` for a point event; omitted while the event is ongoing).
- **Procedural (`procedural`)**: A repeatable way of doing something the conversation establishes: the short task label, the goal, the ordered steps, what must hold before step one, and the tools it uses.
- **Memory facts (`memory_facts`)**: The separate hindsight-style fact graph — one statement per row with `fact_type` (`world` or `assistant`), `fact_kind` (`event` or `conversation`), an occurrence window and the entities the statement names. It costs a second extraction pass and is opt-in.

`semantic`, `episodic` and `procedural` are three shapes of the same **memory notes** pipeline, so one LLM call covers whichever of them the memory selects; `memory_notes` as a `memory_type` value is the shorthand for all three. The selection decides what the compiler is asked to produce — a memory that picked only `semantic` never gets procedure rows. Rows are stored under the shape they were extracted as, so `message_type=semantic` returns semantic rows only, and `message_type=memory_notes` expands to the three shapes.

Omitting `memory_type` means "every shape of the notes pipeline"; passing `["raw"]` explicitly keeps raw storage only. Once a memory contains messages, `memory_type` cannot be changed.

### Observations and consolidation

Extraction writes one row per statement of one conversation. A second, separate pass — consolidation — merges those rows into **observations**: one durable statement per subject and attribute.

- A row that restates an observation adds evidence to it: the observation's `meta.source_ids` gains the row's message ids instead of a duplicate row being created.
- A row with a changed value rewrites the observation's sentence and keeps the previous sentence in `meta.history`.
- A row with no lasting knowledge (greeting, thanks, momentary state) is dropped, but it is still stamped with `consolidated_at` so it is never reconsidered.

Every stored row carries a **fact type** in the `fact_type_kwd` column: `world` (a statement about the world), `assistant` (something the agent itself did or knows) or `observation` (a row consolidation produced). A row's consolidation partition is derived from its `message_type` and fact type, so "I deployed it" is never merged into "the service runs v2".

Storage keeps scheme-neutral fields on a memory row, so adding another memory pipeline never adds a column: `fact_type_kwd` (the classification above), `consolidated_at` (when the consolidation pass processed the row), `consolidation_failed_at` (when a pass could not merge the row) and `meta` (the row's JSON state — its merge partition, its entities, and an observation's key, evidence and history).

Consolidation runs on its own durable task after extraction stores rows, and a manual **Consolidate now** action queues the same pass. Every source row is stamped with `consolidated_at`, and with `meta.observation_id` when it landed in one, so a retry only reads what is still unconsolidated. A pass also runs on a schedule, so a memory whose rows were never consolidated is picked up without waiting for the next extraction.

The message page shows the consolidation state of the selected memory (`Up to date`, `Pending`, `Running`, or `Failed`), the last consolidation time, and the observations themselves. A failed pass reports its error there and is retried by the durable task; queuing another pass manually is safe because a pass that already holds the memory completes without repeating the work. Rows a pass could not merge are stamped with `consolidation_failed_at` and listed as failed rows — **Retry failed rows** clears the mark and queues the pass again.

### Memory Size

Memory size is used to limit the capacity that the memory can occupy. The value must be greater than `0` and cannot exceed `5 MiB` (`5242880` bytes). After the capacity reaches the upper limit, the system cleans up old content according to the forgetting policy.

### Advanced Settings

Advanced settings are used to control the memory's visibility scope, storage method, and extraction effect. If there are no special requirements, you can keep the default configuration.

- **Permission**: Select **Only me** to keep the memory private, or **Team** to share it with your team. Click **Confirm** to save. See [Sharing Scope](#sharing-scope) for the full steps.
- **Storage type**: Currently, **Table (`table`)** can be selected. It is suitable for general messages, field queries, and regular retrieval.
- **Forgetting policy**: Currently, **First in, first out (FIFO)** can be selected. When the capacity reaches the upper limit, the system preferentially cleans up content written earlier.
- **Temperature**: The value range is `0-1`. It is used to control the randomness of memory extraction. A lower value makes the extraction result more stable, while a higher value makes the expression more divergent.
- **System prompt**: Used to define the role, output format, and structure constraints for memory extraction. Adjust it only when you need to unify the extraction format or strengthen extraction rules.
- **User prompt**: Used to supplement user-side extraction requirements. If there are no special requirements, it can be left empty.

## Sharing Scope

1. Open **Memory** and select the memory.
2. Click **Configuration** and expand **Advanced settings**.
3. Under **Permission**, select **Only me** to keep it private, or **Team** to share it with your team.
4. Click **Confirm**.

See [Team resource permissions](../team/resource_sharing/resource_sharing_and_permissions.md#member-permissions) for what members can do after sharing.
