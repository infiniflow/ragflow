---
sidebar_position: 4
title: Configure the Chunker Component
sidebar_label: Configure the Chunker Component
slug: /configure_chunker_component
sidebar_custom_props: {
  categoryIcon: LucideBlocks
}
---

# Configure the Chunker Component

After **Parser**, choose **Token Chunker** or **Title Chunker** through the outgoing connection point. After the Chunker, add **Extractor** or **Compiler** to enrich the chunks, or **Indexer** to index them.

The custom pipeline's connection menu offers **Token Chunker** and **Title Chunker**. Built-in previews can display other names, such as **Manual Chunker**; those names are not additional choices in the custom pipeline's add menu. A canvas supports one chunking component, so the menu no longer offers another after one has been added.

## Image strategy

Choose **Image strategy** on the chunker that produces the final chunks. The setting appears when the parser can supply individual figures in reading order or by spreadsheet row. Supported inputs include PDF, Word, HTML, Markdown, slides, EPUB and XLSX. A text-only parse or a page screenshot alone cannot supply inline figures.

- **Standard** (default) uses the chunker's usual handling of images and previews.
- **Image references** uses the chunker's usual text splitting rules, then places each figure at its original position in the resulting text. Image captions do not count toward the chunk size. For example, if a single chunk contains a description, two diagrams and a conclusion, retrieving the conclusion also returns both diagrams in reading order. Text overlap does not duplicate images. An image without a reliable owner, such as one between ambiguous Q&A pairs, can remain separate.

For XLSX files, choose the built-in **Table** template. The Parser uses the built-in structured spreadsheet parser. Then open **Table Chunker** and set **Image strategy** to **Image references**.

**Table Chunker** uses the worksheet and original data row to match each picture to a chunk. Pictures appear below the table. Pictures anchored to a header or a row without data stay separate. Switching strategies preserves row grouping and the **Include header and caption in each chunk** setting.

Image references work without a vision model. The **Image context window** is hidden in this mode. Its value is retained for switching back to Standard. The **Table context window** still applies where available. Reparse existing documents after changing the strategy.

When the parser provides a vision model description for an inline figure, **Image references** indexes it as a separate child of the original passage. For example, a passage with three described figures produces four searchable chunks. If you configured text children, the descriptions share their existing parent. Each description can add a vector when the indexer embeds text. If the indexer embeds only summaries, descriptions get no vector because they skip the Extractor.

A description match returns the original passage and all its figures. Chat shows matching figures first in the citation gallery and uses any prompt space left after the passages for their matching descriptions.

Deleting a description keeps its image. Disabling a passage also hides matches from its descriptions. Deleting the passage removes its descriptions. With configured text children, include any remaining descriptions when deleting the last text child.

**Rolling upgrades and rollback.** Upgrade all retrieval services before ingesting documents with description children. An older reader can return a disabled passage through a still-searchable description. Before downgrading readers, pause ingestion and keep the upgraded readers serving queries while you reparse affected documents with vision enhancement and any parser-provided descriptions disabled, or restore an index from before the upgrade. Verify that no description children remain (check for `extra.source_image_id`) before switching readers.

MinerU may provide `vlm_caption` even when RAGFlow vision enhancement is disabled. To stop creating description children during a reparse, temporarily switch the chunker to **Standard**, or use a parser that does not provide figure descriptions. If neither option is available, restore an index from before the feature was enabled. Verify that no `extra.source_image_id` rows remain before serving traffic with the downgraded reader.

In a custom pipeline, connect the parser directly to the chunker. In a pipeline with an intermediate Page Chunker that groups slides, set the strategy only on the final chunker. In `parser_config`, use the actual component ID as the key.

```json
{
  "TokenChunker:ModernPetsKneel": {
    "image_strategy": "references",
    "table_context_size": 128,
    "image_context_size": 32
  }
}
```

## Token Chunker

Use token-based chunking for text without reliable section structure. Click the node to open its panel, then choose **Delimiters** to configure splitting or **One** to keep the content together. The splitting controls below are shown in Delimiters mode; One hides them.

