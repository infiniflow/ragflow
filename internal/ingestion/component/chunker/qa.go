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

// QAChunker extracts question-answer pairs from parsed content.
//
// Input formats and extraction strategies:
//   - Text (txt, csv) → delimiter-based Q&A (comma or tab)
//   - Markdown (md)   → heading-based Q&A
//   - HTML table      → table-based Q&A (first two columns)
//   - JSON            → typed spreadsheet cells first; otherwise text sections
//     or the HTML-table fallback for parsers that emit table markup.
//   - Paragraph blocks (PDF/DOCX) with labelled questions and answers and
//     no delimiter → blocks paired in order.
//
// Every Q&A pair becomes a single chunk whose text is
// "Question: {q}\tAnswer: {a}" (ingestion renames text to
// content_with_weight at the index boundary).
package chunker

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"

	"gorm.io/gorm"
)

type qaChunkerParam struct {
	chunkerImageParam
	Lang string `json:"lang,omitempty"`
}

func (p *qaChunkerParam) Update(conf map[string]any) {
	p.updateImageOptions(conf)

	if v, ok := conf["lang"]; ok {
		if s, ok := v.(string); ok {
			p.Lang = s
		}
	}
}

func (qaChunkerParam) Defaults() qaChunkerParam { return qaChunkerParam{} }

func (qaChunkerParam) Validate() error { return nil }

type QAChunkerComponent struct {
	name  string
	param qaChunkerParam
}

func NewQAChunker(params map[string]any) (runtime.Component, error) {
	p := qaChunkerParam{}.Defaults()
	(&p).Update(params)
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &QAChunkerComponent{
		name:  ComponentNameQAChunker,
		param: p,
	}, nil
}
func (c *QAChunkerComponent) Inputs() map[string]string { return ChunkerInputs }

func (c *QAChunkerComponent) Outputs() map[string]string { return ChunkerOutputs }

func (c *QAChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		return emptyOutputs(), nil
	}
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}
	// The CSV parser also accepts TSV. Keep the actual source format for
	// continuation rows, including when the parser reported a generic CSV.
	upstream.FileType = strings.TrimSpace(upstream.FileType)
	if (upstream.FileType == "" || strings.EqualFold(upstream.FileType, "csv")) && inferGeneralFileType(upstream) == "tsv" {
		upstream.FileType = "tsv"
	}

	lang, _ := inputs["lang"].(string)
	fileType := upstream.FileType
	if strings.TrimSpace(fileType) == "" && isCSV(upstream.Name) {
		fileType = "csv"
	}
	refs := c.param.prepareBody(ctx, &upstream)
	items := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	pairs := extractQAJSON(items, fileType, refs)
	docs := c.qaChunks(pairs, lang)
	if refs {
		docs = qaWithFigures(items, pairs, docs, isPDFSource(upstream))
	}
	return chunkOutputs(docs), nil
}

func qaWithFigures(items []schema.ChunkDoc, pairs []qaPair, paired []schema.ChunkDoc, pdf bool) []schema.ChunkDoc {
	takeQAInlineFigures(items, pairs)
	claimed, between := collectQAFigures(items, pairs, pdf)
	docs := make([]schema.ChunkDoc, 0, len(paired))
	first := 0
	for i, item := range items {
		end := first
		for end < len(pairs) && pairs[end].source == i {
			end++
		}
		if isDocumentFigure(item) && !claimed[i] {
			docs = append(docs, item)
		}
		var trailing []schema.ChunkDoc
		for _, fig := range item.Figures {
			owner := qaFigureOwner(item, fig, pairs[first:end])
			if owner < 0 {
				if fig.Leading {
					docs = append(docs, *fig.Source)
				} else {
					trailing = append(trailing, *fig.Source)
				}
				continue
			}
			doc := &paired[first+owner]
			if fig.Leading {
				doc.Figures = append(doc.Figures, fig)
			} else if _, inline := fig.Source.Fields["text_offset"]; inline && end-first == 1 {
				fig.Offset = qaDelimitedInlineOffset(item.Text, doc.Text, pairs[first], fig.Offset)
				doc.Figures = append(doc.Figures, fig)
			} else {
				appendFigure(doc, fig)
			}
		}
		for k := first; k < end; k++ {
			anchorQAFigures(&paired[k], pairs[k], between[k])
		}
		docs = append(docs, paired[first:end]...)
		docs = append(docs, trailing...)
		first = end
	}
	return docs
}

