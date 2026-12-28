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
//   - PDF            → labeled questions and answers across parser items
//   - Markdown (md)   → heading-based Q&A
//   - HTML table      → table-based Q&A (first two columns)
//   - JSON            → typed spreadsheet cells first; otherwise text sections
//     or the HTML-table fallback for parsers that emit table markup.
//
// Every Q&A pair becomes a single chunk whose text is
// "Question: {q}\tAnswer: {a}" (ingestion renames text to
// content_with_weight at the index boundary).
package chunker

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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

	lang, _ := inputs["lang"].(string)
	fileType := strings.TrimSpace(upstream.FileType)
	if fileType == "" {
		fileType = inferGeneralFileType(upstream)
	}
	refs := c.param.prepareBody(ctx, &upstream)
	items := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	pairs := extractQAJSON(items, fileType, refs)
	docs := c.qaChunks(pairs, lang)
	if refs {
		paired := docs
		docs = make([]schema.ChunkDoc, 0, len(paired))
		middle, consumed := labelledFigureSpans(items, pairs)
		first := 0
		for i, item := range items {
			if consumed[i] {
				continue
			}
			end := first
			for end < len(pairs) && pairs[end].source == i {
				end++
			}
			if end-first == 1 && pairs[first].answerSource > i {
				attachLabelledFigures(&paired[first], items, pairs[first], middle[i])
				docs = append(docs, paired[first])
				first = end
				continue
			}
			if isDocumentFigure(item) {
				docs = append(docs, item)
			}
			var trailing []schema.ChunkDoc
			for _, fig := range item.Figures {
				owner := 0
				if end-first != 1 {
					owner = -1
					if rows := parser.PDFPositionRowsFromJSON(item.PDFPositions); len(rows) == end-first {
						owner = qaFigureRow(rows, *fig.Source)
					}
				}
				if parent, _ := fig.Source.StringField("parent_table_id"); owner < 0 || parent != "" {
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
					// Anchor in the parsed field, independent of the source separator
					// and of the localized labels added by qaChunks.
					pair := pairs[first]
					answer := rmQAPrefix(pair.Answer)
					start := strings.LastIndex(item.Text, answer)
					if start >= 0 && fig.Offset >= visibleLength(item.Text[:start]) {
						fig.Offset += visibleLength(doc.Text) - visibleLength(answer) - visibleLength(item.Text[:start])
					} else {
						question := rmQAPrefix(pair.Question)
						rendered, _, _ := strings.Cut(doc.Text, "\t")
						if start := strings.Index(item.Text, question); start >= 0 {
							fig.Offset += visibleLength(rendered) - visibleLength(question) - visibleLength(item.Text[:start])
						}
					}
					fig.Offset = max(0, fig.Offset)
					doc.Figures = append(doc.Figures, fig)
				} else {
					appendFigure(doc, fig)
				}
			}
			docs = append(docs, paired[first:end]...)
			docs = append(docs, trailing...)
			first = end
		}
	}
	return chunkOutputs(docs), nil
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
	source       int
	answerSource int // separate answer item, zero for a single record
	Question     string
	Answer       string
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

// A new question, table or unrelated paragraph stops the search. Figures
// belonging to an unanswered question remain available as standalone images.
func labelledPDFPair(items []schema.ChunkDoc, start int) (qaPair, bool) {
	q := items[start]
	if !hasQALabel(q, true) {
		return qaPair{}, false
	}
	for j := start + 1; j < len(items); j++ {
		a := items[j]
		if isDocumentFigure(a) {
			if parent, _ := a.StringField("parent_table_id"); parent != "" {
				break
			}
			continue
		}
		if !hasQALabel(a, false) {
			break
		}
		return qaPair{
			source: start, answerSource: j, RowNum: -1,
			Question: strings.TrimSpace(q.Text), Answer: strings.TrimSpace(a.Text),
			Positions:    mergeRawPositionMatrix(q.Positions, a.Positions),
			PDFPositions: mergePDFSourcePositions([]json.RawMessage{q.PDFPositions, a.PDFPositions}),
		}, true
	}
	return qaPair{}, false
}

func hasQALabel(item schema.ChunkDoc, question bool) bool {
	text := strings.TrimSpace(item.Text)
	if itemDocType(item) != "text" || item.TableData != nil || strings.Contains(text, "\t") {
		return false
	}
	// Parser line wraps belong to the field, but another label starts a new record.
	_, rest, _ := strings.Cut(text, "\n")
	for line := range strings.SplitSeq(rest, "\n") {
		if rmQAPrefixRe.MatchString(strings.TrimSpace(line)) {
			return false
		}
	}
	prefix := rmQAPrefixRe.FindString(text)
	if prefix == "" || len(prefix) == len(text) {
		return false
	}
	isQuestion := false
	switch strings.ToLower(strings.TrimRight(prefix, " :：")) {
	case "q", "question", "user", "问题", "问":
		isQuestion = true
	}
	if isQuestion != question {
		return false
	}
	left, right, comma := strings.Cut(text[len(prefix):], ",")
	if !comma {
		return true
	}
	value := strings.TrimSpace(right)
	if rmQAPrefixRe.MatchString(value) {
		return false
	}
	// Use the same CSV reader as fallback extraction so quoted commas and
	// newlines remain part of one field, even on the answer side.
	records := extractQAText(text)
	if len(records) == 0 || value == "" {
		return true
	}
	if strings.HasPrefix(value, "\"") {
		return false
	}
	if len(records) > 1 {
		return wrappedQAProse(text)
	}
	if !question {
		return true
	}
	// Prefer a complete key/value row unless the comma introduces a
	// continuation ("Ready?, what next" or "Compare red, green").
	next, _ := utf8.DecodeRuneInString(value)
	if unicode.Is(unicode.Han, next) {
		return strings.HasSuffix(value, "？")
	}
	return right != value && unicode.IsLower(next) &&
		(strings.ContainsAny(left, " \n?？") || strings.HasSuffix(value, "?"))
}

