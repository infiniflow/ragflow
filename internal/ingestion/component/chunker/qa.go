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
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"
)

type qaChunkerParam struct {
	Lang string `json:"lang,omitempty"`
}

func (p *qaChunkerParam) Update(conf map[string]any) {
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
	return c.invoke(ctx, inputs)
}

// invoke extracts question-answer pairs from the decoded upstream payload.
func (c *QAChunkerComponent) invoke(_ context.Context, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		return emptyOutputs(), nil
	}
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}

	lang, _ := inputs["lang"].(string)
	qPrefix, aPrefix := "问题：", "回答："
	// The component's lang wins, else the dataset language (as Python's
	// qa.chunk(lang=...)); Chinese when neither is set.
	prefixLang := c.param.Lang
	if prefixLang == "" {
		prefixLang = lang
	}
	if strings.EqualFold(prefixLang, "english") {
		qPrefix, aPrefix = "Question: ", "Answer: "
	}

	fileType := upstream.FileType
	if strings.TrimSpace(fileType) == "" && isCSV(upstream.Name) {
		fileType = "csv"
	}
	qaPairs := extractQAJSON(schema.PickChunks(upstream.Chunks, upstream.JSONResult), fileType)

	chunks := make([]schema.ChunkDoc, 0, len(qaPairs))
	tok := tokenizer.New(lang)
	for _, pair := range qaPairs {
		question := pair.Question
		if pair.Labelled {
			// The accumulator keeps the label so a leading article survives
			// rmQAPrefix ("Answer: A mammal." -> "A mammal."). Strip it before
			// tokenizing so it never reaches content_ltks.
			question = rmQAPrefix(question)
		}
		contentLTKS, _ := tok.Tokenize(question)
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
		//
		// index), image id + coordinates carried from the source item.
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

	return chunkOutputs(chunks), nil
}

type qaPair struct {
	Question string
	Answer   string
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
	// Labelled marks a pair read from labelled prose across source items. Its
	// Question and Answer still carry the label that invoke strips once.
	Labelled bool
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

// rmQAPrefix mirrors rag/app/qa.py's rmPrefix: strip the cell first and only
// then remove a leading question/answer label. The table path hands over cells
// exactly as the parser read them, so a single leading space used to defeat the
// ^-anchored pattern and leave the label in place — the chunk then read
// "问题： Q: …" instead of "问题：…", duplicating the prefix the chunker adds.
func rmQAPrefix(txt string) string {
	return strings.TrimSpace(rmQAPrefixRe.ReplaceAllString(strings.TrimSpace(txt), ""))
}

func isCSV(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".csv")
}

// qaLabelRe reads the label that opens a line, using the same separator rules
// as rmQAPrefixRe so label recognition and label removal cannot drift apart:
// English labels need a colon or tab, while the Chinese labels also accept a
// space.
var qaLabelRe = regexp.MustCompile(`(?i)^(?:(问题|答案|回答|问|答)[\t:： ]+|(user|assistant|question|answer|q|a) *[\t:：][\t:： ]*)`)

// qaAnswerLabels names the labels that open an answer instead of a question.
// Every other label qaLabelRe matches opens a question.
var qaAnswerLabels = map[string]bool{
	"答案": true, "回答": true, "答": true,
	"a": true, "assistant": true, "answer": true,
}

// qaLabel returns the label that opens a line, or "" when the line is prose.
func qaLabel(line string) string {
	m := qaLabelRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return ""
	}
	if m[1] != "" {
		return m[1]
	}
	return m[2]
}

// qaLabeledAccumulator pairs labelled prose that no delimiter walker can read.
// A PDF parser emits one item per layout block, so a question and its answer
// arrive as separate items and every per-item extractor returns zero pairs.
// The accumulator holds the open question across items until the next question
// label or the end of the payload closes it. Prose before the first label and
// a question that never gets an answer stay out of the pair.
type qaLabeledAccumulator struct {
	question string
	answer   string
	answered bool
	image    string
	mediaRef *entity.MediaRef
	pdfBoxes []json.RawMessage
	boxes    []json.RawMessage
	sheet    string
	sheetIdx *int
}

// add consumes one item and returns the pairs it completed.
func (a *qaLabeledAccumulator) add(item schema.ChunkDoc) []qaPair {
	txt, _ := itemText(item)
	if strings.TrimSpace(txt) == "" {
		return nil
	}
	var pairs []qaPair
	for _, line := range strings.Split(txt, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		label := qaLabel(line)
		if label == "" {
			// An unlabelled line continues the answer that is open; with no
			// open question, or before its answer label, it is prose.
			if a.question != "" && a.answered {
				a.contribute(item)
				a.answer += "\n" + line
			}
			continue
		}
		if qaAnswerLabels[strings.ToLower(label)] {
			if a.question != "" {
				a.contribute(item)
				a.answer += "\n" + strings.TrimSpace(line)
				a.answered = true
			}
			continue
		}
		pairs = append(pairs, a.close()...)
		// Keep the label on the pair, like a delimited row keeps its first
		// cell; invoke strips it once with rmQAPrefix so a leading article
		// survives.
		a.question = strings.TrimSpace(line)
		a.answered = false
		a.contribute(item)
	}
	return pairs
}

// flush returns the pair still open once every item has been consumed.
func (a *qaLabeledAccumulator) flush() []qaPair { return a.close() }

