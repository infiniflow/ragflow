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

package opengauss

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	pg "github.com/pganalyze/pg_query_go/v6"
	parser "github.com/wasilibs/go-pgquery"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func parseSelect(query string) (*pg.ParseResult, *pg.SelectStmt, error) {
	tree, err := parser.Parse(query)
	if err != nil {
		return nil, nil, err
	}
	if len(tree.Stmts) != 1 || tree.Stmts[0].Stmt.GetSelectStmt() == nil {
		return nil, nil, fmt.Errorf("opengauss: expected one SELECT statement")
	}
	return tree, tree.Stmts[0].Stmt.GetSelectStmt(), nil
}

// ScopeChatSQL accepts a single-table report over an authorized tenant's chunk store.
// The query and the dataset predicate are composed as syntax trees and emitted together.
func (e *Engine) ScopeChatSQL(query string, datasets map[string][]string) (string, bool) {
	return e.ScopeChatSQLWithFields(query, datasets, nil)
}

// ScopeChatSQLWithFields resolves logical TEXT columns exposed by the dataset
// field map. Never interpret model-provided strings as SQL or JSON paths.
func (*Engine) ScopeChatSQLWithFields(query string, datasets map[string][]string, fields map[string]map[string]bool) (string, bool) {
	tree, stmt, err := parseSelect(query)
	if err != nil || len(stmt.FromClause) != 1 || stmt.WithClause != nil || stmt.Larg != nil || stmt.Rarg != nil ||
		stmt.IntoClause != nil || len(stmt.LockingClause) != 0 {
		return "", false
	}
	table := stmt.FromClause[0].GetRangeVar()
	if table == nil || table.Schemaname != "" || table.Catalogname != "" || len(table.GetAlias().GetColnames()) != 0 {
		return "", false
	}
	ids := datasets[table.Relname]
	exposed := reportFields{keys: fields[table.Relname], orderAliases: make(map[*pg.Node]bool)}
	// Bare names in top-level ORDER BY and DISTINCT ON bind to output
	// labels before input columns. Qualified references still name inputs.
	aliases := make(map[string]bool)
	for _, target := range stmt.TargetList {
		if name := reportOutputName(target.GetResTarget()); name != "" {
			aliases[name] = true
		}
	}
	preserveLabel := func(col *pg.Node) {
		if len(col.GetColumnRef().GetFields()) == 1 && aliases[reportColumn(col)] {
			exposed.orderAliases[col] = true
		}
	}
	for _, order := range stmt.SortClause {
		preserveLabel(order.GetSortBy().GetNode())
	}
	for _, col := range stmt.DistinctClause {
		preserveLabel(col)
	}
	if len(ids) == 0 || !exposed.reportExpression(stmt.ProtoReflect()) {
		return "", false
	}
	values := make([]*pg.Node, 0, len(ids))
	for _, id := range ids {
		values = append(values, pg.MakeAConstStrNode(id, -1))
	}
	scope := pg.MakeAExprNode(pg.A_Expr_Kind_AEXPR_IN, []*pg.Node{pg.MakeStrNode("=")},
		pg.MakeColumnRefNode([]*pg.Node{pg.MakeStrNode("kb_id")}, -1), pg.MakeListNode(values), -1)
	if stmt.WhereClause != nil {
		scope = pg.MakeBoolExprNode(pg.BoolExprType_AND_EXPR, []*pg.Node{stmt.WhereClause, scope}, -1)
	}
	stmt.WhereClause = scope
	sqlText, err := parser.Deparse(tree)
	return sqlText, err == nil
}

// SQL resolves a simple ORDER BY name against result columns first, even
// when the column label was inferred rather than supplied with AS.
func reportOutputName(target *pg.ResTarget) string {
	if target.GetName() != "" {
		return target.Name
	}
	return reportExpressionName(target.GetVal())
}

func reportExpressionName(value *pg.Node) string {
	switch {
	case value.GetFuncCall() != nil:
		names := value.GetFuncCall().Funcname
		if len(names) > 0 {
			return names[len(names)-1].GetString_().GetSval()
		}
	case value.GetCoalesceExpr() != nil:
		return "coalesce"
	case value.GetCaseExpr() != nil:
		// openGauss inherits a named ELSE expression's label.
		if name := reportExpressionName(value.GetCaseExpr().Defresult); name != "" {
			return name
		}
		return "case"
	case value.GetTypeCast() != nil:
		return reportColumn(value.GetTypeCast().Arg)
	}
	return reportColumn(value)
}

func reportTextType() *pg.TypeName {
	return &pg.TypeName{Names: []*pg.Node{pg.MakeStrNode("pg_catalog"), pg.MakeStrNode("text")}, Typemod: -1}
}

type reportFields struct {
	keys         map[string]bool
	orderAliases map[*pg.Node]bool
}