// A single parser item can end one answer and start the next question.
// Track occurrences, since two references can point to the same image.
type qaInlineFigure struct {
	source *schema.ChunkFigure
	offset int // Relative to the line end until bound to a question or answer.
	answer bool
}

// Index inline offsets by their source line before trimming whitespace
// and stripping labels. Leading and table images use the usual layout rules.
func qaInlineLines(lines []string, figures []schema.ChunkFigure) map[int][]qaInlineFigure {
	var ends []int
	var byLine map[int][]qaInlineFigure
	for i := range figures {
		f := &figures[i]
		_, inline := f.Source.Fields["text_offset"]
		_, table := f.Source.StringField("parent_table_id")
		if !inline || table || f.Leading {
			continue
		}
		if ends == nil {
			ends = make([]int, len(lines))
			start := 0
			for j, line := range lines {
				ends[j] = start + visibleLength(line)
				start = ends[j] + 1
			}
			byLine = make(map[int][]qaInlineFigure)
		}
		line, _ := slices.BinarySearch(ends, f.Offset)
		if line < len(lines) {
			byLine[line] = append(byLine[line], qaInlineFigure{source: f, offset: f.Offset - ends[line]})
		}
	}
	return byLine
}

// Measure inline positions from the retained end of the line so that a
// repeated phrase, a translated label or leading whitespace cannot shift them.
func (p *qaPair) recordInline(anchors []qaInlineFigure, item int, raw, text string, fieldStart int) {
	// Separate continuation blocks between labels keep their boundary anchors.
	if len(anchors) == 0 || item != p.source && p.answerSource < 0 {
		return
	}
	end := strings.TrimRightFunc(raw, unicode.IsSpace)
	trailing := visibleLength(raw[len(end):])
	length := visibleLength(text)
	for _, f := range anchors {
		f.offset = fieldStart + max(0, min(length, length+f.offset+trailing))
		f.answer = p.answerSource >= 0
		p.inline = append(p.inline, f)
	}
}

// Only completed pairs claim figures. Keep unmatched images available
// for standalone emission and avoid attaching a shared block's image twice.
func takeQAInlineFigures(items []schema.ChunkDoc, pairs []qaPair) {
	claimed := make(map[*schema.ChunkFigure]bool)
	for _, p := range pairs {
		for _, f := range p.inline {
			claimed[f.source] = true
		}
	}
	if len(claimed) == 0 {
		return
	}
	for i := range items {
		var keep []schema.ChunkFigure
		for j := range items[i].Figures {
			if !claimed[&items[i].Figures[j]] {
				keep = append(keep, items[i].Figures[j])
			}
		}
		items[i].Figures = keep
	}
}

func anchorQAFigures(doc *schema.ChunkDoc, pair qaPair, between []schema.ChunkFigure) {
	if len(pair.inline) == 0 && len(between) == 0 {
		return
	}
	question, _, _ := strings.Cut(doc.Text, "\t")
	boundary := visibleLength(question)
	if len(pair.inline) > 0 {
		qStart := boundary - visibleLength(pair.Question)
		aStart := visibleLength(doc.Text) - visibleLength(pair.Answer)
		for _, anchor := range pair.inline {
			start := qStart
			if anchor.answer {
				start = aStart
			}
			fig := *anchor.source
			fig.Offset = max(0, start+anchor.offset)
			doc.Figures = append(doc.Figures, fig)
		}
	}
	for _, fig := range between {
		fig.Offset, fig.Leading = boundary, false
		doc.Figures = append(doc.Figures, fig)
	}
	// Merge inline anchors and block diagrams without reordering ties.
	if len(pair.inline) > 0 {
		slices.SortStableFunc(doc.Figures, func(a, b schema.ChunkFigure) int {
			return cmp.Compare(a.Offset, b.Offset)
		})
	}
}