// open reports whether an answer is still being collected, so an unlabelled
// block that follows one continues it instead of becoming a new row.
func (a *qaLabeledAccumulator) open() bool {
	return a.question != "" && a.answered
}

func (a *qaLabeledAccumulator) contribute(item schema.ChunkDoc) {
	if len(item.PDFPositions) > 0 {
		a.pdfBoxes = append(a.pdfBoxes, item.PDFPositions)
	}
	if len(item.Positions) > 0 {
		a.boxes = append(a.boxes, item.Positions)
	}
	if a.image == "" {
		a.image = item.Image
	}
	if a.mediaRef == nil {
		a.mediaRef = item.MediaRef
	}
	if a.sheet == "" {
		a.sheet = item.Sheet
	}
	if a.sheetIdx == nil {
		a.sheetIdx = item.SheetIndex
	}
}

func (a *qaLabeledAccumulator) close() []qaPair {
	answer := strings.TrimSpace(a.answer)
	// A label with no body behind it ("问题：" alone) is not a question: the
	// pair would chunk to an empty question once invoke strips the label.
	if rmQAPrefix(a.question) == "" || rmQAPrefix(answer) == "" {
		*a = qaLabeledAccumulator{}
		return nil
	}
	pair := qaPair{
		Question:     a.question,
		Answer:       answer,
		RowNum:       -1,
		Image:        a.image,
		MediaRef:     a.mediaRef,
		PDFPositions: mergeRawPositionMatrix(a.pdfBoxes...),
		Positions:    mergeRawPositionMatrix(a.boxes...),
		Sheet:        a.sheet,
		SheetIndex:   a.sheetIdx,
		Labelled:     true,
	}
	*a = qaLabeledAccumulator{}
	return []qaPair{pair}
}

// ---------------------------------------------------------------------------
// Markdown QA extraction
// ---------------------------------------------------------------------------

var mdHeading = regexp.MustCompile(`^(#*)`)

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
// that span multiple physical lines are parsed correctly (mirrors the
// fix in infiniflow/ragflow#16881)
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
// answer, mirroring Python's csv_pair_delimiter (rag/app/qa.py): TAB is the
// documented delimiter, but a file that reads as comma separated must keep
// reading with comma.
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

// looksLikeLabelledProse reports whether a block is Q&A prose rather than a
// delimited row. It runs ahead of the comma heuristic: "Answer: retrieval,
// generation." holds a comma but is one answer, not a two-field row. Explicit
// TAB rows and CSV files keep their own walkers.
func looksLikeLabelledProse(text, fileType string) bool {
	if isDelimitedBlock(text, fileType) || labelledRow(text) {
		return false
	}
	for _, line := range strings.Split(text, "\n") {
		if qaLabel(line) != "" {
			return true
		}
	}
	return false
}

// labelledRow reports whether the block opens as one two-cell row whose second
// cell starts with an answer label, e.g. "Question: first,Answer: one". The
// comma walker owns that shape, so neither the prose routing nor an open answer
// may absorb it.
func labelledRow(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if qaLabel(line) == "" {
			continue
		}
		cells := strings.SplitN(line, ",", 2)
		return len(cells) == 2 && qaAnswerLabels[strings.ToLower(qaLabel(strings.TrimSpace(cells[1])))]
	}
	return false
}

// isDelimitedBlock reports whether the block is shaped for the TAB or CSV
// walker, which own their own pairing.
func isDelimitedBlock(text, fileType string) bool {
	return strings.Contains(text, "\t") || strings.EqualFold(fileType, "csv")
}

// isFigureItem reports whether an item is a figure/caption rather than prose.
// Its caption must neither continue an open answer nor start a new pair.
func isFigureItem(item schema.ChunkDoc) bool {
	return itemDocType(item) == "image"
}

func extractQAJSON(items []schema.ChunkDoc, fileType string) []qaPair {
	var pairs []qaPair
	// Labelled prose is paired across items: a PDF parser emits one item per
	// layout block, so a question and its answer are separate items and no
	// per-item extractor can pair them.
	var labelled qaLabeledAccumulator
	strictCSV := strings.EqualFold(fileType, "csv")
	for _, item := range items {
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
		} else if isFigureItem(item) && !strings.Contains(txt, "\t") {
			// A figure caption is not prose: it must neither continue an open
			// answer nor start a pair. A TAB-delimited alt text is still a
			// self-contained pair and keeps the existing image-item behavior.
			continue
		} else if looksLikeLabelledProse(txt, fileType) || (labelled.open() && !isDelimitedBlock(txt, fileType) && !labelledRow(txt)) {
			pairs = append(pairs, labelled.add(item)...)
			continue
		} else {
			tmp = extractQAText(txt)
			if len(tmp) == 0 {
				// A delimited block keeps its own contract even when it
				// yields nothing: a single-field CSV record is not prose the
				// accumulator may pair across items.
				if !isDelimitedBlock(txt, fileType) {
					pairs = append(pairs, labelled.add(item)...)
				}
				continue
			}
		}
		// Close the open labelled pair before this item's own pairs, so the
		// output stays in reading order when a table or a delimited block
		// interrupts two prose blocks.
		pairs = append(pairs, labelled.flush()...)
		// Preserve the source item's image id and coordinates on each
		// extracted pair. A row-aligned positions matrix already gave each
		// pair its own tuple (R1: a row chunk must not carry the whole
		// table's matrix in positions[0]).
		for _, p := range tmp {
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
	return append(pairs, labelled.flush()...)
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