func (f reportFields) extension(key string) bool {
	return f.keys[key] && isChunkExtension(key) && !isResultScore(key) && validateIdentifier(key) == nil
}

func reportColumn(n *pg.Node) string {
	fields := n.GetColumnRef().GetFields()
	if len(fields) == 0 || len(fields) > 2 {
		return ""
	}
	return fields[len(fields)-1].GetString_().GetSval()
}

// Only scalar report expressions and built-in aggregates can operate on the scoped rows.
func (f reportFields) reportExpression(msg protoreflect.Message) bool {
	switch node := msg.Interface().(type) {
	case *pg.ResTarget:
		// Pin the label before rewriting its source column, including
		// one inherited from a CASE ... ELSE expression.
		if key := reportOutputName(node); node.Name == "" && (key == "extra" || f.extension(key)) {
			node.Name = key
		}
	case *pg.Node:
		if f.orderAliases[node] {
			return true
		}
		key := reportColumn(node)
		if key == "extra" {
			// Reports historically saw the whole object as text. Static ->>
			// expressions are checked separately and keep their JSONB operand.
			node.Node = &pg.Node_TypeCast{TypeCast: &pg.TypeCast{
				Arg: &pg.Node{Node: node.Node}, TypeName: reportTextType(),
			}}
			return true
		}
		if f.extension(key) {
			// Preserve any table qualifier when replacing the column.
			ref := node.GetColumnRef()
			ref.Fields[len(ref.Fields)-1] = pg.MakeStrNode("extra")
			node.Node = pg.MakeAExprNode(pg.A_Expr_Kind_AEXPR_OP, []*pg.Node{pg.MakeStrNode("->>")},
				pg.MakeColumnRefNode(ref.Fields, -1), pg.MakeAConstStrNode(key, -1), -1).Node
			return true
		}
	case *pg.TypeCast:
		// Re-scoping a citation must accept our own cast, never a general
		// expression, custom type, type modifier or array cast.
		typ := node.TypeName
		if reportColumn(node.Arg) != "extra" || typ == nil || typ.Setof || typ.PctType ||
			len(typ.Typmods) != 0 || len(typ.ArrayBounds) != 0 || len(typ.Names) < 1 || len(typ.Names) > 2 ||
			(len(typ.Names) == 2 && typ.Names[0].GetString_().GetSval() != "pg_catalog") ||
			typ.Names[len(typ.Names)-1].GetString_().GetSval() != "text" {
			return false
		}
		node.TypeName = reportTextType()
		return true
	case *pg.FuncCall:
		switch len(node.Funcname) {
		case 1:
			node.Funcname = append([]*pg.Node{pg.MakeStrNode("pg_catalog")}, node.Funcname...)
		case 2:
			if node.Funcname[0].GetString_().GetSval() != "pg_catalog" {
				return false
			}
		default:
			return false
		}
		if !slices.Contains([]string{"count", "sum", "avg", "min", "max", "round", "lower", "upper", "length"}, node.Funcname[1].GetString_().GetSval()) {
			return false
		}
	case *pg.SortBy:
		if len(node.UseOp) != 0 {
			return false
		}
	case *pg.A_Expr:
		// Aggregate citation fetches re-scope the generated WHERE clause.
		// Accept only the same static, exposed key on the extra column.
		if len(node.Name) == 1 && node.Name[0].GetString_().GetSval() == "->>" {
			return node.Kind == pg.A_Expr_Kind_AEXPR_OP && reportColumn(node.Lexpr) == "extra" &&
				f.extension(node.Rexpr.GetAConst().GetSval().GetSval())
		}
		if len(node.Name) != 1 || !slices.Contains([]string{"=", "<>", "<", ">", "<=", ">=", "+", "-", "*", "/", "%", "~~", "!~~", "~~*", "!~~*", "BETWEEN", "NOT BETWEEN"}, node.Name[0].GetString_().GetSval()) {
			return false
		}
	case *pg.SelectStmt, *pg.RangeVar, *pg.Alias, *pg.ColumnRef, *pg.A_Star, *pg.A_Const,
		*pg.Integer, *pg.Float, *pg.Boolean, *pg.String, *pg.List, *pg.BoolExpr, *pg.NullTest, *pg.BooleanTest,
		*pg.CaseExpr, *pg.CaseWhen, *pg.CoalesceExpr:
	default:
		return false
	}
	return visitReportChildren(msg, f.reportExpression)
}

func visitReportChildren(msg protoreflect.Message, visit func(protoreflect.Message) bool) bool {
	ok := true
	msg.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Kind() != protoreflect.MessageKind {
			return true
		}
		if field.IsList() {
			list := value.List()
			for i := 0; i < list.Len(); i++ {
				if !visit(list.Get(i).Message()) {
					ok = false
					break
				}
			}
		} else {
			ok = visit(value.Message())
		}
		return ok
	})
	return ok
}

