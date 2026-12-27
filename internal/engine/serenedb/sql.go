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

package serenedb

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const runSQLDefaultLimit = 1024

type runSQLToken struct {
	text  string
	word  bool
	start int
}

var runSQLMutationWords = map[string]struct{}{
	"ALTER": {}, "ANALYZE": {}, "BEGIN": {}, "CALL": {}, "CHECKPOINT": {}, "CLUSTER": {}, "COMMENT": {},
	"COMMIT": {}, "COPY": {}, "CREATE": {}, "DEALLOCATE": {}, "DELETE": {}, "DISCARD": {}, "DO": {},
	"DROP": {}, "EXECUTE": {}, "EXPORT": {}, "GRANT": {}, "IMPORT": {}, "INSERT": {}, "INTO": {}, "LISTEN": {},
	"LOCK": {}, "MERGE": {}, "NOTIFY": {}, "PREPARE": {}, "REASSIGN": {}, "REINDEX": {}, "RELEASE": {},
	"REFRESH": {}, "RESET": {}, "REVOKE": {}, "ROLLBACK": {}, "SAVEPOINT": {}, "SET": {}, "START": {},
	"TRUNCATE": {}, "UNLISTEN": {}, "UPDATE": {}, "VACUUM": {},
}

// scanRunSQLTokens separates SQL words from quoted strings, quoted identifiers,
// and comments so command checks cannot be hidden in comments or string values.
func scanRunSQLTokens(sqlText string) ([]runSQLToken, error) {
	tokens := make([]runSQLToken, 0, len(sqlText)/4)
	for i := 0; i < len(sqlText); {
		c := sqlText[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
			i++
			continue
		}
		if c == '-' && i+1 < len(sqlText) && sqlText[i+1] == '-' {
			i += 2
			for i < len(sqlText) && sqlText[i] != '\n' && sqlText[i] != '\r' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*' {
			commentStart, depth := i, 1
			i += 2
			for i < len(sqlText) && depth > 0 {
				switch {
				case i+1 < len(sqlText) && sqlText[i] == '/' && sqlText[i+1] == '*':
					depth++
					i += 2
				case i+1 < len(sqlText) && sqlText[i] == '*' && sqlText[i+1] == '/':
					depth--
					i += 2
				default:
					i++
				}
			}
			if depth != 0 {
				return nil, fmt.Errorf("unterminated SQL comment at byte %d", commentStart)
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote, start := c, i
			backslashEscapes := quote == '\'' && i > 0 && (sqlText[i-1] == 'e' || sqlText[i-1] == 'E') &&
				(i == 1 || !isRunSQLWordByte(sqlText[i-2]))
			i++
			closed := false
			for i < len(sqlText) {
				if sqlText[i] == '\\' && i+1 < len(sqlText) {
					if backslashEscapes {
						i += 2
						continue
					}
					// Plain-string escaping depends on standard_conforming_strings; reject
					// ambiguous quote escapes rather than guessing the server setting.
					if quote == '\'' && sqlText[i+1] == '\'' {
						return nil, fmt.Errorf("ambiguous backslash escape in SQL string at byte %d", i)
					}
				}
				if sqlText[i] != quote {
					i++
					continue
				}
				if i+1 < len(sqlText) && sqlText[i+1] == quote {
					i += 2
					continue
				}
				i++
				closed = true
				break
			}
			if !closed {
				return nil, fmt.Errorf("unterminated SQL quote at byte %d", start)
			}
			tokens = append(tokens, runSQLToken{start: start})
			continue
		}
		if c == '$' {
			if delimiter, ok := runSQLDollarQuoteDelimiter(sqlText, i); ok {
				bodyStart := i + len(delimiter)
				closeOffset := strings.Index(sqlText[bodyStart:], delimiter)
				if closeOffset < 0 {
					return nil, fmt.Errorf("unterminated SQL dollar quote at byte %d", i)
				}
				i = bodyStart + closeOffset + len(delimiter)
				tokens = append(tokens, runSQLToken{start: bodyStart - len(delimiter)})
				continue
			}
		}
		if isRunSQLWordStart(c) {
			start := i
			i++
			for i < len(sqlText) && isRunSQLWordByte(sqlText[i]) {
				i++
			}
			tokens = append(tokens, runSQLToken{text: strings.ToUpper(sqlText[start:i]), word: true, start: start})
			continue
		}
		tokens = append(tokens, runSQLToken{text: string(c), start: i})
		i++
	}
	return tokens, nil
}

func runSQLDollarQuoteDelimiter(sqlText string, start int) (string, bool) {
	i := start + 1
	if i < len(sqlText) && sqlText[i] == '$' {
		return "$$", true
	}
	if i >= len(sqlText) || !isRunSQLWordStart(sqlText[i]) {
		return "", false
	}
	for i < len(sqlText) && (isRunSQLWordStart(sqlText[i]) || sqlText[i] >= '0' && sqlText[i] <= '9') {
		i++
	}
	if i >= len(sqlText) || sqlText[i] != '$' {
		return "", false
	}
	return sqlText[start : i+1], true
}

func isRunSQLWordStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isRunSQLWordByte(c byte) bool {
	return isRunSQLWordStart(c) || c >= '0' && c <= '9' || c == '$'
}

func scanBoundRunSQL(sqlText string) (string, []runSQLToken, error) {
	txt := strings.TrimSpace(sqlText)
	tokens, err := scanRunSQLTokens(txt)
	if err != nil {
		return "", nil, err
	}
	if len(tokens) == 0 {
		return "", nil, fmt.Errorf("only read-only SELECT statements are allowed")
	}
	if last := tokens[len(tokens)-1]; last.text == ";" {
		txt = strings.TrimSpace(txt[:last.start])
		tokens = tokens[:len(tokens)-1]
	}
	return txt, tokens, nil
}

func runSQLStartsWithSelect(tokens []runSQLToken) bool {
	if len(tokens) == 0 || !tokens[0].word {
		return false
	}
	return tokens[0].text == "SELECT" || tokens[0].text == "WITH"
}

func validateBoundRunSQLTokens(tokens []runSQLToken) error {
	for _, token := range tokens {
		if token.text == ";" {
			return fmt.Errorf("multiple SQL statements are not allowed")
		}
	}
	if !runSQLStartsWithSelect(tokens) {
		return fmt.Errorf("only read-only SELECT statements are allowed")
	}
	for _, token := range tokens {
		if !token.word {
			continue
		}
		if _, mutating := runSQLMutationWords[token.text]; mutating {
			return fmt.Errorf("only read-only SELECT statements are allowed")
		}
	}
	return nil
}

func prepareBoundRunSQL(sqlText string) (string, []runSQLToken, error) {
	txt, tokens, err := scanBoundRunSQL(sqlText)
	if err != nil {
		return "", nil, err
	}
	if err := validateBoundRunSQLTokens(tokens); err != nil {
		return "", nil, err
	}
	return txt, tokens, nil
}

// boundRunSQL accepts one read-only SELECT statement, including SELECT CTEs,
// and appends a default row limit when the query has none. The lexical checks
// deliberately reject command keywords anywhere outside quoted data, which
// also blocks data-modifying CTEs.
func boundRunSQL(sqlText string, limit int) (string, error) {
	txt, tokens, err := prepareBoundRunSQL(sqlText)
	if err != nil {
		return "", err
	}
	if limit <= 0 {
		return txt, nil
	}
	idx := runSQLTopLevelLimitIndex(tokens)
	if idx < 0 {
		fetchFound, fetchUnsupported := runSQLTopLevelFetchLimit(tokens)
		if fetchUnsupported {
			return "", fmt.Errorf("unsupported FETCH expression")
		}
		if !fetchFound {
			return fmt.Sprintf("%s\nLIMIT %d", txt, limit), nil
		}
		return txt, nil
	}
	return boundRunSQLExistingLimit(txt, tokens, idx, limit)
}

func boundRunSQLExistingLimit(txt string, tokens []runSQLToken, idx, limit int) (string, error) {
	if runSQLLimitIsAllOrNull(tokens, idx) {
		return boundRunSQLReplaceUnbounded(txt, tokens, idx, limit)
	}
	end, ok := parseRunSQLLimitExpr(tokens, idx+1)
	if !ok || (end < len(tokens) && !runSQLLimitClauseFollower(tokens[end])) {
		return "", fmt.Errorf("unsupported LIMIT expression")
	}
	return txt, nil
}

func runSQLLimitIsAllOrNull(tokens []runSQLToken, idx int) bool {
	if idx+1 >= len(tokens) {
		return false
	}
	next := tokens[idx+1]
	return next.word && (next.text == "ALL" || next.text == "NULL")
}

func boundRunSQLReplaceUnbounded(txt string, tokens []runSQLToken, idx, limit int) (string, error) {
	if after := idx + 2; after < len(tokens) && !runSQLLimitClauseFollower(tokens[after]) {
		return "", fmt.Errorf("unsupported LIMIT expression")
	}
	next := tokens[idx+1]
	return fmt.Sprintf("%sLIMIT %d%s", txt[:tokens[idx].start], limit, txt[next.start+len(next.text):]), nil
}

var runSQLClauseBlockedPredecessors = map[string]struct{}{
	"AS": {}, "SELECT": {}, "FROM": {}, "WHERE": {}, "AND": {}, "OR": {}, "NOT": {},
	"ON": {}, "HAVING": {}, "BY": {}, "WHEN": {}, "THEN": {}, "ELSE": {}, "CASE": {},
	"WITH": {}, "WINDOW": {}, "UNION": {}, "INTERSECT": {}, "EXCEPT": {},
	"LIKE": {}, "ILIKE": {}, "SIMILAR": {}, "IS": {}, "IN": {},
	"ANY": {}, "SOME": {}, "ALL": {}, "DISTINCT": {},
	"LATERAL": {}, "ORDER": {}, "GROUP": {},
	"JOIN": {}, "LEFT": {}, "RIGHT": {}, "INNER": {}, "OUTER": {}, "CROSS": {}, "FULL": {},
	"NATURAL": {}, "USING": {}, "TABLE": {}, "COLLATE": {}, "TO": {},
	"OFFSET": {}, "TABLESAMPLE": {},
}

func runSQLIsClauseStopWord(word string) bool {
	_, blocked := runSQLClauseBlockedPredecessors[word]
	return blocked
}

var runSQLFixedContextWords = map[string]struct{}{
	"AS": {}, "FROM": {}, "JOIN": {}, "ON": {}, "USING": {},
	"SELECT": {}, "WHERE": {}, "AND": {}, "OR": {}, "NOT": {}, "HAVING": {},
	"WHEN": {}, "THEN": {}, "ELSE": {}, "LIKE": {}, "ILIKE": {}, "IN": {},
	"IS": {}, "TO": {}, "DISTINCT": {}, "LATERAL": {},
	"TABLE": {}, "WITH": {}, "UNION": {}, "EXCEPT": {}, "INTERSECT": {},
	"CASE": {},
}

func runSQLWordActsAsKeyword(tokens []runSQLToken, idx int) bool {
	if idx < 0 || idx >= len(tokens) || !tokens[idx].word {
		return false
	}
	word := tokens[idx].text
	if _, fixed := runSQLFixedContextWords[word]; fixed {
		return true
	}
	switch word {
	case "BY":
		return runSQLPredecessorIsClauseBy(tokens, idx)
	case "ZONE":
		return idx >= 2 && tokens[idx-1].word && tokens[idx-1].text == "TIME" && tokens[idx-2].word && tokens[idx-2].text == "AT"
	case "ESCAPE", "QUALIFY", "OVER", "FILTER", "AT", "BETWEEN":
		if runSQLDynamicWordIsAlias(tokens, idx, word) {
			return false
		}
		return runSQLPreviousTokenEndsExpression(tokens, idx-1)
	}
	return false
}

func runSQLPreviousTokenEndsExpression(tokens []runSQLToken, idx int) bool {
	if idx < 0 {
		return false
	}
	token := tokens[idx]
	if token.word {
		return !runSQLWordActsAsKeyword(tokens, idx)
	}
	switch token.text {
	case "", ")", "]":
		return true
	case "?":
		return runSQLQuestionMarkIsPlaceholder(tokens, idx)
	case ".":
		return idx > 0 && isRunSQLDigitToken(tokens[idx-1])
	}
	return false
}

func runSQLPredecessorIsIdentifierContext(tokens []runSQLToken, idx int, word string) bool {
	if idx <= 0 {
		return false
	}
	if runSQLDynamicWordIsAlias(tokens, idx, word) {
		return true
	}
	prev := tokens[idx-1]
	if prev.word {
		return runSQLWordActsAsKeyword(tokens, idx-1)
	}
	if prev.text == ")" {
		if runSQLCloseParenFollowsKeyword(tokens, idx-1, "OPERATOR") {
			return true
		}
		if word == "ESCAPE" && runSQLCloseParenIsLikePattern(tokens, idx-1) {
			return false
		}
		return word != "QUALIFY"
	}
	if prev.text == "?" {
		return !runSQLQuestionMarkIsPlaceholder(tokens, idx-1)
	}
	if prev.text == "." {
		return !(idx >= 2 && isRunSQLDigitToken(tokens[idx-2]))
	}
	switch prev.text {
	case "=", "<", ">", "!", "|", "+", "-", "*", "/", "%", ",", "(", "[", "&", "^", "~", "@":
		return true
	}
	return false
}

func runSQLDynamicWordIsAlias(tokens []runSQLToken, idx int, word string) bool {
	if idx <= 0 {
		return false
	}
	if word == "QUALIFY" && !runSQLSimpleBoundAfter(tokens, idx) && !runSQLQualifyAliasFallback(tokens, idx) {
		return false
	}
	prev := tokens[idx-1]
	if prev.word {
		if prev.text == "AS" {
			return true
		}
		if runSQLIsClauseStopWord(prev.text) {
			return false
		}
		return runSQLAliasFollowsExpr(tokens, idx-1)
	}
	if prev.text == ")" {
		return runSQLCloseParenFollowsKeyword(tokens, idx-1, "OPERATOR") || runSQLAliasFollowsExpr(tokens, idx-1)
	}
	if prev.text == "]" || prev.text == "" || prev.text == "." || isRunSQLDigitToken(prev) {
		return runSQLAliasFollowsExpr(tokens, idx-1)
	}
	return false
}

func runSQLQualifyAliasFallback(tokens []runSQLToken, idx int) bool {
	prev := tokens[idx-1]
	literal := isRunSQLDigitToken(prev) || prev.text == "" || prev.text == "]" || prev.text == "."
	if !literal && prev.word && idx >= 2 && isRunSQLDigitToken(tokens[idx-2]) {
		literal = tokens[idx-2].start+1 == prev.start
	}
	if !literal {
		return false
	}
	return runSQLSelectListAliasExpr(tokens, idx-1)
}

func runSQLSimpleBoundAfter(tokens []runSQLToken, idx int) bool {
	if idx+1 >= len(tokens) || !tokens[idx+1].word {
		return false
	}
	switch tokens[idx+1].text {
	case "LIMIT":
		return runSQLLimitBoundAfter(tokens, idx+1)
	case "FETCH":
		if idx+3 >= len(tokens) || !tokens[idx+2].word {
			return false
		}
		if tokens[idx+2].text != "FIRST" && tokens[idx+2].text != "NEXT" {
			return false
		}
		return runSQLFetchLimitHasBound(tokens, idx+3)
	}
	return false
}

func runSQLLimitBoundAfter(tokens []runSQLToken, limitIdx int) bool {
	if limitIdx+1 >= len(tokens) {
		return false
	}
	next := tokens[limitIdx+1]
	if next.word && (next.text == "ALL" || next.text == "NULL") {
		return runSQLLimitClauseEnd(tokens, limitIdx+2)
	}
	if !runSQLBoundStartAllowed(tokens, limitIdx) {
		return false
	}
	end, ok := parseRunSQLLimitExpr(tokens, limitIdx+1)
	return ok && runSQLLimitClauseEnd(tokens, end)
}

func runSQLBoundStartAllowed(tokens []runSQLToken, limitIdx int) bool {
	next := tokens[limitIdx+1]
	if next.word {
		return next.text == "ABS" || next.text == "COALESCE"
	}
	switch next.text {
	case "(":
		return next.start != tokens[limitIdx].start+len(tokens[limitIdx].text)
	case "+", "-":
		return limitIdx+2 < len(tokens) && next.start+len(next.text) == tokens[limitIdx+2].start
	}
	return isRunSQLDigitToken(next)
}

func runSQLLimitClauseEnd(tokens []runSQLToken, idx int) bool {
	return idx == len(tokens) || runSQLLimitClauseFollower(tokens[idx])
}

func runSQLMatchingOpenParen(tokens []runSQLToken, closeIdx int) int {
	return runSQLMatchingDelimiter(tokens, closeIdx, "(", ")")
}

func runSQLMatchingDelimiter(tokens []runSQLToken, closeIdx int, openDelim, closeDelim string) int {
	depth := 0
	for j := closeIdx; j >= 0; j-- {
		if tokens[j].text == closeDelim {
			depth++
		}
		if tokens[j].text == openDelim {
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func runSQLAliasDepthStep(tk runSQLToken, depth *int) (handled, valid bool) {
	if tk.text == ")" || tk.text == "]" {
		*depth = *depth + 1
		return true, true
	}
	if tk.text == "(" || tk.text == "[" {
		if *depth == 0 {
			return true, false
		}
		*depth = *depth - 1
		return true, true
	}
	return false, true
}

func runSQLAliasCaseStep(tk runSQLToken, caseDepth *int) (handled, valid bool) {
	if tk.word && tk.text == "END" {
		*caseDepth = *caseDepth + 1
		return true, true
	}
	if tk.word && tk.text == "CASE" {
		if *caseDepth == 0 {
			return true, false
		}
		*caseDepth = *caseDepth - 1
		return true, true
	}
	return false, true
}

func runSQLAliasWordBoundary(tokens []runSQLToken, j int) (stop, allowed bool) {
	switch tokens[j].text {
	case "SELECT", "FROM", "JOIN", "LATERAL":
		return true, true
	case "WHERE", "GROUP", "ORDER", "HAVING", "LIMIT", "OFFSET", "FETCH", "ON", "USING", "UNION", "INTERSECT", "EXCEPT", "WINDOW", "QUALIFY", "SET", "VALUES", "RETURNING", "WITH", "TABLESAMPLE", "LIKE", "ILIKE", "SIMILAR", "ESCAPE":
		if runSQLStopWordIsIdentifier(tokens, j) {
			return false, false
		}
		return true, false
	}
	return false, false
}

func runSQLStopWordIsIdentifier(tokens []runSQLToken, idx int) bool {
	if idx <= 0 {
		return false
	}
	prev := tokens[idx-1]
	if prev.word {
		switch prev.text {
		case "FROM", "JOIN", "LATERAL", "ONLY", "SELECT", "AS", "DISTINCT":
			return true
		}
		return false
	}
	switch prev.text {
	case ".", ",", "(", "[", "=", "<", ">", "!", "|", "+", "-", "*", "/", "%", "&", "^", "~", "@", "?", ":":
		return true
	}
	return false
}

func runSQLAliasFollowsExpr(tokens []runSQLToken, endIdx int) bool {
	return runSQLBackwardExprContext(tokens, endIdx, true)
}

func runSQLSelectListAliasExpr(tokens []runSQLToken, endIdx int) bool {
	return runSQLBackwardExprContext(tokens, endIdx, false)
}

func runSQLBackwardExprContext(tokens []runSQLToken, endIdx int, allowFrom bool) bool {
	depth, caseDepth := 0, 0
	for j := endIdx; j >= 0; j-- {
		tk := tokens[j]
		if handled, ok := runSQLAliasDepthStep(tk, &depth); handled {
			if !ok {
				return false
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if handled, ok := runSQLAliasCaseStep(tk, &caseDepth); handled {
			if !ok {
				return false
			}
			continue
		}
		if caseDepth > 0 {
			continue
		}
		if tk.text == "," {
			if allowFrom {
				return true
			}
			continue
		}
		if !tk.word {
			continue
		}
		if stop, allowed := runSQLAliasWordBoundary(tokens, j); stop {
			if !allowed {
				return false
			}
			if allowFrom {
				return true
			}
			return tk.text == "SELECT"
		}
	}
	return false
}

const (
	runSQLPatternNone = iota
	runSQLPatternLike
	runSQLPatternBoundary
)

func runSQLBackwardPatternContext(tokens []runSQLToken, start int) int {
	depth := 0
	for j := start; j >= 0; j-- {
		tk := tokens[j]
		if tk.text == ")" {
			depth++
			continue
		}
		if tk.text == "(" {
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if tk.text == "," {
			return runSQLPatternBoundary
		}
		if !tk.word {
			continue
		}
		switch tk.text {
		case "LIKE", "ILIKE", "SIMILAR":
			return runSQLPatternLike
		case "WHERE", "AND", "OR", "ON", "HAVING", "WHEN", "THEN", "ELSE", "SELECT", "FROM", "JOIN", "QUALIFY", "BY", "CASE", "UNION", "INTERSECT", "EXCEPT", "LIMIT", "OFFSET", "FETCH", "WINDOW", "OVER", "FILTER":
			return runSQLPatternBoundary
		}
	}
	return runSQLPatternNone
}

func runSQLCloseParenIsLikePattern(tokens []runSQLToken, closeIdx int) bool {
	open := runSQLMatchingOpenParen(tokens, closeIdx)
	if open < 0 {
		return false
	}
	return runSQLBackwardPatternContext(tokens, open-1) == runSQLPatternLike
}

func runSQLQuestionMarkIsPlaceholder(tokens []runSQLToken, qIdx int) bool {
	if qIdx <= 0 {
		return false
	}
	return runSQLBackwardPatternContext(tokens, qIdx-1) == runSQLPatternLike
}

func runSQLPredecessorIsClauseBy(tokens []runSQLToken, idx int) bool {
	if idx <= 0 || !tokens[idx-1].word {
		return false
	}
	switch tokens[idx-1].text {
	case "ORDER", "GROUP", "PARTITION":
		return true
	}
	return false
}

func runSQLPredecessorIsClauseAll(tokens []runSQLToken, idx int) bool {
	if idx < 2 || !tokens[idx-1].word || tokens[idx-1].text != "BY" {
		return false
	}
	prev := tokens[idx-2]
	return prev.word && (prev.text == "ORDER" || prev.text == "GROUP")
}

func runSQLCloseParenFollowsKeyword(tokens []runSQLToken, closeIdx int, keyword string) bool {
	depth := 0
	for j := closeIdx; j >= 0; j-- {
		switch tokens[j].text {
		case ")":
			depth++
		case "(":
			depth--
			if depth == 0 {
				if j == 0 || !tokens[j-1].word || tokens[j-1].text != keyword {
					return false
				}
				if j >= 2 && tokens[j-2].text == "." {
					return j >= 3 && isRunSQLDigitToken(tokens[j-3])
				}
				return true
			}
		}
	}
	return false
}

func runSQLClausePredecessorAllowsKeyword(tokens []runSQLToken, i int) bool {
	if i <= 0 {
		return false
	}
	prev := tokens[i-1]
	if prev.text == "." {
		return i >= 2 && isRunSQLDigitToken(tokens[i-2])
	}
	if prev.word {
		switch prev.text {
		case "BY":
			return !runSQLPredecessorIsClauseBy(tokens, i-1)
		case "ALL":
			return runSQLPredecessorIsClauseAll(tokens, i-1)
		case "ESCAPE", "ZONE", "QUALIFY":
			return runSQLPredecessorIsIdentifierContext(tokens, i-1, prev.text)
		}
		return !runSQLIsClauseStopWord(prev.text)
	}
	if prev.text == ")" && runSQLCloseParenFollowsKeyword(tokens, i-1, "OPERATOR") {
		return false
	}
	if isRunSQLDigitToken(prev) {
		return true
	}
	switch prev.text {
	case "", ")", "]", "?":
		return true
	}
	return false
}

func isRunSQLDigitToken(token runSQLToken) bool {
	return !token.word && len(token.text) == 1 && token.text[0] >= '0' && token.text[0] <= '9'
}

func runSQLLimitAliasWordAllowed(word string) bool {
	if word == "NULL" || word == "TRUE" || word == "FALSE" {
		return false
	}
	return !runSQLIsClauseStopWord(word)
}

func runSQLLimitAliasCall(tokens []runSQLToken, i int) bool {
	if i+2 >= len(tokens) || tokens[i+1].text != "(" {
		return false
	}
	j := i + 2
	for {
		if j >= len(tokens) || !tokens[j].word || !runSQLLimitAliasWordAllowed(tokens[j].text) {
			return false
		}
		j++
		if j >= len(tokens) {
			return false
		}
		if tokens[j].text == ")" {
			return true
		}
		if tokens[j].text != "," {
			return false
		}
		j++
	}
}

func parseRunSQLLimitExpr(tokens []runSQLToken, pos int) (int, bool) {
	return parseRunSQLLimitSum(tokens, pos)
}

func parseRunSQLLimitSum(tokens []runSQLToken, pos int) (int, bool) {
	pos, ok := parseRunSQLLimitTerm(tokens, pos)
	if !ok {
		return 0, false
	}
	for pos < len(tokens) && (tokens[pos].text == "+" || tokens[pos].text == "-") {
		pos, ok = parseRunSQLLimitTerm(tokens, pos+1)
		if !ok {
			return 0, false
		}
	}
	return pos, true
}

func parseRunSQLLimitTerm(tokens []runSQLToken, pos int) (int, bool) {
	pos, ok := parseRunSQLLimitUnary(tokens, pos)
	if !ok {
		return 0, false
	}
	for pos < len(tokens) && (tokens[pos].text == "*" || tokens[pos].text == "/" || tokens[pos].text == "%") {
		pos, ok = parseRunSQLLimitUnary(tokens, pos+1)
		if !ok {
			return 0, false
		}
	}
	return pos, true
}

func parseRunSQLLimitUnary(tokens []runSQLToken, pos int) (int, bool) {
	for pos < len(tokens) && (tokens[pos].text == "+" || tokens[pos].text == "-") {
		pos++
	}
	return parseRunSQLLimitPrimary(tokens, pos)
}

func parseRunSQLLimitPrimary(tokens []runSQLToken, pos int) (int, bool) {
	if pos >= len(tokens) {
		return 0, false
	}
	token := tokens[pos]
	if isRunSQLDigitToken(token) {
		return parseRunSQLLimitInteger(tokens, pos)
	}
	if token.text == "(" {
		return parseRunSQLLimitParen(tokens, pos)
	}
	if token.word && (token.text == "ABS" || token.text == "COALESCE") {
		return parseRunSQLLimitCall(tokens, pos)
	}
	return 0, false
}

func scanRunSQLIntegerDigits(tokens []runSQLToken, start int) (int, int, bool) {
	if start >= len(tokens) || !isRunSQLDigitToken(tokens[start]) {
		return 0, 0, false
	}
	cursor := tokens[start].start + 1
	j := start + 1
	for j < len(tokens) && isRunSQLDigitToken(tokens[j]) && tokens[j].start == cursor {
		cursor++
		j++
	}
	return j, cursor, true
}

func parseRunSQLLimitInteger(tokens []runSQLToken, pos int) (int, bool) {
	j, cursor, ok := scanRunSQLIntegerDigits(tokens, pos)
	if !ok {
		return 0, false
	}
	if j < len(tokens) && tokens[j].start == cursor {
		if tokens[j].word || tokens[j].text == "." || tokens[j].text == "_" {
			return 0, false
		}
	}
	return j, true
}

func parseRunSQLLimitParen(tokens []runSQLToken, pos int) (int, bool) {
	pos, ok := parseRunSQLLimitExpr(tokens, pos+1)
	if !ok || pos >= len(tokens) || tokens[pos].text != ")" {
		return 0, false
	}
	return pos + 1, true
}

func parseRunSQLLimitCall(tokens []runSQLToken, pos int) (int, bool) {
	name := tokens[pos].text
	if pos+1 >= len(tokens) || tokens[pos+1].text != "(" {
		return 0, false
	}
	pos += 2
	count := 0
	for {
		next, ok := parseRunSQLLimitExpr(tokens, pos)
		if !ok {
			return 0, false
		}
		pos = next
		count++
		if pos < len(tokens) && tokens[pos].text == "," {
			pos++
			continue
		}
		break
	}
	if pos >= len(tokens) || tokens[pos].text != ")" || (name == "ABS" && count != 1) {
		return 0, false
	}
	return pos + 1, true
}

func runSQLBoundValueStarts(tokens []runSQLToken, i int, excludeStopWords bool) bool {
	if i >= len(tokens) {
		return false
	}
	token := tokens[i]
	if token.word {
		if token.text == "ALL" || token.text == "NULL" {
			return true
		}
		if i+1 >= len(tokens) || tokens[i+1].text != "(" {
			return false
		}
		return !excludeStopWords || !runSQLIsClauseStopWord(token.text)
	}
	if isRunSQLDigitToken(token) {
		return true
	}
	switch token.text {
	case "", "(", "$", "?", "-", "+":
		return true
	}
	return false
}

var runSQLLimitIdentifierContinuations = map[string]struct{}{
	"AND": {}, "OR": {}, "FROM": {}, "WHERE": {}, "JOIN": {}, "LEFT": {}, "RIGHT": {},
	"INNER": {}, "OUTER": {}, "FULL": {}, "CROSS": {}, "NATURAL": {},
	"UNION": {}, "INTERSECT": {}, "EXCEPT": {}, "HAVING": {}, "QUALIFY": {},
	"ORDER": {}, "GROUP": {}, "WINDOW": {}, "ON": {}, "USING": {},
	"IS": {}, "IN": {}, "LIKE": {}, "ILIKE": {}, "SIMILAR": {}, "BETWEEN": {},
	"NOT": {}, "AS": {}, ">": {}, "<": {}, "=": {}, "!": {}, "|": {}, "[": {}, ",": {},
}

func runSQLLimitCandidateAt(tokens []runSQLToken, i int) bool {
	if i+1 >= len(tokens) {
		return false
	}
	next := tokens[i+1]
	if next.word && (next.text == "ALL" || next.text == "NULL" || next.text == "CASE") {
		return true
	}
	if next.word && runSQLIsClauseStopWord(next.text) {
		return false
	}
	if runSQLLimitAliasCall(tokens, i) {
		return false
	}
	end, ok := parseRunSQLLimitExpr(tokens, i+1)
	if !ok {
		return runSQLBoundValueStarts(tokens, i+1, false)
	}
	if end < len(tokens) && !runSQLLimitClauseFollower(tokens[end]) {
		if _, continues := runSQLLimitIdentifierContinuations[tokens[end].text]; continues {
			return false
		}
	}
	return true
}

func runSQLTopLevelLimitIndex(tokens []runSQLToken) int {
	depth := 0
	for i, token := range tokens {
		if token.word && token.text == "LIMIT" && depth == 0 &&
			runSQLClausePredecessorAllowsKeyword(tokens, i) &&
			runSQLLimitCandidateAt(tokens, i) {
			return i
		}
		switch token.text {
		case "(":
			depth++
		case ")":
			if depth > 0 {
				depth--
			}
		}
	}
	return -1
}

func runSQLFetchIntegerEnd(tokens []runSQLToken, i int) (int, int, bool) {
	j, cursor, ok := scanRunSQLIntegerDigits(tokens, i)
	if !ok || (j < len(tokens) && tokens[j].start == cursor) {
		return 0, 0, false
	}
	return j, cursor, true
}

func runSQLFetchRowsFollow(tokens []runSQLToken, j, cursor int) bool {
	if j >= len(tokens) || !tokens[j].word || (tokens[j].text != "ROW" && tokens[j].text != "ROWS") {
		return false
	}
	return tokens[j].start > cursor
}

func runSQLFetchHasWithTies(tokens []runSQLToken, start int) bool {
	for i := start; i+1 < len(tokens); i++ {
		if tokens[i].word && tokens[i].text == "WITH" && tokens[i+1].word && tokens[i+1].text == "TIES" {
			return true
		}
	}
	return false
}

func runSQLFetchLimitHasBound(tokens []runSQLToken, i int) bool {
	j, cursor, ok := runSQLFetchIntegerEnd(tokens, i)
	if !ok || !runSQLFetchRowsFollow(tokens, j, cursor) {
		return false
	}
	return !runSQLFetchHasWithTies(tokens, j+1)
}

func runSQLFetchClauseAt(tokens []runSQLToken, i int) bool {
	if i+2 >= len(tokens) || !tokens[i].word || tokens[i].text != "FETCH" {
		return false
	}
	if !tokens[i+1].word || (tokens[i+1].text != "FIRST" && tokens[i+1].text != "NEXT") {
		return false
	}
	return runSQLClausePredecessorAllowsKeyword(tokens, i) && runSQLBoundValueStarts(tokens, i+2, true)
}

func runSQLTopLevelFetchLimit(tokens []runSQLToken) (found bool, unsupported bool) {
	depth := 0
	for i, token := range tokens {
		if depth == 0 && runSQLFetchClauseAt(tokens, i) {
			if !runSQLFetchLimitHasBound(tokens, i+2) {
				return false, true
			}
			return true, false
		}
		switch token.text {
		case "(":
			depth++
		case ")":
			if depth > 0 {
				depth--
			}
		}
	}
	return false, false
}

func runSQLLimitClauseFollower(token runSQLToken) bool {
	if !token.word {
		return false
	}
	switch token.text {
	case "OFFSET", "FOR":
		return true
	}
	return false
}

// RunSQL executes a text-to-SQL query directly against SereneDB and returns the
// rows as maps. SereneDB speaks SQL natively, so unlike the Infinity engine no
// psql subprocess or field-alias rewrite is needed.
func (e *serenedbEngine) RunSQL(ctx context.Context, sqlText string, format string) ([]map[string]interface{}, error) {
	query, err := boundRunSQL(sqlText, runSQLDefaultLimit)
	if err != nil {
		return nil, fmt.Errorf("serenedb: run sql: %w", err)
	}
	tx, err := e.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("serenedb: run sql: begin read-only transaction: %w", err)
	}
	defer tx.Rollback()
	rows, err := queryMapsWith(ctx, tx, query)
	if err != nil {
		return nil, fmt.Errorf("serenedb: run sql: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("serenedb: run sql: commit read-only transaction: %w", err)
	}
	if rows == nil {
		rows = []map[string]interface{}{}
	}
	return rows, nil
}
