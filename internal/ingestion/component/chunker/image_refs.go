package chunker

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/imageupload"
	"ragflow/internal/parser/parser"

	"github.com/cespare/xxhash/v2"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type chunkerImageParam struct {
	imageStrategy string
	forwardImage  bool
}

func (p *chunkerImageParam) updateImageOptions(params map[string]any) {
	p.forwardImage, _ = params[schema.ForwardImageSource].(bool)
	p.imageStrategy = schema.ImageStandard
	if v := params[schema.ImageStrategyKey]; v != nil {
		p.imageStrategy, _ = v.(string)
	}
}

type imageAttachment struct {
	figure     *schema.ChunkDoc
	occurrence int
	offset     int
	ref        entity.ChunkImageRef
}

type imageBlock struct {
	chunk   schema.ChunkDoc
	sources []pdfSourceSpan
	images  []imageAttachment
}

func renderImageBlocks(ctx context.Context, run *imageupload.Run, blocks []imageBlock, split func(*imageBlock) []schema.ChunkDoc) ([]schema.ChunkDoc, error) {
	kbID, docID := resolveImageUploadContext(ctx, nil)
	if run.Task == nil || run.Task.DatasetID != kbID || run.Task.DocumentID != docID {
		return nil, fmt.Errorf("chunk image references require a matching ingestion task")
	}
	var chunks []schema.ChunkDoc
	var missingImages int
	for _, block := range blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(block.images) == 0 {
			if itemDocType(block.chunk) == "text" {
				block.chunk.ID = ""
			}
			chunks = append(chunks, split(&block)...)
			continue
		}

		children, ownerID, err := block.split(kbID, docID, split)
		if err != nil {
			return nil, err
		}
		missing, err := block.attachImages(ctx, run, &children[0], ownerID)
		if err != nil {
			return nil, err
		}
		missingImages += missing
		chunks = append(chunks, children...)
	}
	if missingImages > 0 {
		common.Warn("Figures without image material", zap.Int("figures", missingImages))
	}
	return chunks, nil
}

func (block *imageBlock) split(kbID, docID string, split func(*imageBlock) []schema.ChunkDoc) ([]schema.ChunkDoc, string, error) {
	originalText := block.chunk.Text
	figureText := assembleImageBlock(block)
	source := xxhash.New()
	for _, image := range block.images {
		fmt.Fprintf(source, "%d:%s:%s\x00", image.occurrence, image.figure.PDFPositions, image.figure.Positions)
	}
	identity := fmt.Sprintf("%016x", source.Sum64())
	children := split(block)
	if len(children) == 0 {
		return nil, "", fmt.Errorf("child split discarded the image owner")
	}
	if children[0].Mom == "" {
		ownerID := common.ChunkID(docID, block.chunk.Text+"\x00"+identity)
		children[0].ID = ownerID
		if figureText != "" {
			if err := children[0].SetExtraValue(schema.EmbeddingTextKey, figureText+"\n"+originalText); err != nil {
				return nil, "", err
			}
		}
		return children, ownerID, nil
	}
	ownerID := common.ParentChunkID(kbID, docID, block.chunk.Text, identity)
	for i := range children {
		children[i].Mom = block.chunk.Text
		children[i].ID = common.ChunkID(docID, ownerID+"\x00"+strconv.Itoa(i)+"\x00"+children[i].Text)
		if err := children[i].SetExtraValue(schema.ParentImageIdentityKey, identity); err != nil {
			return nil, "", err
		}
	}
	return children, ownerID, nil
}

func (block *imageBlock) attachImages(ctx context.Context, run *imageupload.Run, first *schema.ChunkDoc, ownerID string) (int, error) {
	missingImages := 0
	var refs []entity.ChunkImageRef
	for i, image := range block.images {
		data, err := readChunkImage(ctx, *image.figure)
		if err != nil {
			return 0, fmt.Errorf("read figure %d: %w", image.occurrence, err)
		}
		if len(data) == 0 {
			missingImages++
			continue
		}
		key, err := run.Register(ctx, ownerID, i, data)
		if err != nil {
			return 0, err
		}
		imageID, err := uploadOneImage(ctx, ChunkImageUploader, run.Task.DatasetID, key, data)
		if err != nil {
			return 0, err
		}
		image.ref.ImageID = imageID
		refs = append(refs, image.ref)
	}

	if first.Mom != "" {
		return missingImages, first.SetExtraValue(schema.ParentImageRefsKey, refs)
	}
	row := map[string]any{"extra": first.Extra["extra"]}
	entity.SetChunkImageRefs(row, refs)
	return missingImages, first.SetExtraValue("extra", row["extra"])
}

type mergeImageBody func([]schema.ChunkDoc, [][]pdfSourceSpan) ([]schema.ChunkDoc, [][]pdfSourceSpan)