// Expand storage-specific expressions only at execution. The scoped SQL can
// then be checked again for citations without accepting model-supplied
// subqueries or adding string/array helpers to the report allowlist.
// $1 and $2 are AST placeholders, never interpolated SQL.
const reportObjectSQL = "SELECT CASE WHEN $1 = '{}' THEN '' ELSE $1 END"

// Match encodeKeywords, including pq.StringArray quoting for embedded '#'.
const reportKeywordSQL = `SELECT CASE
 WHEN pg_catalog.jsonb_typeof($1 -> $2) IN ('array', 'string')
  AND pg_catalog.strpos($1 ->> $2, '#') > 0 THEN
   '###{' || pg_catalog.array_to_string(ARRAY(
    SELECT '"' || pg_catalog.replace(pg_catalog.replace(v, pg_catalog.chr(92),
     pg_catalog.chr(92) || pg_catalog.chr(92)), '"', pg_catalog.chr(92) || '"') || '"'
    FROM pg_catalog.jsonb_array_elements_text(CASE
     WHEN pg_catalog.jsonb_typeof($1 -> $2) = 'string'
      THEN pg_catalog.array_to_json(ARRAY[$1 ->> $2])::pg_catalog.jsonb
     ELSE $1 -> $2 END) AS words(v)
   ), ',') || '}'
 WHEN pg_catalog.jsonb_typeof($1 -> $2) = 'array' THEN
  pg_catalog.array_to_string(ARRAY(
   SELECT pg_catalog.jsonb_array_elements_text($1 -> $2)
  ), '###')
 ELSE $1 ->> $2 END`

func bindReportValue(dst *pg.Node, template string, args ...*pg.Node) error {
	_, stmt, err := parseSelect(template)
	if err != nil {
		return err
	}
	value := stmt.TargetList[0].GetResTarget().Val
	var bind func(protoreflect.Message) bool
	bind = func(msg protoreflect.Message) bool {
		if n, ok := msg.Interface().(*pg.Node); ok && n.GetParamRef() != nil {
			i := int(n.GetParamRef().Number) - 1
			if i < 0 || i >= len(args) {
				return false
			}
			n.Node = args[i].Node
			return true
		}
		return visitReportChildren(msg, bind)
	}
	if !bind(value.ProtoReflect()) {
		return fmt.Errorf("opengauss: invalid report template")
	}
	dst.Node = value.Node
	return nil
}

func reportKeywordExtraction(n *pg.Node) *pg.A_Expr {
	op := n.GetAExpr()
	if op != nil && len(op.Name) == 1 && op.Name[0].GetString_().GetSval() == "->>" &&
		reportColumn(op.Lexpr) == "extra" && chunkKeywordField(op.Rexpr.GetAConst().GetSval().GetSval()) {
		return op
	}
	return nil
}

func expandReportValues(stmt *pg.SelectStmt) error {
	var err error
	var expand func(protoreflect.Message) bool
	expand = func(msg protoreflect.Message) bool {
		if n, ok := msg.Interface().(*pg.Node); ok {
			// A bare ->> projection is labelled "?column?" in openGauss.
			// Preserve that label before CASE expansion changes it to "case".
			if target := n.GetResTarget(); target != nil && target.Name == "" && reportKeywordExtraction(target.Val) != nil {
				target.Name = "?column?"
			}
			if cast := n.GetTypeCast(); cast != nil && reportColumn(cast.Arg) == "extra" {
				names := cast.TypeName.GetNames()
				if len(names) == 2 && names[0].GetString_().GetSval() == "pg_catalog" && names[1].GetString_().GetSval() == "text" {
					err = bindReportValue(n, reportObjectSQL, &pg.Node{Node: n.Node})
					return err == nil
				}
			}
			if op := reportKeywordExtraction(n); op != nil {
				err = bindReportValue(n, reportKeywordSQL, op.Lexpr, op.Rexpr)
				return err == nil
			}
		}
		return visitReportChildren(msg, expand)
	}
	expand(stmt.ProtoReflect())
	return err
}

// RunSQL executes a single read-only report with a default outer row limit.
func (e *Engine) RunSQL(ctx context.Context, sqlText string, format string) ([]map[string]interface{}, error) {
	tree, stmt, err := parseSelect(sqlText)
	if err != nil {
		return nil, err
	}
	if err := expandReportValues(stmt); err != nil {
		return nil, err
	}
	if stmt.LimitCount == nil || stmt.LimitCount.GetAConst().GetIsnull() {
		stmt.LimitCount = pg.MakeAConstIntNode(1024, -1)
		stmt.LimitOption = pg.LimitOption_LIMIT_OPTION_COUNT
	}
	query, err := parser.Deparse(tree)
	if err != nil {
		return nil, err
	}
	tx, err := e.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return queryRowsTx(ctx, tx, query)
}
