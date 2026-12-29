//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"amate/internal/protocol"
)

const (
	// maxQueuedMessages bounds the ordered prompt queue per session so a
	// runaway producer cannot grow session metadata without limit.
	maxQueuedMessages = 32
	// maxQueuedMessageBytes bounds one queued prompt's text.
	maxQueuedMessageBytes = 32 * 1024
)

var (
	// ErrQueueFull reports a queue already at maxQueuedMessages.
	ErrQueueFull = errors.New("message queue is full")
	// ErrQueueItemNotFound reports an unknown queued message ID.
	ErrQueueItemNotFound = errors.New("queued message not found")
	// ErrFormInvalid reports a form answer failing required or numeric
	// validation; the pending request stays open for a corrected retry.
	ErrFormInvalid = errors.New("invalid form answer")
	// ErrPromptEmpty reports an empty prompt where text is required.
	ErrPromptEmpty = errors.New("message required")
	// ErrForkPointNotFound reports a fork seq that is not a user message.
	ErrForkPointNotFound = errors.New("fork point is not a user message")
)

func cloneSessionInfo(info protocol.SessionInfo) protocol.SessionInfo {
	out := info
	if len(info.Queue) > 0 {
		out.Queue = make([]protocol.QueuedMessage, len(info.Queue))
		for i, q := range info.Queue {
			out.Queue[i] = q
			if len(q.Images) > 0 {
				out.Queue[i].Images = append([]protocol.ImageAttachment(nil), q.Images...)
			}
		}
	} else {
		out.Queue = nil
	}
	return out
}

func queueStateOf(info protocol.SessionInfo) *protocol.QueueState {
	qs := &protocol.QueueState{Paused: info.QueuePaused, PausedReason: info.QueuePausedReason}
	if len(info.Queue) > 0 {
		qs.Items = make([]protocol.QueuedMessage, len(info.Queue))
		copy(qs.Items, info.Queue)
	}
	return qs
}

func newQueueID() string {
	return fmt.Sprintf("q-%d", time.Now().UnixNano())
}

// applyQueueChange mutates one session's persisted queue atomically.
// The mutation runs on a copy; a validation or metadata write failure
// leaves the live and persisted state untouched (rollback), and only a
// committed change emits queue.changed with the complete new snapshot.
func (m *Manager) applyQueueChange(id string, ms *managedSession, mutate func(info *protocol.SessionInfo) error) (*protocol.QueueState, error) {
	m.persistMu.RLock()
	defer m.persistMu.RUnlock()
	ms.evMu.Lock()
	defer ms.evMu.Unlock()

	m.mu.Lock()
	if !m.ownsSessionLocked(id, ms) {
		m.mu.Unlock()
		return nil, os.ErrNotExist
	}
	before := cloneSessionInfo(ms.info)
	next := cloneSessionInfo(ms.info)
	if err := mutate(&next); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	next.UpdatedAt = time.Now()
	if err := m.store.SaveSession(next); err != nil {
		// Metadata write failed: restore the in-memory snapshot so an
		// edit failure never leaves a half-applied queue behind.
		ms.info = before
		m.mu.Unlock()
		return nil, err
	}
	ms.info = next
	qs := queueStateOf(next)
	stored, aerr := m.store.AppendEvent(protocol.Event{
		SessionID: id, Type: protocol.EventQueueChanged, Queue: qs})
	if aerr == nil {
		ms.info.LastSeq = stored.Seq
		close(ms.notifyCh)
		ms.notifyCh = make(chan struct{})
	} else {
		// The queue is already durable in meta.json; a failed change
		// notification is logged, not treated as an edit failure.
		log.Printf("amated: persist queue event for %s: %v", id, aerr)
	}
	snapshot := cloneSessionInfo(ms.info)
	m.mu.Unlock()
	if err := m.store.SaveSession(snapshot); err != nil {
		// Keep the committed queue; LastSeq recovers from events.jsonl.
		log.Printf("amated: save session %s after queue change: %v", id, err)
	}
	m.NotifySessionsChanged()
	return qs, nil
}

