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

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"ragflow/internal/service/datasetartifact"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	mcpclient "ragflow/internal/mcp/client"
	"ragflow/internal/mcp/forwardheaders"
	"ragflow/internal/server"

	"gorm.io/gorm"
)

// Action execution: from "the action exists" to "the tool ran".
//
// The design's four gates are all evaluated server-side, in one place, and the
// verdict travels with the call. The agent is never told how to decide — it is
// told the decision. That asymmetry is the whole safety model: a prompt can be
// talked out of a rule, a returned verdict cannot.

// compiledAction is an action row as the executor and the agent tools need it.
type compiledAction struct {
	ID             string
	Name           string
	Description    string
	Type           string
	DatasetID      string
	Contract       common.ActionContract
	Attributes     map[string]any
	SourceChunkIDs []string
}

// LoadCompiledAction resolves one action by name inside a model's scope.
//
// Resolution is by name, not by row id: the id changes on every recompile (it is
// a hash of the row content), while the name is what an operator bound and what a
// question refers to.
func LoadCompiledAction(ctx context.Context, db *gorm.DB, tenantID, templateID string, datasetIDs []string, actionName string) (*compiledAction, error) {
	actionName = strings.TrimSpace(actionName)
	if actionName == "" {
		return nil, nil
	}
	rows, _, err := datasetartifact.ReviewSearch(ctx, tenantID, datasetIDs,
		[]string{"id", "kb_id", "name_kwd", "entity_type_kwd", "contract", "attr", "content_with_weight", "source_chunk_ids", "source_doc_ids", "scope_kwd"},
		map[string]interface{}{
			"name_kwd":                 []string{actionName},
			"compilation_template_ids": []string{templateID},
			"type_kwd":                 []string{"entity"},
			"entity_type_kwd":          []string{common.ActionEntityType},
			"scope_kwd":                []string{"dataset"},
		}, nil, 0, 1)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	row := rows[0]
	payload := datasetartifact.GraphLoadPayload(row)
	action := &compiledAction{
		ID:             common.FirstEngineString(row["id"]),
		Name:           common.FirstEngineString(row["name_kwd"]),
		Type:           common.ActionEntityType,
		DatasetID:      common.FirstEngineString(row["kb_id"]),
		Contract:       common.ParseActionContract(row["contract"]),
		Attributes:     ontologyAttributesOf(row["attr"]),
		SourceChunkIDs: datasetartifact.StringSliceValue(row["source_chunk_ids"]),
	}
	if payload != nil {
		action.Description = strings.TrimSpace(common.FirstEngineString(payload["description"]))
		if action.Name == "" {
			action.Name = strings.TrimSpace(common.FirstEngineString(payload["name"]))
		}
	}
	return action, nil
}

// ontologyAttributesOf reads the folded datatype attributes of a row.
func ontologyAttributesOf(raw any) map[string]any {
	switch v := raw.(type) {
	case map[string]any:
		return v
	case string:
		var out map[string]any
		if json.Unmarshal([]byte(v), &out) == nil {
			return out
		}
	}
	return nil
}

// ModelActionView is one compiled action as the workbench lists it.
type ModelActionView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	DatasetID string `json:"dataset_id"`
	// Scope says whether this row states the action once for a document ("doc")
	// or once for the whole dataset ("dataset"). One action normally has both,
	// so a caller that lists them without this reads two entries as two actions.
	Scope       string                    `json:"scope,omitempty"`
	Description string                    `json:"description,omitempty"`
	Contract    common.ActionContractView `json:"contract"`
	// Verdict is computed with the binding's state, so the list answers "what can
	// run now" without a second call per row.
	Verdict        string             `json:"verdict"`
	VerdictReasons []string           `json:"verdict_reasons,omitempty"`
	Binding        *ActionBindingView `json:"binding,omitempty"`
	// ReviewStatus is the row's review state: an unreviewed action's contract is
	// still a proposal, which the workbench shows before an operator wires it.
	ReviewStatus string `json:"review_status,omitempty"`
}