func qaFigureOwner(item schema.ChunkDoc, fig schema.ChunkFigure, pairs []qaPair) int {
	if _, table := fig.Source.StringField("parent_table_id"); table || len(pairs) == 0 {
		return -1
	}
	_, inline := fig.Source.Fields["text_offset"]
	// Completed labelled pairs already claimed their inline images. Do not
	// fall back to the next question for an unmatched line in the same item.
	if inline && !fig.Leading && pairs[0].answerSource >= 0 {
		return -1
	}
	if len(pairs) == 1 {
		if fig.Leading && !inline && pairs[0].afterUnanswered {
			return -1
		}
		return 0
	}
	if rows := parser.PDFPositionRowsFromJSON(item.PDFPositions); len(rows) == len(pairs) {
		return qaFigureRow(rows, *fig.Source)
	}
	return -1
}

// Anchor in the parsed field, independent of the source separator and the
// localized labels added by qaChunks.
func qaDelimitedInlineOffset(text, rendered string, pair qaPair, offset int) int {
	answer := rmQAPrefix(pair.Answer)
	if start := strings.LastIndex(text, answer); start >= 0 && offset >= visibleLength(text[:start]) {
		return max(0, offset+visibleLength(rendered)-visibleLength(answer)-visibleLength(text[:start]))
	}
	question := rmQAPrefix(pair.Question)
	if start := strings.Index(text, question); start >= 0 {
		prefix, _, _ := strings.Cut(rendered, "\t")
		offset += visibleLength(prefix) - visibleLength(question) - visibleLength(text[:start])
	}
	return max(0, offset)
}

// A gap between two parser items has a unique owner only inside a
// completed question/answer pair. A diagram can trail the question, lead
// the answer or remain unattached on an intervening page.
func collectQAFigures(items []schema.ChunkDoc, pairs []qaPair, pdf bool) (map[int]bool, map[int][]schema.ChunkFigure) {
	starts := make(map[int]int)
	for k, p := range pairs {
		if p.answerSource > p.source {
			starts[p.source] = k
		}
	}
	if len(starts) == 0 {
		return nil, nil
	}
	// Even when every figure is attached, its host block can be out of PDF order.
	order := figureReadingOrder(items, pdf)
	claimed := make(map[int]bool)
	between := make(map[int][]schema.ChunkFigure)
	active, start := -1, 0
	for n, i := range order {
		if isDocumentFigure(items[i]) {
			continue
		}
		if active >= 0 {
			p := pairs[active]
			if i == p.answerSource {
				between[active] = takeQAFigures(items, order[start:n+1], claimed)
				active = -1
			} else if i < p.source || i > p.answerSource {
				// The layout crosses another text block outside the pair.
				active = -1
			}
		}
		if k, ok := starts[i]; ok {
			active, start = k, n
		}
	}
	return claimed, between
}

func takeQAFigures(items []schema.ChunkDoc, span []int, claimed map[int]bool) []schema.ChunkFigure {
	var figures []schema.ChunkFigure
	for n, i := range span {
		item := &items[i]
		if isDocumentFigure(*item) {
			if _, table := item.StringField("parent_table_id"); !table {
				figures = append(figures, schema.ChunkFigure{Source: item, Index: i})
				claimed[i] = true
			}
			continue
		}
		var keep []schema.ChunkFigure
		for _, fig := range item.Figures {
			_, table := fig.Source.StringField("parent_table_id")
			_, inline := fig.Source.Fields["text_offset"]
			// Only the question block can map its own inline offsets onto the pair.
			onQuestion := n == 0 && (fig.Leading || inline)
			afterAnswer := n == len(span)-1 && !fig.Leading
			if table || onQuestion || afterAnswer {
				keep = append(keep, fig)
				continue
			}
			figures = append(figures, fig)
		}
		item.Figures = keep
	}
	return figures
}