func validateQueuedText(message string) error {
	if strings.TrimSpace(message) == "" {
		return ErrPromptEmpty
	}
	if len(message) > maxQueuedMessageBytes {
		return fmt.Errorf("message exceeds %d bytes", maxQueuedMessageBytes)
	}
	return nil
}

// EnqueuePrompt appends one prompt to the session's ordered queue. It
// is persisted with the session metadata so reconnects and daemon
// restarts keep the queue intact.
func (m *Manager) EnqueuePrompt(ctx context.Context, id string, req protocol.QueuePromptRequest) (protocol.QueuedMessage, error) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return protocol.QueuedMessage{}, rerr
	}
	defer release()
	ms := m.session(id)
	if ms == nil {
		// A stored but stopped session has no runtime to dispatch to.
		if _, err := m.store.LoadSession(id); err == nil {
			return protocol.QueuedMessage{}, errors.New("session is not active")
		}
		return protocol.QueuedMessage{}, os.ErrNotExist
	}
	if err := validateQueuedText(req.Message); err != nil {
		if len(req.Images) == 0 {
			return protocol.QueuedMessage{}, err
		}
	}
	item := protocol.QueuedMessage{
		ID:        newQueueID(),
		Message:   req.Message,
		Images:    append([]protocol.ImageAttachment(nil), req.Images...),
		CreatedAt: time.Now(),
	}
	_, err := m.applyQueueChange(id, ms, func(info *protocol.SessionInfo) error {
		if len(info.Queue) >= maxQueuedMessages {
			return ErrQueueFull
		}
		info.Queue = append(info.Queue, item)
		return nil
	})
	if err != nil {
		return protocol.QueuedMessage{}, err
	}
	go m.kickQueued(id)
	return item, nil
}

// EditQueuedMessage replaces the text of one queued prompt. Failure
// leaves the stored and live queue unchanged.
func (m *Manager) EditQueuedMessage(ctx context.Context, id, itemID, message string) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	defer release()
	if err := validateQueuedText(message); err != nil {
		return err
	}
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	_, err := m.applyQueueChange(id, ms, func(info *protocol.SessionInfo) error {
		for i := range info.Queue {
			if info.Queue[i].ID == itemID {
				info.Queue[i].Message = message
				return nil
			}
		}
		return ErrQueueItemNotFound
	})
	return err
}

// RemoveQueuedMessage deletes one queued prompt.
func (m *Manager) RemoveQueuedMessage(ctx context.Context, id, itemID string) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	defer release()
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	_, err := m.applyQueueChange(id, ms, func(info *protocol.SessionInfo) error {
		for i := range info.Queue {
			if info.Queue[i].ID == itemID {
				info.Queue = append(info.Queue[:i], info.Queue[i+1:]...)
				return nil
			}
		}
		return ErrQueueItemNotFound
	})
	return err
}

// PauseQueue pauses or resumes automatic dispatch. Resuming kicks the
// next queued prompt when the session can accept it.
func (m *Manager) PauseQueue(ctx context.Context, id string, paused bool, reason string) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	defer release()
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	_, err := m.applyQueueChange(id, ms, func(info *protocol.SessionInfo) error {
		info.QueuePaused = paused
		if paused {
			info.QueuePausedReason = strings.TrimSpace(reason)
		} else {
			info.QueuePausedReason = ""
		}
		return nil
	})
	if err == nil && !paused {
		go m.kickQueued(id)
	}
	return err
}