// ListModelActions returns the model's compiled actions with their contract,
// binding and current verdict.
//
// One call, not four: the workbench renders contract, binding and verdict in the
// same row, and fetching them separately would let the three disagree on screen.
func (s *ActionBindingService) ListModelActions(ctx context.Context, db *gorm.DB, tenantID, templateID string) ([]ModelActionView, error) {
	template, err := s.templateDAO.GetTemplate(ctx, db, tenantID, templateID)
	if err != nil {
		return nil, err
	}
	_, _, datasetIDs, err := datasetartifact.ReviewScopeDatasets(ctx, db, tenantID, template, nil)
	if err != nil {
		return nil, err
	}
	rows, _, err := datasetartifact.ReviewSearch(ctx, tenantID, datasetIDs,
		[]string{"id", "kb_id", "name_kwd", "contract", "content_with_weight", "review_status_kwd", "scope_kwd", "attr"},
		map[string]interface{}{
			"compilation_template_ids": []string{templateID},
			"type_kwd":                 []string{"entity"},
			"entity_type_kwd":          []string{common.ActionEntityType},
			"scope_kwd":                []string{"dataset"},
		}, nil, 0, 500)
	if err != nil {
		return nil, err
	}
	out := make([]ModelActionView, 0, len(rows))
	for _, row := range rows {
		action := &compiledAction{
			ID:        common.FirstEngineString(row["id"]),
			Name:      common.FirstEngineString(row["name_kwd"]),
			DatasetID: common.FirstEngineString(row["kb_id"]),
			Contract:  common.ParseActionContract(row["contract"]),
		}
		if payload := datasetartifact.GraphLoadPayload(row); payload != nil {
			action.Description = strings.TrimSpace(common.FirstEngineString(payload["description"]))
		}
		view := ModelActionView{
			ID:           action.ID,
			Name:         action.Name,
			DatasetID:    action.DatasetID,
			Scope:        common.FirstEngineString(row["scope_kwd"]),
			Description:  action.Description,
			Contract:     action.Contract.View(),
			ReviewStatus: common.FirstEngineString(row["review_status_kwd"]),
		}
		binding, err := s.bindingDAO.FindByAction(ctx, db, tenantID, templateID, action.Name)
		if err != nil {
			return nil, err
		}
		toolAvailable := false
		var tool mcpclient.Tool
		if binding != nil {
			if tools, err := s.serverTools(ctx, db, tenantID, effectiveMCPServer(binding.MCPServer, modelMCPEndpoint(template))); err == nil {
				if found, ok := tools[binding.MCPTool]; ok {
					toolAvailable = true
					tool = found
				}
			}
		}
		gate := common.ActionGateInput{
			ActionExists:      true,
			TemplatePublished: template.Version > 0,
			Bound:             binding != nil,
			BindingEnabled:    binding != nil && binding.Enabled,
			ToolAvailable:     toolAvailable,
			QACallable:        binding != nil && binding.QACallable,
			ReadOnly:          binding != nil && binding.ReadOnly,
			ExecEnabled:       ActionExecEnabled(),
			Contract:          action.Contract,
		}
		result := common.EvaluateActionGates(gate)
		view.Verdict = string(result.Verdict)
		view.VerdictReasons = result.Reasons
		if binding != nil {
			bindingView := ActionBindingView{
				OntologyActionBinding: *binding,
				ToolAvailable:         toolAvailable,
				Verdict:               view.Verdict,
				VerdictReasons:        view.VerdictReasons,
			}
			if binding.ArgMapping != nil {
				bindingView.MissingRequiredArgs = missingRequiredArgs(tool, mappingKeys(binding.ArgMapping))
			}
			view.Binding = &bindingView
		}
		out = append(out, view)
	}
	return out, nil
}

