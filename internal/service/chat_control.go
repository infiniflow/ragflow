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
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"ragflow/internal/common"
	"ragflow/internal/compliance"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/observability"
	"ragflow/internal/permission"
	"ragflow/internal/service/historycodec"
)

var errTurnHidden = errors.New("turn not found")

type TurnAction struct {
	Kind            string `json:"kind,omitempty"`
	ClientMessageID string `json:"client_message_id,omitempty"`
	AttemptID       string `json:"attempt_id,omitempty"`
	OperationID     string `json:"operation_id,omitempty"`
	RequestID       string `json:"request_id,omitempty"`
	Text            string `json:"text,omitempty"`
	Answers         map[string]struct {
		Answers []string `json:"answers"`
	} `json:"answers,omitempty"`
	Decline bool `json:"decline,omitempty"`
}

type turnBus interface {
	SubscribeChatTurns(context.Context, string, func([]byte) []byte) error
	RequestChatTurn(context.Context, string, []byte) ([]byte, error)
}

type turnControl struct {
	instance string
	kv       *kvrocks.Client
	bus      turnBus
	live     sync.Map
	scanner  sync.WaitGroup
}

type executionKey struct{}

type turnExecution struct {
	mu            sync.Mutex
	owner         entity.ChatTurn
	chatID        string
	config        string
	phase         string
	caps          turnCapabilities
	cancel        context.CancelFunc
	done          chan struct{}
	events        chan turnFrame
	steer         func(context.Context, TurnAction) error
	question      *turnInteraction
	questionItems map[string]bool
	answer        func(context.Context, TurnAction) (string, error)
	accepted      []map[string]any
	uncertain     bool
	remotePending bool
	closed        bool
	lease         string
	sequence      int
	stopStarted   time.Time
	boundary      atomic.Uint64
	lastSeq       atomic.Int64
	heartbeats    sync.WaitGroup
}

func currentExecution(ctx context.Context) *turnExecution {
	e, _ := ctx.Value(executionKey{}).(*turnExecution)
	return e
}

// A feature may be disabled globally or for individual tenants. Recheck at
// admission, so a cached browser capability never confers authority.
func turnEnabled(tenant, action string) bool {
	for _, value := range strings.Split(os.Getenv("RAGFLOW_CHAT_DISABLED"), ",") {
		switch strings.TrimSpace(value) {
		case action, tenant + ":" + action, "*", tenant + ":*":
			return false
		}
	}
	return true
}

func turnQuestionsEnabled(tenant string) bool {
	return turnEnabled(tenant, "ask_user") && turnEnabled(tenant, "answer")
}

// Use the same gates for SSE, status queries and operation admission.
// Call with the execution lock held.
func (e *turnExecution) capabilities() turnCapabilities {
	tenant := e.owner.TenantID
	if e.closed || !turnEnabled(tenant, "view") {
		return turnCapabilities{}
	}
	return turnCapabilities{
		Interrupt: e.caps.Interrupt && turnEnabled(tenant, "interrupt"),
		Steer:     e.caps.Steer && !e.uncertain && turnEnabled(tenant, "steer"),
		AskUser:   e.caps.AskUser && !e.uncertain && turnQuestionsEnabled(tenant),
	}
}

func (s *ChatSessionService) TurnView(ctx context.Context, chatID, sessionID, id string, includeReference bool) (*turnView, error) {
	if !ValidTurnID(id) {
		return nil, errTurnHidden
	}
	session, code, err := s.GetSession(ctx, chatID, sessionID, historycodec.ConversationHistoryOptions{NoHistory: true})
	if err != nil || code != common.CodeSuccess || session == nil {
		return nil, errTurnHidden
	}
	chat, err := s.chatSessionDAO.GetDialogByID(ctx, dao.DB, chatID)
	if err != nil || !turnEnabled(chat.TenantID, "view") || validateChatDatasetAccess(ctx, chat.KBIDs) != nil {
		return nil, errTurnHidden
	}
	raw, datasets, err := chatTurnView(ctx, dao.DB, sessionID, id)
	if err != nil || len(raw) > maxTurnView || validateChatDatasetAccess(ctx, datasets) != nil {
		return nil, errTurnHidden
	}
	var view turnView
	if json.Unmarshal(raw, &view) != nil || view.TurnID != id || view.Version != 1 {
		return nil, errTurnHidden
	}
	owner := session.UserID != nil && *session.UserID == permission.UserIDFromContext(ctx)
	for i := range view.Blocks {
		b := &view.Blocks[i]
		if !owner {
			b.Args = ""
			b.Text = ""
			b.Interaction = nil
			b.Summary = ""
		}
		if !includeReference {
			b.Text = stripCitations(b.Text)
			b.Summary = stripCitations(b.Summary)
		}
	}
	return &view, nil
}