func (c *QAChunkerComponent) qaChunks(qaPairs []qaPair, lang string) []schema.ChunkDoc {
	qPrefix, aPrefix := "问题：", "回答："
	// The component's lang wins, else the dataset language; Chinese when
	// neither is set.
	prefixLang := c.param.Lang
	if prefixLang == "" {
		prefixLang = lang
	}
	if strings.EqualFold(prefixLang, "english") {
		qPrefix, aPrefix = "Question: ", "Answer: "
	}

	chunks := make([]schema.ChunkDoc, 0, len(qaPairs))
	tok := tokenizer.New(lang)
	for _, pair := range qaPairs {
		contentLTKS, _ := tok.Tokenize(pair.Question)
		contentSMLTKS, _ := tok.FineGrainedTokenize(contentLTKS)
		answer := rmQAPrefix(pair.Answer)
		// Text is the pipeline's canonical chunk carrier: ingestion hashes
		// it into the chunk id and renames it to content_with_weight. A
		// content_with_weight-only chunk would share one empty-text id with
		// every sibling and the index write would collapse all Q&A pairs
		// into a single chunk.
		chunk := schema.ChunkDoc{
			Text:          fmt.Sprintf("%s%s\t%s%s", qPrefix, rmQAPrefix(pair.Question), aPrefix, answer),
			DocType:       "text",
			ContentLtks:   contentLTKS,
			ContentSmLtks: contentSMLTKS,
			Sheet:         pair.Sheet,
			SheetIndex:    pair.SheetIndex,
		}
		if pair.RowNum >= 0 {
			chunk.TopInt = []int{pair.RowNum}
		}
		if pair.Image != "" || pair.MediaRef != nil {
			chunk.Image = pair.Image
			chunk.MediaRef = pair.MediaRef
			chunk.DocType = "image"
		}
		if len(pair.PDFPositions) > 0 {
			chunk.PDFPositions = pair.PDFPositions
		}
		if len(pair.Positions) > 0 {
			chunk.Positions = pair.Positions
		}
		chunks = append(chunks, chunk)
	}

	return chunks
}

type qaPair struct {
	source          int
	answerSource    int  // First answer label's item, or -1 for delimited and table pairs.
	afterUnanswered bool // A leading diagram could belong to the skipped question.
	inline          []qaInlineFigure
	Question        string
	Answer          string
	// RowNum is the 0-based source line/record index, mapped to
	// top_int ( beAdoc(..., row_num=i)). -1 means unset
	RowNum int
	// Image and positions are carried from the upstream item so the QA
	// chunk preserves metadata that sets via beAdocPdf/beAdocDocx
	//
	Image        string
	MediaRef     *entity.MediaRef
	PDFPositions json.RawMessage
	Positions    json.RawMessage
	Sheet        string
	SheetIndex   *int
}

// rmQAPrefixRe matches a leading question/answer label and its separator run,
// so "Q:: answer" is fully stripped.
//
// An English label is only a label when a colon or tab follows it (spaces may
// surround that separator). These labels are ordinary words too: with a bare
// space accepted as the separator, "A dog is a mammal." lost its article,
// "Answer is 42." became "is 42." and "User accounts ..." became "accounts
// ...", rewriting the question or answer that gets indexed. The Chinese labels
// cannot be confused with leading text that way and keep accepting a space.
var rmQAPrefixRe = regexp.MustCompile(`(?i)^(?:(?:问题|答案|回答|问|答)[\t:： ]+|(?:user|assistant|question|answer|q|a) *[\t:：][\t:： ]*)`)

// rmQAPrefix strips surrounding whitespace first and only then removes a
// leading question/answer label. The table path hands over cells exactly as
// the parser read them, so a single leading space used to defeat the
// ^-anchored pattern and leave the label in place — the chunk then read
// "问题： Q: …" instead of "问题：…", duplicating the prefix the chunker adds.
func rmQAPrefix(txt string) string {
	return strings.TrimSpace(rmQAPrefixRe.ReplaceAllString(strings.TrimSpace(txt), ""))
}

func isCSV(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".csv")
}

// ---------------------------------------------------------------------------
// Markdown QA extraction
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Text / delimiter-based QA extraction (txt, csv)
// ---------------------------------------------------------------------------