// ActionCallInput is one attempt to run an action.
type ActionCallInput struct {
	TenantID   string
	TemplateID string
	ActionName string
	// Mode is query (an agent turn) or manual (an operator pressing run).
	Mode string
	// OperatorID is the user behind a manual run, or the agent's owner for a turn.
	OperatorID string
	// ConfirmedBy records who answered a `confirm` verdict. It is empty for a query
	// turn, because there is nobody to ask there.
	ConfirmedBy string
	// Arguments lets a caller override individual tool arguments after the mapping
	// is applied. It is the manual-run path's way to supply a value the corpus
	// cannot (an account number).
	Arguments map[string]any
}

// ActionCallResult is what happened.
type ActionCallResult struct {
	ActionName string         `json:"action_name"`
	Verdict    string         `json:"verdict"`
	Reasons    []string       `json:"reasons,omitempty"`
	Status     string         `json:"status"`
	Output     string         `json:"output,omitempty"`
	Error      string         `json:"error,omitempty"`
	DurationMS int            `json:"duration_ms"`
	Arguments  map[string]any `json:"arguments,omitempty"`
}

// ActionCallError is a refusal the caller should render, not retry.
type ActionCallError struct {
	Verdict string
	Reasons []string
}

func (e *ActionCallError) Error() string {
	return fmt.Sprintf("action refused: %s (%s)", e.Verdict, strings.Join(e.Reasons, ", "))
}