// Wrapped instructions such as "First, retrieve the documents." and
// "Then, generate the answer." also parse as two-column CSV. Require
// evidence of a sentence on every line before overriding those records.
func wrappedQAProse(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		_, right, ok := strings.Cut(line, ",")
		value := strings.TrimSpace(right)
		next, _ := utf8.DecodeRuneInString(value)
		if !ok || right == value || !unicode.IsLower(next) || !strings.Contains(value, " ") ||
			strings.TrimRight(value, ".!?。！？") == value {
			return false
		}
	}
	return true
}

// Some parsers emit all images after the text. Use PDF reading order only
// to place unassigned figures, without changing which text blocks pair.
func labelledFigureSpans(items []schema.ChunkDoc, pairs []qaPair) (map[int][]int, map[int]bool) {
	answers := make(map[int]int)
	consumed := make(map[int]bool)
	for _, pair := range pairs {
		if pair.answerSource > pair.source {
			answers[pair.source] = pair.answerSource
			consumed[pair.answerSource] = true
		}
	}
	if len(answers) == 0 {
		return nil, nil
	}
	if !slices.ContainsFunc(items, isDocumentFigure) {
		return nil, consumed
	}
	middle := make(map[int][]int)
	order := pdfReadingOrder(items)
	prev := -1
	for pos, index := range order {
		if isDocumentFigure(items[index]) {
			if parent, _ := items[index].StringField("parent_table_id"); parent == "" {
				continue
			}
		}
		// Only claim a run bounded by the exact question and its answer.
		if prev >= 0 && pos > prev+1 {
			question := order[prev]
			if answer, ok := answers[question]; ok && answer == index {
				middle[question] = order[prev+1 : pos]
				for _, figure := range middle[question] {
					consumed[figure] = true
				}
			}
		}
		prev = pos
	}
	return middle, consumed
}

func attachLabelledFigures(doc *schema.ChunkDoc, items []schema.ChunkDoc, pair qaPair, middle []int) {
	question, _, _ := strings.Cut(doc.Text, "\t")
	between := visibleLength(question)
	for i, source := range [...]int{pair.source, pair.answerSource} {
		item := items[source]
		if i == 1 {
			for _, index := range middle {
				doc.Figures = append(doc.Figures, schema.ChunkFigure{Source: &items[index], Index: index, Offset: between})
			}
		}
		for _, fig := range item.Figures {
			if !fig.Leading && fig.Source.Fields["text_offset"] != nil {
				// Replace the source label and padding with the rendered prefix.
				content := rmQAPrefix(item.Text)
				start := strings.LastIndex(item.Text, content)
				end := between
				if i > 0 {
					end = visibleLength(doc.Text)
				}
				if start >= 0 {
					offset := fig.Offset - visibleLength(item.Text[:start])
					length := visibleLength(content)
					fig.Offset = end - length + min(length, max(0, offset))
					doc.Figures = append(doc.Figures, fig)
					continue
				}
			}
			if i > 0 && !fig.Leading {
				appendFigure(doc, fig)
				continue
			}
			if i > 0 || !fig.Leading {
				fig.Leading = false
				fig.Offset = between
			}
			doc.Figures = append(doc.Figures, fig)
		}
	}
}

func extractQAJSON(items []schema.ChunkDoc, fileType string, references bool) []qaPair {
	var pairs []qaPair
	strictCSV := strings.EqualFold(fileType, "csv")
	pdf := strings.EqualFold(fileType, "pdf")
	consumedAnswer := -1
	for i := 0; i < len(items); i++ {
		item := items[i]
		if i == consumedAnswer || (references && isDocumentFigure(item)) {
			continue
		}
		if pdf {
			if pair, ok := labelledPDFPair(items, i); ok {
				pairs = append(pairs, pair)
				// Standard mode still extracts delimited records from intervening images.
				consumedAnswer = pair.answerSource
				continue
			}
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
			tmp = qaPairsFromRows(rows, strictCSV, item.Positions, item.SheetIndex != nil || item.Sheet != "")
		} else {
			tmp = extractQAText(txt)
		}
		// Preserve the source item's image id and coordinates on each
		// extracted pair. A row-aligned positions matrix already gave each
		// pair its own tuple (R1: a row chunk must not carry the whole
		// table's matrix in positions[0]).
		for _, p := range tmp {
			p.source = i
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
	return pairs
}

// extractQATable turns table markup from an HTML payload into Q&A pairs: the
// JSON dispatch routes on the same walker, so both paths share
// qaPairsFromRows. These items carry no positions payload of their own.

// qaPairsFromRows builds the pairs of one table: the first two non-empty
// cells of a row become the question and the answer. strictPairs is the CSV
// contract and requires a row to have exactly two cells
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
func qaPairsFromRows(rows [][]string, strictPairs bool, positions json.RawMessage, spreadsheetPositions bool) []qaPair {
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
		// requires exactly two fields for CSV pairs
		if strictPairs && len(cells) != 2 {
			if len(pairs) > 0 {
				pairs[len(pairs)-1].Answer += "\n" + strings.Join(cells, ",")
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