func (s *ChatSessionService) authorizeTurn(ctx context.Context, chatID, sessionID string) (*entity.Chat, *entity.ChatSession, error) {
	if permission.UserIDFromContext(ctx) == "" || authorizeChatSessionLookup(ctx, chatID, s.permissionChecker) != nil {
		return nil, nil, errTurnHidden
	}
	chat, err := s.chatSessionDAO.GetDialogByID(ctx, dao.DB, chatID)
	if err != nil {
		return nil, nil, errTurnHidden
	}
	session, err := s.chatSessionDAO.GetBySessionIDAndChatID(ctx, dao.DB, sessionID, chatID, historycodec.ConversationHistoryOptions{NoHistory: true})
	if err != nil || session.Source != entity.ChatSessionSourceNormal || authorizeChatSessionConversation(ctx, chatID, chat.TenantID, session, s.permissionChecker) != nil {
		return nil, nil, errTurnHidden
	}
	return chat, session, nil
}

func (s *ChatSessionService) ChatTurn(ctx context.Context, chatID, sessionID, turnID string, action TurnAction) (map[string]any, error) {
	chat, _, err := s.authorizeTurn(ctx, chatID, sessionID)
	if err != nil {
		return nil, err
	}
	query := dao.DB.WithContext(ctx).Where("session_id = ? AND tenant_id = ? AND user_id = ?", sessionID, chat.TenantID, permission.UserIDFromContext(ctx))
	if turnID != "" {
		query = query.Where("id = ?", turnID)
	} else if ValidTurnID(action.ClientMessageID) {
		query = query.Where("client_message_id = ?", action.ClientMessageID)
	} else {
		return nil, errTurnHidden
	}
	var turn entity.ChatTurn
	if err := query.Take(&turn).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if turnID == "" {
				return map[string]any{"creation": "not_found"}, nil
			}
			return nil, errTurnHidden
		}
		return map[string]any{"creation": "unknown"}, errors.New("turn storage unavailable")
	}
	data := turnReceipt(&turn)
	if turnID == "" || turn.Phase == "deleted" {
		return data, nil
	}
	if action.Kind != "" {
		var op entity.ChatTurnOperation
		err := dao.DB.WithContext(ctx).Where("turn_id = ? AND operation_id = ?", turn.ID, action.OperationID).Take(&op).Error
		if err == nil {
			if op.RequestHash != turnDigest(action) {
				return nil, dao.ErrTurnConflict
			}
			data["status"] = op.Status
			return data, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	} else {
		var ops []entity.ChatTurnOperation
		if err := dao.DB.WithContext(ctx).Select("operation_id", "status").Where("turn_id = ?", turn.ID).Find(&ops).Error; err != nil {
			return nil, err
		}
		receipts := make(map[string]string, len(ops))
		for _, op := range ops {
			receipts[op.OperationID] = op.Status
		}
		data["operations"] = receipts
	}
	return s.controlChatTurn(ctx, turn, action, data)
}

func (s *ChatSessionService) controlChatTurn(ctx context.Context, turn entity.ChatTurn, action TurnAction, data map[string]any) (map[string]any, error) {
	data["capabilities"] = turnCapabilities{}
	if turn.Phase == "recovering" {
		if action.Kind != "" {
			data["status"] = "rejected"
		}
		return data, nil
	}
	if turn.ActiveSession == nil {
		data["status"] = "expired"
		return data, nil
	}
	// Losing the live route must not hide database-confirmed operations.
	// The stored phase can lag behind the executor, so keep all controls off.
	if s.control == nil {
		if action.Kind == "" {
			return data, nil
		}
		return nil, errors.New("turn control unavailable")
	}
	if turn.Owner != s.control.instance {
		live, err := s.control.forward(ctx, turn, action)
		if err != nil && action.Kind == "" {
			return data, nil
		}
		return live, err
	}
	return s.applyTurnAction(ctx, turn, action, data)
}