// RunAction applies the gates, assembles the arguments and calls the tool.
//
// The audit row is written for refusals too. The question after an incident is
// always "what did it try", and a trail that keeps only successful calls cannot
// answer it.
func (s *ActionBindingService) RunAction(ctx context.Context, db *gorm.DB, in ActionCallInput) (*ActionCallResult, error) {
	started := time.Now()
	mode := in.Mode
	if mode == "" {
		mode = entity.ActionExecutionModeQuery
	}

	result := &ActionCallResult{ActionName: in.ActionName, Verdict: string(common.ContractVerdictRefuse)}
	audit := &entity.OntologyActionExecution{
		ID:          datasetartifact.NewOntologyUUID(),
		TenantID:    in.TenantID,
		TemplateID:  in.TemplateID,
		ActionName:  in.ActionName,
		Mode:        mode,
		OperatorID:  in.OperatorID,
		ConfirmedBy: in.ConfirmedBy,
	}
	finish := func(status string, errText string) {
		audit.DurationMS = int(time.Since(started).Milliseconds())
		audit.Status = status
		audit.Error = errText
		if err := s.execDAO.Create(ctx, db, audit); err != nil {
			// The audit must not mask the outcome, but a silent failure here is worse
			// than a log line: it means the trail has a hole.
			log.Printf("[action-exec] failed to write audit row action=%s: %v", in.ActionName, err)
		}
	}

	template, err := s.templateDAO.GetTemplate(ctx, db, in.TenantID, in.TemplateID)
	if err != nil {
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return nil, err
	}
	_, _, datasetIDs, err := datasetartifact.ReviewScopeDatasets(ctx, db, in.TenantID, template, nil)
	if err != nil {
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return nil, err
	}
	action, err := LoadCompiledAction(ctx, db, in.TenantID, in.TemplateID, datasetIDs, in.ActionName)
	if err != nil {
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return nil, err
	}
	binding, err := s.bindingDAO.FindByAction(ctx, db, in.TenantID, in.TemplateID, in.ActionName)
	if err != nil {
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return nil, err
	}

	toolAvailable := false
	var tool mcpclient.Tool
	if binding != nil {
		server := effectiveMCPServer(binding.MCPServer, modelMCPEndpoint(template))
		tools, err := s.serverTools(ctx, db, in.TenantID, server)
		if err != nil {
			log.Printf("[action-exec] mcp server %q unavailable: %v", server, err)
		} else if found, ok := tools[binding.MCPTool]; ok {
			toolAvailable = true
			tool = found
		}
	}
	gate := common.ActionGateInput{
		ActionExists:      action != nil,
		TemplatePublished: template.Version > 0,
		Bound:             binding != nil,
		BindingEnabled:    binding != nil && binding.Enabled,
		ToolAvailable:     toolAvailable,
		QACallable:        binding != nil && binding.QACallable,
		ReadOnly:          binding != nil && binding.ReadOnly,
		ExecEnabled:       ActionExecEnabled(),
	}
	if action != nil {
		gate.Contract = action.Contract
	}
	verdict := common.EvaluateActionGates(gate)
	result.Verdict = string(verdict.Verdict)
	result.Reasons = verdict.Reasons
	audit.Verdict = result.Verdict
	audit.VerdictReasons = reasonsToJSONSlice(verdict.Reasons)
	if binding != nil {
		audit.BindingID = binding.ID
		audit.MCPTool = binding.MCPTool
	}

	callable := verdict.Verdict == common.ContractVerdictAllow
	if mode == entity.ActionExecutionModeQuery {
		// A query turn has nobody to confirm with; a manual run does, and the
		// confirmation has to arrive as data (ConfirmedBy) rather than as a claim.
		callable = common.ActionCallableFromQA(verdict)
	} else {
		// A manual run has a person behind it: opening the run test and supplying
		// the reason is that person's decision. `manual` is the verdict that says
		// "a human has to judge this", so refusing it here would make the run test
		// unusable for exactly the actions it exists for — an unbound-in-chat
		// action still has to be testable by its owner. Only `refuse` is final.
		confirmed := strings.TrimSpace(in.ConfirmedBy) != ""
		switch verdict.Verdict {
		case common.ContractVerdictAllow:
			callable = true
		case common.ContractVerdictConfirm, common.ContractVerdictManual:
			callable = confirmed
		}
		// The process-wide switch is not a judgement about this action, so it is
		// checked apart from the verdict instead of being folded into it.
		if !ActionExecEnabled() {
			callable = false
		}
		if binding == nil {
			// Nothing is wired: there is no tool to call, and the arguments below
			// are read off the binding.
			callable = false
		}
	}
	if !callable {
		result.Status = entity.ActionExecutionStatusRefused
		finish(entity.ActionExecutionStatusRefused, strings.Join(verdict.Reasons, ", "))
		return result, &ActionCallError{Verdict: string(verdict.Verdict), Reasons: verdict.Reasons}
	}

	args, err := assembleActionArguments(action, binding.ArgMapping, in.Arguments)
	if err != nil {
		result.Status = entity.ActionExecutionStatusFailed
		result.Error = err.Error()
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return result, err
	}
	if missing := missingRequiredArgs(tool, mapKeys(args)); len(missing) > 0 {
		// Caught before the call: an upstream error here reads like "the action
		// failed", while the real problem is the binding.
		result.Status = entity.ActionExecutionStatusFailed
		result.Error = "unmapped required arguments: " + strings.Join(missing, ", ")
		finish(entity.ActionExecutionStatusFailed, result.Error)
		return result, fmt.Errorf("%s", result.Error)
	}
	result.Arguments = args
	// The audit records which arguments were sent, never their values. A tool
	// argument is routinely an account number, a customer id or an amount: an
	// audit table is read by far more people than the action itself, and a trail
	// that copies the payload turns every review of "what ran" into a disclosure.
	// The values remain in the tool call's own response, which is where an
	// incident review looks for them.
	argNames := entity.JSONMap{}
	for key := range args {
		argNames[key] = nil
	}
	audit.RequestArg = &argNames

	encoded, err := json.Marshal(args)
	if err != nil {
		result.Status = entity.ActionExecutionStatusFailed
		result.Error = err.Error()
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return result, err
	}
	audit.InputDigest = argumentDigest(encoded)
	target, err := resolveMCPTarget(ctx, db, in.TenantID, effectiveMCPServer(binding.MCPServer, modelMCPEndpoint(template)))
	if err != nil {
		result.Status = entity.ActionExecutionStatusFailed
		result.Error = err.Error()
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return result, err
	}
	// A binding can name any address, so the run keeps the binding's configured
	// identity and drops the caller's ambient headers; only an agent run forwards.
	callResult, err := mcpclient.CallTool(forwardheaders.Detach(ctx), mcpclient.CallOptions{
		URL:               target.URL,
		ServerType:        target.ServerType,
		Headers:           target.Headers,
		Variables:         target.Variables,
		ToolName:          binding.MCPTool,
		Arguments:         encoded,
		Timeout:           30 * time.Second,
		AllowPrivateHosts: server.MCPAllowPrivateHosts(),
	})
	result.DurationMS = int(time.Since(started).Milliseconds())
	if err != nil {
		result.Status = entity.ActionExecutionStatusFailed
		result.Error = err.Error()
		finish(entity.ActionExecutionStatusFailed, err.Error())
		return result, err
	}
	result.Status = entity.ActionExecutionStatusSucceeded
	result.Output = callResult.Text
	audit.ResponseExcerpt = truncateRunes(callResult.Text, 2000)
	if callResult.IsError {
		// The tool answered, and the answer is "this failed". That is a real outcome,
		// not a transport error, and the audit has to say so.
		result.Status = entity.ActionExecutionStatusFailed
		result.Error = callResult.Text
	}
	finish(result.Status, result.Error)
	return result, nil
}