func extractQAText(text string) []qaPair {
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	delimiter := detectDelimiter(text)

	if delimiter == "\t" {
		return extractQATextTab(lines)
	}
	return extractQATextCSV(text, lines)
}

// extractQATextTab handles tab-delimited Q&A where no CSV quoting
// rules apply and physical lines always map 1:1 to records.
func extractQATextTab(lines []string) []qaPair {
	var pairs []qaPair
	var question, answer string
	var row int

	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 2 {
			if question != "" {
				answer += "\n" + line
			}
			continue
		}
		if question != "" && answer != "" {
			pairs = append(pairs, qaPair{Question: strings.TrimSpace(question), Answer: strings.TrimSpace(answer), RowNum: row})
		}
		question = parts[0]
		answer = parts[1]
		row = i
	}
	if question != "" {
		pairs = append(pairs, qaPair{Question: strings.TrimSpace(question), Answer: strings.TrimSpace(answer), RowNum: row})
	}
	return pairs
}

// extractQATextCSV uses a full-text csv.Reader so that quoted fields
// spanning multiple physical lines are parsed correctly.
//
// Because csv.Reader can merge several physical lines into one record,
// we track the byte offset via InputOffset() and map it back to the
// original lines slice so that malformed rows append the correct raw
// continuation text.
func extractQATextCSV(text string, lines []string) []qaPair {
	// Pre‑compute the byte offset where each physical line starts.
	lineStarts := make([]int, len(lines)+1)
	off := 0
	for i, l := range lines {
		lineStarts[i] = off
		off += len(l) + 1 // +1 for '\n'
	}
	lineStarts[len(lines)] = off // sentinel

	r := csv.NewReader(strings.NewReader(text))
	r.LazyQuotes = true
	r.FieldsPerRecord = -1

	var pairs []qaPair
	var question, answer string
	var row int
	prevLine := 0
	recIdx := -1

	for {
		record, err := r.Read()
		if err != nil {
			break
		}
		recIdx++

		// Map InputOffset back to the physical lines consumed.
		endOff := int(r.InputOffset())
		curLine := prevLine
		for curLine < len(lineStarts) && lineStarts[curLine] < endOff {
			curLine++
		}

		raw := strings.Join(lines[prevLine:curLine], "\n")
		prevLine = curLine

		if len(record) != 2 {
			if question != "" {
				answer += "\n" + raw
			}
			continue
		}
		if question != "" && answer != "" {
			pairs = append(pairs, qaPair{Question: strings.TrimSpace(question), Answer: strings.TrimSpace(answer), RowNum: row})
		}
		question = record[0]
		answer = record[1]
		row = recIdx
	}
	if question != "" {
		pairs = append(pairs, qaPair{Question: strings.TrimSpace(question), Answer: strings.TrimSpace(answer), RowNum: row})
	}
	return pairs
}

// detectDelimiter decides how a text Q&A payload separates question from
// answer: TAB is the documented delimiter, but a file that reads as comma
// separated must keep reading with comma.
//
// A file with no TAB anywhere is comma separated. Otherwise the payload is read
// as comma-separated records, and a record that carries a TAB is TAB separated
// — unless it is already known to be comma separated (a non-first record with
// exactly two non-empty values). When the counts disagree, the record shapes
// decide: comma wins when "two values, no TAB" records outnumber the rest.
//
// The whole payload goes through one reader, as in extractQATextCSV, so a
// quoted field spanning physical lines stays one record instead of fragmenting
// into row shapes the real file does not have. An unparseable payload falls
// back to TAB.
func detectDelimiter(text string) string {
	if !strings.Contains(text, "\t") {
		return ","
	}

	tabFreePairs, otherRows := 0, 0
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "\t"
		}
		values := 0
		rowHasTab := false
		for _, field := range row {
			if strings.TrimSpace(field) != "" {
				values++
			}
			if strings.Contains(field, "\t") {
				rowHasTab = true
			}
		}
		if values == 0 {
			continue
		}
		firstRow := tabFreePairs+otherRows == 0
		if rowHasTab && (firstRow || values != 2) {
			return "\t"
		}
		if values == 2 && !rowHasTab {
			tabFreePairs++
		} else {
			otherRows++
		}
	}
	if tabFreePairs > otherRows {
		return ","
	}
	return "\t"
}