func (s *ChatSessionService) applyTurnAction(ctx context.Context, turn entity.ChatTurn, action TurnAction, data map[string]any) (map[string]any, error) {
	value, ok := s.control.live.Load(turn.ID)
	if !ok {
		if action.Kind == "" {
			return data, nil
		}
		return nil, dao.ErrTurnExpired
	}
	e := value.(*turnExecution)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || turn.Generation != e.owner.Generation || turn.UserID != e.owner.UserID || turn.TenantID != e.owner.TenantID {
		if action.Kind == "" {
			return data, nil
		}
		return nil, dao.ErrTurnExpired
	}
	chat, _, err := s.authorizeTurn(ctx, e.chatID, turn.SessionID)
	if err != nil {
		return nil, err
	}
	caps := e.capabilities()
	data["attempt_id"], data["capabilities"], data["phase"] = e.owner.AttemptID, caps, e.phase
	data["last_seq"] = e.lastSeq.Load()
	if e.question != nil && action.Kind != "interrupt" && (validateChatDatasetAccess(ctx, chat.KBIDs) != nil || chatConfigVersion(ctx, chat) != e.config) {
		if action.Kind != "" && ctx.Err() == nil {
			e.cancel()
		}
		return nil, errChatConfigChanged
	}
	if action.Kind == "" {
		if e.question != nil && caps.AskUser {
			data["interaction"] = e.question
		}
		return data, nil
	}
	if action.AttemptID != e.owner.AttemptID {
		if action.Kind == "interrupt" {
			return map[string]any{"status": "rejected", "error_code": "stale_attempt"}, nil
		}
		return nil, dao.ErrTurnExpired
	}
	// Another request with this ID may have committed while we waited for
	// the executor lock. Replay it even if it already closed the question.
	var prior entity.ChatTurnOperation
	lookup := dao.DB.WithContext(ctx).Where("turn_id = ? AND operation_id = ?", turn.ID, action.OperationID).Take(&prior)
	if lookup.Error == nil {
		if prior.RequestHash != turnDigest(action) {
			return nil, dao.ErrTurnConflict
		}
		data["status"] = prior.Status
		return data, nil
	}
	if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
		return nil, lookup.Error
	}
	if action.Kind != "interrupt" {
		if chatConfigVersion(ctx, chat) != e.config || validateChatDatasetAccess(ctx, chat.KBIDs) != nil {
			return nil, errChatConfigChanged
		}
		if err := action.validateInput(ctx); err != nil {
			return nil, err
		}
	}
	if e.uncertain && action.Kind != "interrupt" {
		return nil, errDeliveryUnknown
	}
	switch action.Kind {
	case "interrupt":
		if !caps.Interrupt {
			return nil, dao.ErrTurnExpired
		}
	case "steer":
		if !caps.Steer || e.steer == nil || e.question != nil {
			return nil, dao.ErrTurnExpired
		}
	case "answer":
		if !caps.AskUser || e.answer == nil || e.question == nil || e.question.RequestID != action.RequestID {
			return nil, dao.ErrTurnExpired
		}
	default:
		return nil, dao.ErrTurnExpired
	}
	e.sequence++
	op := entity.ChatTurnOperation{TurnID: turn.ID, OperationID: action.OperationID, AttemptID: action.AttemptID, Kind: action.Kind, Status: "unknown", RequestHash: turnDigest(action), Sequence: e.sequence}
	if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dao.LockChatTurn(tx, &e.owner); err != nil {
			return err
		}
		return tx.Create(&op).Error
	}); err != nil {
		return map[string]any{"status": "unknown"}, err
	}
	switch action.Kind {
	case "interrupt":
		e.phase = turnStopping
		e.stopStarted = time.Now()
		e.caps = turnCapabilities{}
		op.Status = turnStopping
		e.publish(turnFrame{})
		e.cancel()
	case "steer":
		err = e.steer(ctx, action)
		if err == nil {
			op.Replay = action.Text
		}
	case "answer":
		op.Replay, err = e.answer(ctx, action)
	}
	if err != nil {
		op.Status = "rejected"
		if ctx.Err() != nil || errors.Is(err, errDeliveryUnknown) {
			op.Status = "unknown"
			e.uncertain = true
		}
	} else if op.Status == "unknown" {
		op.Status = "accepted"
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if saveErr := dao.DB.WithContext(saveCtx).Transaction(func(tx *gorm.DB) error {
		if err := dao.LockChatTurn(tx, &e.owner); err != nil {
			return err
		}
		return tx.Model(&op).Updates(map[string]any{"status": op.Status, "replay": op.Replay}).Error
	}); saveErr != nil {
		e.uncertain = true
		return map[string]any{"status": "unknown"}, saveErr
	}
	if op.Status == "accepted" && op.Replay != "" {
		e.accepted = append(e.accepted, map[string]any{"role": "user", "content": op.Replay})
		if action.Kind == "steer" {
			e.publish(turnFrame{Interaction: &turnInteraction{Kind: "steer", Status: op.Status, OperationID: op.OperationID, Summary: clipTurnText(op.Replay, maxStepSummary)}})
		}
	}
	if e.uncertain {
		e.publish(turnFrame{})
	}
	data["status"], data["phase"], data["capabilities"] = op.Status, e.phase, e.capabilities()
	return data, nil
}