// Tables and page boundaries separate runs so figures cannot borrow text
// from another page. Only the body text counts towards the merge budget.
func splitImageBlocks(units []schema.ChunkDoc, unitSources [][]pdfSourceSpan, merge mergeImageBody) []imageBlock {
	var blocks []imageBlock
	start, page := 0, 0
	for i, unit := range units {
		if parent, ok := unit.GetExtraString("parent_table_id"); ok && parent != "" && itemDocType(unit) == "image" {
			// A cell image can only belong to its own table, never to the next paragraph.
			if len(blocks) > 0 && start == i {
				table := &blocks[len(blocks)-1]
				if id, _ := table.chunk.GetExtraString("source_table_id"); id == parent {
					table.images = append(table.images, imageAttachment{figure: &units[i], occurrence: i, offset: len(table.chunk.Text)})
					start++
					continue
				}
			}
			blocks = append(blocks, mergeImageRun(units[start:i], unitSources, start, merge)...)
			blocks = append(blocks, imageBlock{chunk: unit})
			start, page = i+1, 0
			continue
		}
		if itemDocType(unit) == "table" {
			blocks = append(blocks, mergeImageRun(units[start:i], unitSources, start, merge)...)
			blocks = append(blocks, imageBlock{chunk: unit, sources: []pdfSourceSpan{{unit: i}}})
			start, page = i+1, 0
			continue
		}
		if next := imagePage(unit); next > 0 {
			if page > 0 && next != page {
				blocks = append(blocks, mergeImageRun(units[start:i], unitSources, start, merge)...)
				start = i
			}
			page = next
		}
	}
	return append(blocks, mergeImageRun(units[start:], unitSources, start, merge)...)
}

func mergeImageRun(units []schema.ChunkDoc, unitSources [][]pdfSourceSpan, base int, merge mergeImageBody) []imageBlock {
	var body []schema.ChunkDoc
	var sources [][]pdfSourceSpan
	var figures []imageAttachment
	for i, unit := range units {
		unit.Text = removeTag(normalizeGeneralNewlines(unit.Text))
		if itemDocType(unit) == "image" {
			figures = append(figures, imageAttachment{figure: &units[i], occurrence: base + i})
			continue
		}
		if strings.TrimSpace(unit.Text) == "" {
			continue
		}
		var spans []pdfSourceSpan
		if unitSources != nil {
			spans = unitSources[base+i]
		}
		if len(spans) == 0 {
			spans = []pdfSourceSpan{pdfUnitSource(unit)}
		}
		// Attachment follows sorted reading order, including delimiter splits.
		for j := range spans {
			spans[j].unit = base + i
		}
		body = append(body, unit)
		sources = append(sources, spans)
	}
	merged, mergedSources := merge(body, sources)
	blocks := make([]imageBlock, len(merged))
	// The spans and figures are both in reading order. Attach each figure
	// to the preceding non-overlap span, or the first span for leading figures.
	owner, offset := -1, 0
	attach := func() {
		figure := figures[0]
		figures = figures[1:]
		figure.offset = offset
		blocks[owner].images = append(blocks[owner].images, figure)
	}
	for i, chunk := range merged {
		blocks[i] = imageBlock{chunk: chunk, sources: mergedSources[i]}
		for _, span := range mergedSources[i] {
			if span.overlap {
				continue
			}
			if owner < 0 {
				owner, offset = i, span.start
			}
			for len(figures) > 0 && figures[0].occurrence < span.unit {
				attach()
			}
			owner, offset = i, span.end
		}
	}
	for len(figures) > 0 && owner >= 0 {
		attach()
	}
	// A page without body text keeps standalone figure chunks.
	for _, figure := range figures {
		blocks = append(blocks, imageBlock{chunk: *figure.figure})
	}
	return blocks
}

func imagePage(unit schema.ChunkDoc) int {
	if slide, ok := slideNumberOf(unit); ok {
		return slide
	}
	if unit.PageNumber != nil && *unit.PageNumber > 0 {
		return *unit.PageNumber
	}
	row, ok := firstPositionRow(lineRecord{pdfPositions: unit.PDFPositions, positions: unit.Positions})
	if ok {
		return int(row[0])
	}
	return 0
}