// ---------------------------------------------------------------------------
// JSON / structured QA extraction
// ---------------------------------------------------------------------------

func extractQAJSON(items []schema.ChunkDoc, fileType string, references bool) []qaPair {
	var pairs []qaPair
	strictCSV := strings.EqualFold(fileType, "csv")
	if !strictCSV && hasLabelledQABlocks(items) {
		// Labelled blocks win over delimiter splitting: a comma inside a
		// labelled question is punctuation, not a CSV delimiter, and
		// splitting on it loses the real answer block. Tab-delimited
		// rows are excluded by hasLabelledQABlocks, so they keep the
		// delimiter path below.
		if labelled := extractQALabelledBlocks(items); len(labelled) > 0 {
			return labelled
		}
	}
	for i, item := range items {
		if references && isDocumentFigure(item) {
			continue
		}
		var tmp []qaPair
		td := tableDataOf(item)
		txt, _ := itemText(item)
		// A structured table with no markup text still carries rows; only a
		// truly empty item (no text and no TableData) is skipped.
		if txt == "" && td == nil {
			continue
		}
		// Route on what the row walker can read, not on the type label.
		// doc_type:"table" is not truthful for every producer: the
		// opendataloader, tcadp and somark PDF parsers tag text that holds
		// no <table> markup, so such an item used to enter the table
		// extractor, find no rows, and silently lose every pair; conversely
		// a text-labelled block holding real table markup is read as a
		// table. isTableHTML is only the cheap candidate filter: the
		// walker's result decides, so nothing it can read is denied, and a
		// block that merely opens with "<table" text (no row) stays on the
		// prose path instead of silently pairing nothing. (
		// drops plain-text table payloads such as PDF tables entirely; the
		// walker keeps their pairs.) Pre-upgrade row-IR payloads hold no
		// markup and fall through to the text extractor, so documents from
		// before this wire must be re-parsed rather than re-chunked.
		var rows [][]string
		if td != nil {
			rows = tableutil.ResolveRows(td, tableutil.RowsQA)
		}
		if len(rows) > 0 {
			delimiter := ""
			if strictCSV {
				delimiter = ","
			} else if strings.EqualFold(fileType, "tsv") {
				delimiter = "\t"
			}
			tmp = qaPairsFromRows(rows, delimiter, item.Positions, item.SheetIndex != nil || item.Sheet != "")
		} else {
			tmp = extractQAText(txt)
		}
		// Preserve the source item's image id and coordinates on each
		// extracted pair. A row-aligned positions matrix already gave each
		// pair its own tuple (R1: a row chunk must not carry the whole
		// table's matrix in positions[0]).
		for _, p := range tmp {
			p.source = i
			p.answerSource = -1
			p.Sheet = item.Sheet
			p.SheetIndex = item.SheetIndex
			p.Image = item.Image
			p.MediaRef = item.MediaRef
			p.PDFPositions = item.PDFPositions
			if len(p.Positions) == 0 {
				p.Positions = item.Positions
			}
			pairs = append(pairs, p)
		}
	}
	if len(pairs) == 0 && !strictCSV {
		// A PDF (or DOCX) Q&A document arrives as paragraph blocks: one
		// labelled question or answer per block, with no delimiter for
		// extractQAText to split on. Pair those blocks up instead of
		// silently indexing the document as empty.
		pairs = extractQALabelledBlocks(items)
	}
	return pairs
}

var (
	qaQuestionLabelRe = regexp.MustCompile(`(?i)^\s*(?:问题|问|question|q)\s*[:：]\s*`)
	qaAnswerLabelRe   = regexp.MustCompile(`(?i)^\s*(?:回答|答案|答|answer|a)\s*[:：]\s*`)
)

// Standard Markdown can carry the entire block on an image item.
// Keep its prose and the line containing the image. A standalone figure
// carries only a caption, which must not start or continue a pair.
func qaLabelledText(item schema.ChunkDoc) (text string, imageLine int) {
	if !isDocumentFigure(item) {
		return item.Text, -1
	}
	parts, _ := item.StringsField(parser.MarkdownImageTextKey)
	if len(parts) != 2 {
		return "", -1
	}
	return parts[0] + parts[1], strings.Count(parts[0], "\n")
}