func (a TurnAction) validateInput(ctx context.Context) error {
	validate := func(text string) error {
		if len(text) > 16384 || strings.TrimSpace(text) == "" {
			return errors.New("invalid turn input")
		}
		return compliance.ValidateQuestion(ctx, text)
	}
	if a.Kind == "steer" {
		return validate(a.Text)
	}
	if a.Decline && len(a.Answers) != 0 || !a.Decline && len(a.Answers) == 0 {
		return errors.New("invalid answers")
	}
	for _, answer := range a.Answers {
		for _, text := range answer.Answers {
			if err := validate(text); err != nil {
				return err
			}
		}
	}
	return nil
}

type routedAction struct {
	TurnID     string
	Generation int64
	Action     TurnAction
	Signature  []byte
}

func (a routedAction) sign(lease string) []byte {
	a.Signature = nil
	h := hmac.New(sha256.New, []byte(lease))
	_ = json.NewEncoder(h).Encode(a)
	return h.Sum(nil)
}

func (c *turnControl) forward(ctx context.Context, turn entity.ChatTurn, action TurnAction) (map[string]any, error) {
	kv := c.kv
	if c.bus == nil || kv == nil {
		return nil, dao.ErrTurnExpired
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	lease, err := kv.Get(ctx, "chat:turn:"+turn.ID)
	if err != nil || lease == "" {
		return nil, dao.ErrTurnExpired
	}
	request := routedAction{TurnID: turn.ID, Generation: turn.Generation, Action: action}
	request.Signature = request.sign(lease)
	raw, _ := json.Marshal(request)
	reply, err := c.bus.RequestChatTurn(ctx, turn.Owner, raw)
	var data map[string]any
	if err != nil || json.Unmarshal(reply, &data) != nil || data == nil {
		return map[string]any{"status": "unknown"}, errors.New("turn owner unavailable")
	}
	return data, nil
}

func (s *ChatSessionService) StartTurnControl(ctx context.Context) func() {
	bus, _ := engine.GetMessageQueueEngine().(turnBus)
	s.startTurnControl(ctx, bus, kvrocks.Get())
	return s.control.scanner.Wait
}

func (s *ChatSessionService) startTurnControl(ctx context.Context, bus turnBus, kv *kvrocks.Client) {
	s.control = &turnControl{instance: common.GenerateToken(), kv: kv, bus: bus}
	if bus != nil && kv != nil {
		handle := func(raw []byte) []byte {
			var request routedAction
			if len(raw) > 128<<10 || json.Unmarshal(raw, &request) != nil {
				return nil
			}
			value, ok := s.control.live.Load(request.TurnID)
			if !ok {
				return nil
			}
			e := value.(*turnExecution)
			if e.lease == "" || !hmac.Equal(request.sign(e.lease), request.Signature) || request.Generation != e.owner.Generation {
				return nil
			}
			caller, cancel := context.WithTimeout(permission.WithIdentity(ctx, e.owner.UserID, e.owner.TenantID), 10*time.Second)
			defer cancel()
			data, err := s.ChatTurn(caller, e.chatID, e.owner.SessionID, request.TurnID, request.Action)
			if err != nil && data == nil {
				if errors.Is(err, dao.ErrTurnExpired) || errors.Is(err, dao.ErrTurnConflict) || errors.Is(err, errChatConfigChanged) {
					return []byte(`{"status":"rejected"}`)
				}
				return nil
			}
			result, _ := json.Marshal(data)
			return result
		}
		subscribe := func() error { return bus.SubscribeChatTurns(ctx, s.control.instance, handle) }
		if err := subscribe(); err != nil {
			s.control.scanner.Go(func() {
				for delay := time.Second; ; delay = min(2*delay, time.Minute) {
					select {
					case <-ctx.Done():
						return
					case <-time.After(delay):
					}
					if subscribe() == nil {
						return
					}
				}
			})
		}
	}
	s.control.scanner.Go(func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			s.recoverTurns(ctx, "")
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

func (e *turnExecution) publish(frame turnFrame) {
	if e.events == nil {
		return
	}
	if frame.Interaction != nil {
		e.boundary.Add(1)
	}
	caps := e.capabilities()
	frame.Phase, frame.Capabilities, frame.AttemptID = e.phase, &caps, e.owner.AttemptID
	select {
	case e.events <- frame:
	case <-e.done:
	}
}

func (e *turnExecution) ready(canInterrupt bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.phase = turnRunning
	e.caps.Interrupt = canInterrupt
	e.publish(turnFrame{})
}

func (s *ChatSessionService) startExecution(w *completionWriter, chat *entity.Chat) (context.Context, *turnExecution) {
	ctx, cancel := context.WithDeadline(dao.WithTurnOwner(w.ctx, *w.turn), time.UnixMilli(w.turn.Deadline))
	e := &turnExecution{owner: *w.turn, chatID: chat.ID, phase: turnStarting, cancel: cancel, done: make(chan struct{})}
	if w.native && w.stream != nil && s.control != nil {
		e.events = make(chan turnFrame, 16)
		e.config = w.config
		if e.config == "" {
			e.config = chatConfigVersion(ctx, chat)
		}
		if kv := s.control.kv; kv != nil && s.control.bus != nil {
			e.lease = common.GenerateToken()
			_, _ = kv.SetNX(ctx, "chat:turn:"+w.turn.ID, e.lease, time.Minute)
		}
		s.control.live.Store(w.turn.ID, e)
	}
	if w.turn.Generation > 0 {
		var kv *kvrocks.Client
		if s.control != nil {
			kv = s.control.kv
		}
		e.heartbeats.Go(func() { s.heartbeat(e, kv) })
	}
	return context.WithValue(ctx, executionKey{}, e), e
}

func (s *ChatSessionService) heartbeat(e *turnExecution, kv *kvrocks.Client) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.done:
			return
		case <-ticker.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			cancel()
			return
		}
		owner := e.owner
		phase := e.phase
		lastSeq := e.lastSeq.Load()
		e.mu.Unlock()
		if phase == turnWaiting {
			caller := permission.WithIdentity(ctx, owner.UserID, owner.TenantID)
			chat, _, err := s.authorizeTurn(caller, e.chatID, owner.SessionID)
			if err != nil || !turnQuestionsEnabled(owner.TenantID) || validateChatDatasetAccess(caller, chat.KBIDs) != nil || chatConfigVersion(caller, chat) != e.config {
				e.cancel()
			}
		}
		res := dao.DB.WithContext(ctx).Model(&entity.ChatTurn{}).Where("id = ? AND generation = ? AND active_session = ? AND phase <> ?", owner.ID, owner.Generation, owner.SessionID, "deleted").Updates(map[string]any{"heartbeat": time.Now().UnixMilli(), "phase": phase, "attempt_id": owner.AttemptID, "last_seq": lastSeq})
		if res.Error == nil && res.RowsAffected == 1 && e.lease != "" {
			key := "chat:turn:" + owner.ID
			if renewed, err := kv.UpdateLease(ctx, key, e.lease, time.Minute); err == nil && !renewed {
				// A missing routing key can be reclaimed without replacing a different lease.
				_, _ = kv.SetNX(ctx, key, e.lease, time.Minute)
			}
		}
		cancel()
		if res.Error == nil && res.RowsAffected == 0 {
			e.cancel()
			return
		}
	}
}