| Setting | Description |
| --- | --- |
| Delimiters / One | Choose delimiter-based splitting or keep the content as one chunk. |
| Recommended chunk size | Target chunk length in tokens. Defaults to `512`; the control supports `1`–`2048`. |
| Overlapped percent (%) | Adds overlapping text between adjacent chunks. Defaults to `0`; the control supports `0`–`30`. |
| Image context window / Table context window | Number of tokens taken before and after an image or table as context. Defaults to `0`; the slider ranges from `0` to `256`. |
| Delimiters | Defaults to `\n`, `!`, `?`, `;`, `。`, `；`, `！`, and `？`. Each entry is a separate delimiter. Edit or remove entries, or click **Add** for another delimiter; check the **Splits at** preview. |
| Child chunk are used for retrieval | Splits parent chunks into smaller retrieval chunks using **Child delimiters**, which appear after enabling the switch. Disabled by default. For line-based child chunks, enable it and add `\n`. |

![Token Chunker delimiters and child chunk settings](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/pipeline_token_chunker_delimiters.jpg)

The output is `chunks`, an array of objects that downstream components can process.

Click **Save draft** after configuring the node. [Publish and validate](./test_run.md) on a sample to check chunk boundaries, overlap, and child chunks.

## Title Chunker

Use Title Chunker for documents with clear headings, such as manuals and papers. Check that the resulting chunks keep each heading with its content.

1. Choose **Hierarchy** to retain the heading path in each chunk, or **Group** to split at a selected heading level and group adjacent sections.
2. Select the heading level and configure the matching rules. Use **Add Rule** for another heading pattern and **Add regular expressions** for additional levels within a rule.
3. Set **Chunk token cap**. It defaults to `512`; the slider supports `128`–`8000`. Content exceeding the cap is split further at sentence boundaries.
4. In Hierarchy mode, adjust these options as needed:

| Setting | Description |
| --- | --- |
| Separate parent-heading content | Keeps content directly below a parent heading in a separate chunk. Disabled by default. |
| Set first chunk as global context | Uses the first section as shared context across the heading hierarchy. Disabled by default. |

![Title Chunker hierarchy, token cap, and heading rules](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/pipeline_title_chunker_hierarchy_rules.jpg)

For Markdown headings, add `^# ` for level 1 and `^## ` for level 2, then select level 2. In Hierarchy mode, check that each subsection retains its parent heading. Use the output `chunks` in downstream components.

## Table and image context for books, papers and manuals

Title Chunker (both Hierarchy and Group) and Manual Chunker accept independent
**Table context window** (`table_context_size`) and **Image context window**
(`image_context_size`) settings. Both default to `0` (disabled); leaving them
unset or explicitly zero preserves the existing output.
Budgets must be non-negative integers; invalid API values fail component
construction instead of being silently rounded or ignored.

A positive value is a token budget **for each side** of the corresponding media
chunk. Text is collected from neighboring source records in document order,
skipping other tables and images. Manual Chunker preserves parser-supplied reading
order when marked; other records are sorted by page, top and left. Collection uses the same whole-sentence
rules as General Chunker: `。!?？；！`, newline and period followed by a space.
The last selected sentence is kept whole even if it exceeds the remaining
budget; a paragraph without a sentence boundary may therefore exceed it too.

Windows can cross headings and pages within the source document, but not
spreadsheet sheet boundaries. Each invocation processes a single source file,
with no context retained between documents. Context is collected before
heading grouping and token-cap splitting, so generated heading copies are not
used as neighbors. Text chunks keep their existing token-cap behavior; a media
chunk remains atomic and its context is not trimmed by `chunk_token_cap`.

Selected text is separated from the table/image body with newlines and becomes
part of that chunk's final text, token count and identifier before image
cropping/upload. Original media payloads, references, positions and chunk order
are preserved. Context text remains in its original text chunk as well.
For a captionless image whose body consists only of context, the identifier also
includes its original image payload/reference identity, so distinct images with
the same neighbors cannot overwrite each other.

For example, component-scoped configuration for a book pipeline can enable
table context while leaving image context off:

```json
{
  "TitleChunker:GrumpyGarlicsBake": {
    "table_context_size": 64,
    "image_context_size": 0
  }
}
```

Use the actual component ID from the selected pipeline. The same parameters
are accepted on the built-in book, paper and manual chunkers; no flat
`parser_config` migration is required.