// kickQueued starts a dispatch attempt when the session is ready to
// accept the next queued prompt.
func (m *Manager) kickQueued(id string) {
	ms := m.session(id)
	if ms == nil {
		return
	}
	m.mu.Lock()
	ready := m.ownsSessionLocked(id, ms) && !ms.dispatching &&
		len(ms.info.Queue) > 0 && !ms.info.QueuePaused && len(ms.pending) == 0 &&
		queueAcceptable(ms.info.Status)
	m.mu.Unlock()
	if ready {
		m.dispatchQueued(id, ms)
	}
}

func queueAcceptable(status protocol.SessionStatus) bool {
	return status == protocol.StatusIdle || status.Settled()
}

// dispatchQueued pops the head of the queue and hands it to the
// runtime. A failed send restores the item at the front and pauses the
// queue with the failure reason so nothing is silently dropped.
func (m *Manager) dispatchQueued(id string, ms *managedSession) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return
	}
	defer release()

	m.persistMu.RLock()
	ms.evMu.Lock()
	m.mu.Lock()
	if !m.ownsSessionLocked(id, ms) || ms.dispatching || len(ms.info.Queue) == 0 ||
		ms.info.QueuePaused || len(ms.pending) > 0 || !queueAcceptable(ms.info.Status) {
		m.mu.Unlock()
		ms.evMu.Unlock()
		m.persistMu.RUnlock()
		return
	}
	item := ms.info.Queue[0]
	next := cloneSessionInfo(ms.info)
	next.Queue = append([]protocol.QueuedMessage(nil), next.Queue[1:]...)
	next.UpdatedAt = time.Now()
	if err := m.store.SaveSession(next); err != nil {
		m.mu.Unlock()
		ms.evMu.Unlock()
		m.persistMu.RUnlock()
		return
	}
	ms.info = next
	ms.dispatching = true
	qs := queueStateOf(next)
	stored, aerr := m.store.AppendEvent(protocol.Event{
		SessionID: id, Type: protocol.EventQueueChanged, Queue: qs})
	if aerr == nil {
		ms.info.LastSeq = stored.Seq
		close(ms.notifyCh)
		ms.notifyCh = make(chan struct{})
	}
	m.mu.Unlock()
	ms.evMu.Unlock()
	m.persistMu.RUnlock()
	if aerr != nil {
		log.Printf("amated: persist queue dispatch for %s: %v", id, aerr)
	}
	m.NotifySessionsChanged()

	ctx, cancel := m.operationContext(context.Background())
	defer cancel()
	payload, perr := m.queuedPayloads(id, item.Images)
	var sendErr error
	switch {
	case perr != nil:
		sendErr = perr
	case len(payload) == 0:
		sendErr = ms.runtime.SendPrompt(ctx, item.Message, false)
	default:
		if ir, ok := ms.runtime.(ImagePromptRuntime); ok {
			sendErr = ir.SendPromptImages(ctx, item.Message, false, payload)
		} else {
			sendErr = ErrUnsupported
		}
	}
	if sendErr == nil {
		return
	}
	// Restore the item at the front and pause the queue with the
	// failure reason so the user sees why dispatch stopped.
	m.persistMu.RLock()
	ms.evMu.Lock()
	m.mu.Lock()
	if m.ownsSessionLocked(id, ms) {
		restored := cloneSessionInfo(ms.info)
		restored.Queue = append([]protocol.QueuedMessage{item}, restored.Queue...)
		restored.QueuePaused = true
		restored.QueuePausedReason = "dispatch failed: " + sendErr.Error()
		restored.UpdatedAt = time.Now()
		ms.info = restored
		ms.dispatching = false
		qs := queueStateOf(restored)
		if err := m.store.SaveSession(restored); err == nil {
			if stored, aerr := m.store.AppendEvent(protocol.Event{
				SessionID: id, Type: protocol.EventQueueChanged, Queue: qs}); aerr == nil {
				ms.info.LastSeq = stored.Seq
				close(ms.notifyCh)
				ms.notifyCh = make(chan struct{})
			}
		}
	} else {
		ms.dispatching = false
	}
	m.mu.Unlock()
	ms.evMu.Unlock()
	m.persistMu.RUnlock()
	m.NotifySessionsChanged()
}