func assembleImageBlock(block *imageBlock) string {
	type insertion struct{ offset, totalBytes int }
	insertions := make([]insertion, 0, len(block.images))
	var result strings.Builder
	var figureTexts []string
	var addedSources []pdfSourceSpan
	body := block.chunk.Text
	cursor, runeOffset := 0, 0
	for i := range block.images {
		image := &block.images[i]
		part := body[cursor:image.offset]
		result.WriteString(part)
		runeOffset += utf8.RuneCountInString(part)
		cursor = image.offset
		imageText := strings.TrimSpace(removeTag(normalizeGeneralNewlines(image.figure.Text)))
		caption, _ := image.figure.GetExtraString("figure_caption")
		if caption != "" && strings.HasPrefix(strings.TrimSpace(body[cursor:]), caption) {
			imageText = strings.TrimSpace(strings.TrimPrefix(imageText, caption))
		}
		if imageText != "" && result.Len() > 0 && !strings.HasSuffix(result.String(), "\n") {
			result.WriteByte('\n')
			runeOffset++
		}
		if caption == "" {
			caption, _ = image.figure.GetExtraString("alt")
		}
		positions := parser.PDFPositionRowsFromJSON(image.figure.PDFPositions)
		if len(positions) == 0 {
			positions = parser.PDFPositionRowsFromJSON(image.figure.Positions)
		}
		image.ref = entity.ChunkImageRef{
			TextOffset: runeOffset,
			Caption:    strings.TrimSpace(removeTag(caption)),
			Page:       imagePage(*image.figure),
			Positions:  positions,
		}
		if parent, ok := image.figure.GetExtraString("parent_table_id"); ok && parent != "" {
			image.ref.TableID = parent
			image.ref.RowIndex = cellIndex(image.figure.Extra["row_index"])
			image.ref.ColumnIndex = cellIndex(image.figure.Extra["column_index"])
			image.ref.MediaOrder, _ = strconv.Atoi(string(image.figure.Extra["media_order"]))
		}
		if imageText != "" {
			start := result.Len()
			result.WriteString(imageText)
			addedSources = append(addedSources, pdfSourceSpan{start: start, end: result.Len(), pdfPositions: image.figure.PDFPositions, positions: image.figure.Positions})
			figureTexts = append(figureTexts, imageText)
			runeOffset += utf8.RuneCountInString(imageText)
			if cursor < len(body) && body[cursor] != '\n' {
				result.WriteByte('\n')
				runeOffset++
			}
		}
		insertions = append(insertions, insertion{offset: cursor, totalBytes: result.Len() - cursor})
	}
	result.WriteString(body[cursor:])
	setChunkText(&block.chunk, result.String())
	for i := range block.sources {
		span := &block.sources[i]
		if j := sort.Search(len(insertions), func(j int) bool { return insertions[j].offset > span.start }); j > 0 {
			span.start += insertions[j-1].totalBytes
		}
		if j := sort.Search(len(insertions), func(j int) bool { return insertions[j].offset >= span.end }); j > 0 {
			span.end += insertions[j-1].totalBytes
		}
	}
	block.sources = append(block.sources, addedSources...)
	sort.SliceStable(block.sources, func(i, j int) bool { return block.sources[i].start < block.sources[j].start })
	return strings.Join(figureTexts, "\n")
}

func (p chunkerImageParam) enabled(ctx context.Context, up schema.ChunkerFromUpstream) bool {
	if p.imageStrategy != schema.ImageReferences || imageupload.FromContext(ctx) == nil {
		return false
	}
	return slices.ContainsFunc(schema.PickChunks(up.Chunks, up.JSONResult), isDocumentFigure)
}

func isDocumentFigure(item schema.ChunkDoc) bool {
	if itemDocType(item) != "image" {
		return false
	}
	return item.MediaRef != nil || item.Image != ""
}

// Only PDF coordinates supersede the order supplied by the parser.
func (p chunkerImageParam) imageItems(ctx context.Context, up schema.ChunkerFromUpstream) []schema.ChunkDoc {
	if !p.enabled(ctx, up) {
		return nil
	}
	items := schema.PickChunks(up.Chunks, up.JSONResult)
	if isPDFSource(up) {
		return sortPDFUnits(items)
	}
	return items
}

func publishImageBlocks(ctx context.Context, db *gorm.DB, up schema.ChunkerFromUpstream, blocks []imageBlock, split func(*imageBlock) []schema.ChunkDoc) (map[string]any, error) {
	chunks, err := chunkImageBlocks(ctx, db, up, blocks, split)
	if err != nil {
		return nil, err
	}
	return chunkOutputs(chunks), nil
}

func chunkImageBlocks(ctx context.Context, db *gorm.DB, up schema.ChunkerFromUpstream, blocks []imageBlock, split func(*imageBlock) []schema.ChunkDoc) ([]schema.ChunkDoc, error) {
	run := imageupload.FromContext(ctx)
	if split == nil {
		split = func(b *imageBlock) []schema.ChunkDoc { return []schema.ChunkDoc{b.chunk} }
	}
	chunks, err := renderImageBlocks(ctx, run, blocks, split)
	if err != nil || !isPDFSource(up) {
		return chunks, err
	}
	chunks = cropWithFinalIDs(chunks, func(docs []schema.ChunkDoc) []schema.ChunkDoc {
		return cropPDFPreviews(ctx, db, up, docs, "Chunk image references")
	})
	return chunks, nil
}

func forwardImageSource(ctx context.Context, c runtime.Component) bool {
	page, ok := c.(*PageChunkerComponent)
	return ok && page.param.forwardImage && imageupload.FromContext(ctx) != nil
}

func cellIndex(raw []byte) *int {
	index, err := strconv.Atoi(string(raw))
	if err != nil || index < 0 {
		return nil
	}
	return &index
}