// assembleActionArguments resolves the binding's arg_mapping into a call payload.
//
// The expression language is closed and small (contract./action./attr./literal:),
// so the result is predictable: the same action and contract always produce the
// same arguments, which is what makes a dry run meaningful.
func assembleActionArguments(action *compiledAction, mapping *entity.JSONMap, overrides map[string]any) (map[string]any, error) {
	out := map[string]any{}
	if mapping != nil {
		for arg, raw := range *mapping {
			expression, _ := raw.(string)
			value, err := resolveArgExpression(expression, action)
			if err != nil {
				return nil, fmt.Errorf("argument %q: %w", arg, err)
			}
			if value != nil {
				out[arg] = value
			}
		}
	}
	for key, value := range overrides {
		out[key] = value
	}
	return out, nil
}

func resolveArgExpression(expression string, action *compiledAction) (any, error) {
	expression = strings.TrimSpace(expression)
	if action == nil {
		return nil, fmt.Errorf("no compiled action to read %q from", expression)
	}
	switch {
	case strings.HasPrefix(expression, ArgExpressionContract):
		field := strings.TrimPrefix(expression, ArgExpressionContract)
		value := action.Contract.Value(field)
		if value == nil {
			return nil, fmt.Errorf("contract field %q has no value (the document does not specify it)", field)
		}
		return value, nil
	case strings.HasPrefix(expression, ArgExpressionAction):
		switch strings.TrimPrefix(expression, ArgExpressionAction) {
		case "name":
			return action.Name, nil
		case "description":
			return action.Description, nil
		case "type":
			return action.Type, nil
		}
		return nil, fmt.Errorf("unsupported action expression %q", expression)
	case strings.HasPrefix(expression, ArgExpressionAttr):
		name := strings.TrimPrefix(expression, ArgExpressionAttr)
		value, ok := action.Attributes[name]
		if !ok {
			return nil, fmt.Errorf("attribute %q has no value", name)
		}
		return value, nil
	case strings.HasPrefix(expression, ArgExpressionLiteral):
		var literal any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(expression, ArgExpressionLiteral)), &literal); err != nil {
			return nil, fmt.Errorf("literal is not valid json: %w", err)
		}
		return literal, nil
	}
	return nil, fmt.Errorf("unsupported expression %q", expression)
}