// queuedPayloads expands stored image metadata into prompt payloads.
func (m *Manager) queuedPayloads(id string, images []protocol.ImageAttachment) ([]protocol.ImageAttachment, error) {
	if len(images) == 0 {
		return nil, nil
	}
	out := make([]protocol.ImageAttachment, 0, len(images))
	for _, im := range images {
		p, err := m.store.imagePayload(id, im)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ForkSession creates a new session from one user message of an
// existing session, optionally replacing its text. When starting the
// fork fails, the partially created session is stopped and archived so
// a failed fork never leaves a live orphan.
func (m *Manager) ForkSession(ctx context.Context, id string, req protocol.ForkSessionRequest) (protocol.SessionInfo, error) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return protocol.SessionInfo{}, rerr
	}
	defer release()
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()

	var src protocol.SessionInfo
	if live, ok := m.GetSession(id); ok {
		src = live
	} else {
		stored, err := m.store.LoadSession(id)
		if err != nil {
			return protocol.SessionInfo{}, err
		}
		src = stored
	}
	events, err := m.store.ReadEventsSince(id, 0)
	if err != nil {
		return protocol.SessionInfo{}, fmt.Errorf("read conversation history: %w", err)
	}
	var source *protocol.Event
	for i := range events {
		ev := &events[i]
		if ev.Type != protocol.EventUserMessage {
			continue
		}
		if req.Seq == 0 || ev.Seq == req.Seq {
			source = ev
			if req.Seq != 0 {
				break
			}
		}
	}
	if source == nil {
		return protocol.SessionInfo{}, ErrForkPointNotFound
	}
	text := source.Text
	if strings.TrimSpace(req.Message) != "" {
		text = req.Message
	}
	if strings.TrimSpace(text) == "" && len(source.Images) == 0 {
		return protocol.SessionInfo{}, ErrPromptEmpty
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = src.Name + " (fork)"
	}
	forked, err := m.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent:           src.Agent,
		Name:            name,
		Cwd:             src.Cwd,
		ApprovalMode:    src.ApprovalMode,
		ParentSessionID: id,
	})
	if err != nil {
		return protocol.SessionInfo{}, err
	}
	rollback := func(cause error) (protocol.SessionInfo, error) {
		if derr := m.DeleteSession(ctx, forked.ID); derr != nil {
			log.Printf("amated: rollback fork %s: %v", forked.ID, derr)
		}
		if _, aerr := m.ArchiveSession(ctx, forked.ID, true); aerr != nil {
			log.Printf("amated: archive rolled-back fork %s: %v", forked.ID, aerr)
		}
		return protocol.SessionInfo{}, cause
	}
	var images []protocol.ImageAttachment
	if req.Message == "" && len(source.Images) > 0 {
		for _, im := range source.Images {
			_, raw, lerr := m.store.loadImage(id, im.ID)
			if lerr != nil {
				return rollback(fmt.Errorf("copy fork image: %w", lerr))
			}
			att, serr := m.store.saveImage(forked.ID, im.Name, im.MimeType, base64.StdEncoding.EncodeToString(raw))
			if serr != nil {
				return rollback(fmt.Errorf("copy fork image: %w", serr))
			}
			images = append(images, att)
		}
	}
	if err := m.SendPromptImages(ctx, forked.ID, text, false, images); err != nil {
		return rollback(err)
	}
	info, ok := m.GetSession(forked.ID)
	if !ok {
		info = forked
	}
	return info, nil
}