func (s *ChatSessionService) stopExecution(e *turnExecution) bool {
	close(e.done)
	e.mu.Lock()
	e.closed = true
	stopped := e.phase == turnStopping
	e.mu.Unlock()
	e.cancel()
	e.heartbeats.Wait()
	if s.control != nil {
		s.control.live.Delete(e.owner.ID)
	}
	if e.lease != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.control.kv.UpdateLease(ctx, "chat:turn:"+e.owner.ID, e.lease, 0)
	}
	return stopped
}

// An exit acknowledgement is scoped to the original turn. It grants no
// permission to commit a response or release a superseded generation.
func (e *turnExecution) recordPending(exited bool) {
	if e.owner.Generation == 0 {
		return
	}
	db, owner := dao.DB, e.owner
	record := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		query := db.WithContext(ctx).Model(&entity.ChatTurn{}).Where("id = ? AND active_session = ?", owner.ID, owner.SessionID)
		if exited {
			return query.Update("exited", true).Error
		}
		return query.Where("generation = ? AND phase <> ?", owner.Generation, "deleted").Updates(map[string]any{"phase": "recovering", "error_code": "remote_pending"}).Error
	}
	if err := record(); err != nil && exited {
		go func() {
			for delay := time.Second; ; delay = min(2*delay, time.Minute) {
				time.Sleep(delay)
				if record() == nil {
					return
				}
			}
		}()
	}
}