// Strip a heading marker only for a labelled line. Keep the raw line for
// measuring figure offsets and preserve unlabelled continuation headings.
func qaLabelledLine(raw, layout string) string {
	if isHeadingLayout(layout) {
		content := markdownHeadingContent(raw)
		if qaQuestionLabelRe.MatchString(content) || qaAnswerLabelRe.MatchString(content) {
			return content
		}
	}
	return strings.TrimSpace(raw)
}

// hasLabelledQABlocks reports whether the items hold both a
// question-labelled and an answer-labelled line and no tab anywhere.
// A tab means delimiter rows, which keep the delimiter path even when
// their fields carry the labels themselves.
func hasLabelledQABlocks(items []schema.ChunkDoc) bool {
	question, answer := false, false
	for _, item := range items {
		if tableDataOf(item) != nil {
			return false
		}
		txt, _ := qaLabelledText(item)
		if strings.Contains(txt, "\t") {
			return false
		}
		for _, line := range strings.Split(txt, "\n") {
			line = qaLabelledLine(line, item.Layout)
			if qaQuestionLabelRe.MatchString(line) {
				question = true
			} else if qaAnswerLabelRe.MatchString(line) {
				answer = true
			}
		}
	}
	return question && answer
}

// appendPositionRows appends the position rows of add to existing, so a
// chunk built from several blocks cites every contributing block, not
// just the question's.
func appendPositionRows(existing, add json.RawMessage) json.RawMessage {
	if len(add) == 0 {
		return existing
	}
	if len(existing) == 0 {
		return add
	}
	var rows, extra []json.RawMessage
	if json.Unmarshal(existing, &rows) != nil || json.Unmarshal(add, &extra) != nil {
		return existing
	}
	merged, err := json.Marshal(append(rows, extra...))
	if err != nil {
		return existing
	}
	return merged
}

func (p *qaPair) keepMedia(item schema.ChunkDoc, index, line, imageLine int) {
	// Standard has a single media slot. A block may also start the next
	// question, so take its image only on the line that owns it.
	if p.Image != "" || p.MediaRef != nil {
		return
	}
	if line == imageLine || imageLine < 0 && index == p.source {
		p.Image, p.MediaRef = item.Image, item.MediaRef
	}
}

// Keep the rendered length alongside the field so inline offsets stay in
// visible characters even when a label or a whole line disappears.
type qaField struct {
	strings.Builder
	length int
}

func (f *qaField) appendLine(text string) int {
	if text == "" {
		// A label-only or image-only line anchors at the current field end.
		return f.length
	}
	if f.Len() > 0 {
		f.WriteByte('\n')
		f.length++
	}
	start := f.length
	f.WriteString(text)
	f.length += visibleLength(text)
	return start
}

// extractQALabelledBlocks pairs labelled question/answer blocks in order.
// Unlabelled blocks continue the current question or answer; text before
// the first question and a trailing question with no answer are dropped.
func extractQALabelledBlocks(items []schema.ChunkDoc) []qaPair {
	var pairs []qaPair
	var current *qaPair
	var question, answer qaField
	field := &question
	lastItem := -1
	flush := func() {
		if current != nil && question.Len() > 0 && answer.Len() > 0 {
			current.Question = question.String()
			current.Answer = answer.String()
			current.RowNum = len(pairs)
			pairs = append(pairs, *current)
		}
		current = nil
		question, answer = qaField{}, qaField{}
		field = &question
		lastItem = -1
	}
	for i, item := range items {
		if tableDataOf(item) != nil {
			continue
		}
		txt, imageLine := qaLabelledText(item)
		lines := strings.Split(txt, "\n")
		inline := qaInlineLines(lines, item.Figures)
		for n, raw := range lines {
			line := qaLabelledLine(raw, item.Layout)
			if line == "" && len(inline[n]) == 0 && n != imageLine {
				continue
			}
			if loc := qaQuestionLabelRe.FindStringIndex(line); loc != nil {
				afterUnanswered := current != nil && answer.Len() == 0
				flush()
				current = &qaPair{
					source:          i,
					answerSource:    -1,
					afterUnanswered: afterUnanswered,
					Sheet:           item.Sheet,
					SheetIndex:      item.SheetIndex,
				}
				line = strings.TrimSpace(line[loc[1]:])
			} else if current == nil {
				continue
			} else if loc := qaAnswerLabelRe.FindStringIndex(line); loc != nil {
				if current.answerSource < 0 {
					current.answerSource = i
					field = &answer
				}
				line = strings.TrimSpace(line[loc[1]:])
			}
			if i != lastItem {
				current.PDFPositions = appendPositionRows(current.PDFPositions, item.PDFPositions)
				current.Positions = appendPositionRows(current.Positions, item.Positions)
				lastItem = i
			}
			current.keepMedia(item, i, n, imageLine)
			start := field.appendLine(line)
			current.recordInline(inline[n], i, raw, line, start)
		}
	}
	flush()
	return pairs
}