// ValidateFormAnswers validates form answers against the request's
// fields and returns the canonical answers in field order.
func ValidateFormAnswers(req *protocol.ApprovalRequest, answers []protocol.FormAnswer) ([]protocol.FormAnswer, error) {
	if req == nil {
		return nil, fmt.Errorf("%w: missing request", ErrFormInvalid)
	}
	byID := make(map[string]protocol.FormAnswer, len(answers))
	for _, a := range answers {
		byID[a.FieldID] = a
	}
	known := make(map[string]bool, len(req.Fields))
	out := make([]protocol.FormAnswer, 0, len(req.Fields))
	for _, f := range req.Fields {
		known[f.ID] = true
		a, ok := byID[f.ID]
		label := strings.TrimSpace(f.Prompt)
		if label == "" {
			label = f.ID
		}
		value := strings.TrimSpace(a.Value)
		selected := make([]string, 0, len(a.Selected))
		for _, s := range a.Selected {
			if strings.TrimSpace(s) != "" {
				selected = append(selected, s)
			}
		}
		switch f.Kind {
		case protocol.FormFieldConfirm:
			truthy := strings.EqualFold(value, "true") || strings.EqualFold(value, "yes") ||
				strings.EqualFold(value, "on") || value == "1"
			if truthy {
				value = "true"
			} else {
				value = "false"
			}
			if f.Required && !truthy {
				return nil, fmt.Errorf("%w: %s must be confirmed", ErrFormInvalid, label)
			}
			selected = nil
		case protocol.FormFieldNumber:
			if value == "" {
				if f.Required {
					return nil, fmt.Errorf("%w: %s is required", ErrFormInvalid, label)
				}
			} else {
				n, err := strconv.ParseFloat(value, 64)
				if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
					return nil, fmt.Errorf("%w: %s must be a number", ErrFormInvalid, label)
				}
			}
			selected = nil
		case protocol.FormFieldSelect:
			choice := value
			if choice == "" && len(selected) > 0 {
				choice = selected[0]
			}
			if choice == "" {
				if f.Required {
					return nil, fmt.Errorf("%w: %s is required", ErrFormInvalid, label)
				}
			} else if len(f.Options) > 0 && !containsString(f.Options, choice) {
				return nil, fmt.Errorf("%w: %s has an unknown option %q", ErrFormInvalid, label, choice)
			}
			value = choice
			selected = nil
		case protocol.FormFieldMulti:
			for _, s := range selected {
				if len(f.Options) > 0 && !containsString(f.Options, s) {
					return nil, fmt.Errorf("%w: %s has an unknown option %q", ErrFormInvalid, label, s)
				}
			}
			if f.Required && len(selected) == 0 {
				return nil, fmt.Errorf("%w: %s requires at least one choice", ErrFormInvalid, label)
			}
			value = ""
		default:
			if f.Required && value == "" {
				return nil, fmt.Errorf("%w: %s is required", ErrFormInvalid, label)
			}
			selected = nil
		}
		_ = ok
		out = append(out, protocol.FormAnswer{FieldID: f.ID, Value: value, Selected: selected})
	}
	for id := range byID {
		if !known[id] {
			return nil, fmt.Errorf("%w: unknown field %q", ErrFormInvalid, id)
		}
	}
	return out, nil
}

func containsString(list []string, v string) bool {
	return slices.Contains(list, v)
}

// autoResolveApproval clears a tool-permission request whose tool name
// was already approved for this session. It runs off the broadcast path
// so the adapter can emit approval.resolved without re-entering the
// session event lock.
func (m *Manager) autoResolveApproval(sid string, ms *managedSession, ap *protocol.ApprovalRequest) {
	release, err := m.beginWrite()
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := m.operationContext(context.Background())
	defer cancel()
	m.mu.Lock()
	_, still := ms.pending[ap.ID]
	owned := m.ownsSessionLocked(sid, ms)
	m.mu.Unlock()
	if !owned || !still {
		return
	}
	if err := ms.runtime.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: ap.ID, Allow: true, Scope: "session"}); err != nil {
		log.Printf("amated: auto-approve %s: %v", ap.ID, err)
	}
}