// ConfirmChatTurnExits makes verified, stranded turns eligible for the next
// recovery scan. Only the scanner may fence the writer and finalize history.
func ConfirmChatTurnExits(ctx context.Context, ids []string) (int64, error) {
	result := dao.DB.WithContext(ctx).Model(&entity.ChatTurn{}).
		Where("id IN ? AND active_session IS NOT NULL AND phase IN ? AND exited = ?", ids, []string{"recovering", "deleted"}, false).
		Updates(map[string]any{"exited": true, "heartbeat": 0})
	return result.RowsAffected, result.Error
}

// Timeouts fence stale writers. A remote task must be reconciled before its
// slot can be released. An operator may attest termination by exact turn ID.
func (s *ChatSessionService) recoverTurns(ctx context.Context, sessionID string) {
	cutoff := time.Now().Add(-90 * time.Second).UnixMilli()
	query := dao.DB.WithContext(ctx).Where("active_session IS NOT NULL AND heartbeat < ?", cutoff)
	if sessionID != "" {
		query = query.Where("session_id = ?", sessionID)
	}
	var turns []entity.ChatTurn
	if query.Order("heartbeat ASC").Limit(100).Find(&turns).Error != nil {
		return
	}
	for _, turn := range turns {
		stale := dao.DB.WithContext(ctx).Model(&entity.ChatTurn{}).Where("id = ? AND generation = ? AND heartbeat < ? AND active_session = ? AND phase = ?", turn.ID, turn.Generation, cutoff, turn.SessionID, turn.Phase)
		if val, ok := s.control.live.Load(turn.ID); ok {
			var count int64
			if err := stale.Count(&count).Error; err == nil && count == 1 {
				val.(*turnExecution).cancel()
			}
			continue
		}
		now := time.Now().UnixMilli()
		phase := "recovering"
		if turn.Phase == "deleted" {
			phase = "deleted"
		}
		result := stale.Updates(map[string]any{"generation": turn.Generation + 1, "phase": phase, "heartbeat": now, "owner": s.control.instance})
		if result.Error != nil || result.RowsAffected != 1 {
			continue
		}
		// A deadline cannot prove that a blocked tool has exited. A fenced
		// executor can attest its own exit after the producer has drained.
		if !turn.Exited && os.Getenv("RAGFLOW_CHAT_CONFIRMED_EXIT") != turn.ID {
			observability.ObserveChatTurn("recovery_pending", 0)
			common.Warn("Chat turn awaiting executor exit confirmation")
			continue
		}
		turn.Generation++
		turn.Owner, turn.Phase, turn.ErrorCode = s.control.instance, turnFailed, "executor_lost"
		_ = s.saveTurn(ctx, &turn, nil, nil)
	}
}