// argumentDigest fingerprints the arguments a call actually sent.
//
// The audit stores argument names only, on purpose (see RunAction). That leaves
// two attempts indistinguishable except by timestamp, which cannot answer the
// question a duplicate side effect raises: was this a retry of the same call or
// a different one? A truncated SHA-256 answers exactly that and nothing else —
// it cannot be turned back into an account number, so the trail stays safe to
// read.
func argumentDigest(encoded []byte) string {
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:8])
}

// reasonsToJSONSlice keeps the gate reasons in the audit row. Empty stays nil so
// the column is absent on rows that were allowed without a caveat, instead of
// carrying an empty array that reads as "no reason recorded".
func reasonsToJSONSlice(reasons []string) entity.JSONSlice {
	if len(reasons) == 0 {
		return nil
	}
	out := make(entity.JSONSlice, 0, len(reasons))
	for _, reason := range reasons {
		out = append(out, reason)
	}
	return out
}

func mapKeys(values map[string]any) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	return out
}

// truncateRunes cuts a string on a rune boundary.
//
// The audit column holds an upstream system's text, which can be Chinese, so a
// byte-based cut can produce invalid UTF-8 that then fails to store — turning a
// successful call into an audit write error.
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// BackfillActionContracts stamps the contract columns on action rows compiled
// before those columns existed.
//
// It writes only the missing projections; it never touches a contract that has
// content. That restraint is the point: a backfill that "helpfully" recomputed
// contracts would overwrite values operators typed by hand, and the rows it is
// meant to rescue are exactly the oldest, least reviewable ones.
//
// The result is idempotent: a second run finds nothing to do, which is what makes
// it safe to offer as a button instead of a script.
func (s *ActionBindingService) BackfillActionContracts(ctx context.Context, db *gorm.DB, tenantID, templateID string) (int, error) {
	template, err := s.templateDAO.GetTemplate(ctx, db, tenantID, templateID)
	if err != nil {
		return 0, err
	}
	_, _, datasetIDs, err := datasetartifact.ReviewScopeDatasets(ctx, db, tenantID, template, nil)
	if err != nil {
		return 0, err
	}
	rows, _, err := datasetartifact.ReviewSearch(ctx, tenantID, datasetIDs,
		[]string{"id", "kb_id", "contract", "contract_missing_kwd"},
		map[string]interface{}{
			"compilation_template_ids": []string{templateID},
			"type_kwd":                 []string{"entity"},
			"entity_type_kwd":          []string{common.ActionEntityType},
			"scope_kwd":                []string{"dataset"},
		}, nil, 0, 1000)
	if err != nil {
		return 0, err
	}
	docEngine := engine.Get()
	if docEngine == nil {
		return 0, fmt.Errorf("document engine is not initialized")
	}
	updated := 0
	for _, row := range rows {
		if len(datasetartifact.StringSliceValue(row["contract_missing_kwd"])) > 0 {
			// Already stamped: an empty contract with a missing list is the honest
			// "nobody has filled this in", and re-writing it would be a no-op that
			// still costs a write per row.
			continue
		}
		action := common.ParseActionContract(row["contract"])
		missing := common.ContractMissingFields(action)
		if len(missing) == 0 {
			// A contract with all six fields needs no missing list.
			continue
		}
		datasetID := common.FirstEngineString(row["kb_id"])
		if datasetID == "" {
			continue
		}
		if err := docEngine.UpdateChunks(ctx,
			map[string]interface{}{"id": common.FirstEngineString(row["id"]), "kb_id": datasetID},
			map[string]interface{}{"contract_missing_kwd": missing},
			datasetartifact.WikiIndexName(tenantID), datasetID); err != nil {
			return updated, err
		}
		updated++
	}
	log.Printf("[action-contract] backfilled %d/%d action row(s) template=%s", updated, len(rows), templateID)
	return updated, nil
}