// qaPairsFromRows builds the pairs of one table: the first two non-empty
// cells of a row become the question and the answer. CSV and TSV inputs
// provide their delimiter and require a row to have exactly two cells
// instead of taking the first two.
//
// positions is the item's own positions payload, and spreadsheetPositions
// says whether it may be read as the spreadsheet wire's matrix. When it is
// (identity present, one five-field tuple per <tr>), each pair carries only
// its row's tuple and takes its 0-based record index from that tuple's
// rowStart (top_int = positions[i][1] - 1), which reproduces the legacy
// row-IR numbering. Otherwise pairs are numbered by extraction order,
// mirroring 's enumerate over the extracted pairs — PDF items
// write layout boxes into the same field, so they must not be reinterpreted
// as spreadsheet rows.
func qaPairsFromRows(rows [][]string, delimiter string, positions json.RawMessage, spreadsheetPositions bool) []qaPair {
	var matrix [][]float64
	if len(positions) > 0 {
		if err := json.Unmarshal(positions, &matrix); err != nil {
			matrix = nil
		}
	}
	rowAligned := spreadsheetPositions && len(matrix) == len(rows) && len(rows) > 0
	if rowAligned {
		for _, tuple := range matrix {
			if len(tuple) != 5 {
				rowAligned = false
				break
			}
		}
	}
	pairs := make([]qaPair, 0, len(rows))
	for i, cells := range rows {
		if delimiter != "" && len(cells) != 2 {
			if len(pairs) > 0 {
				pairs[len(pairs)-1].Answer += "\n" + strings.Join(cells, delimiter)
			}
			continue
		}
		var texts []string
		for _, cell := range cells {
			if cell != "" {
				texts = append(texts, cell)
			}
		}
		if len(texts) < 2 {
			continue
		}
		pair := qaPair{Question: texts[0], Answer: texts[1], RowNum: len(pairs)}
		if rowAligned {
			pair.RowNum = int(matrix[i][1]) - 1
			if encoded, err := json.Marshal([][]float64{matrix[i]}); err == nil {
				pair.Positions = encoded
			}
		}
		pairs = append(pairs, pair)
	}
	return pairs
}

func init() {
	MustRegisterChunker(ComponentNameQAChunker)
}

// A single page box cannot distinguish several pairs. Accept a row only
// when the source has one ordered box per pair and it contains the figure.
func qaFigureRow(rows [][]float64, figure schema.ChunkDoc) int {
	box, ok := firstPositionRow(lineRecord{pdfPositions: figure.PDFPositions, positions: figure.Positions})
	if !ok || box[4] <= box[3] || box[2] <= box[1] {
		return -1
	}
	match := -1
	for i, row := range rows {
		if i > 0 {
			prev := rows[i-1]
			if row[0] < prev[0] || row[0] == prev[0] && row[3] < prev[4] {
				return -1
			}
		}
		if box[0] == row[0] && box[1] >= row[1] && box[2] <= row[2] && box[3] >= row[3] && box[4] <= row[4] {
			match = i
		}
	}
	return match
}
