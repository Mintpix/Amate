package ui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// approvalFormState holds per-request form signals so re-renders never
// reset what the user already typed. Values carry text/number/confirm
// answers; selected carries select/multi choices.
type approvalFormState struct {
	values   map[string]*ui.Signal[string]
	selected map[string]*ui.Signal[[]string]
	err      *ui.Signal[string]
}

func (a *App) approvalFormState(req *protocol.ApprovalRequest) *approvalFormState {
	if st, ok := a.approvalForms[req.ID]; ok {
		return st
	}
	st := &approvalFormState{
		values:   map[string]*ui.Signal[string]{},
		selected: map[string]*ui.Signal[[]string]{},
		err:      ui.NewSignal(""),
	}
	for _, f := range req.Fields {
		st.values[f.ID] = ui.NewSignal(f.Default)
		if f.Kind == protocol.FormFieldMulti {
			st.selected[f.ID] = ui.NewSignalFunc([]string(nil), nil)
		} else {
			st.selected[f.ID] = ui.NewSignalFunc([]string(nil), nil)
		}
	}
	a.approvalForms[req.ID] = st
	return st
}

func (a *App) approvalReasonSignal(id string) *ui.Signal[string] {
	if sig, ok := a.approvalReason[id]; ok {
		return sig
	}
	sig := ui.NewSignal("")
	a.approvalReason[id] = sig
	return sig
}

// draftFormAnswers collects the current form values in field order.
func (a *App) draftFormAnswers(req *protocol.ApprovalRequest, st *approvalFormState) []protocol.FormAnswer {
	out := make([]protocol.FormAnswer, 0, len(req.Fields))
	for _, f := range req.Fields {
		value := ""
		if sig := st.values[f.ID]; sig != nil {
			value = strings.TrimSpace(sig.Peek())
		}
		selected := append([]string(nil), st.selected[f.ID].Peek()...)
		if f.Kind == protocol.FormFieldSelect {
			if value == "" && len(selected) > 0 {
				value = selected[0]
			}
			selected = nil
		}
		out = append(out, protocol.FormAnswer{FieldID: f.ID, Value: value, Selected: selected})
	}
	return out
}

// validateFormLocally mirrors the daemon's required/numeric checks so
// the form shows an inline error before a round trip. The daemon stays
// authoritative and re-validates every submission.
func validateFormLocally(req *protocol.ApprovalRequest, answers []protocol.FormAnswer) string {
	byID := map[string]protocol.FormAnswer{}
	for _, a := range answers {
		byID[a.FieldID] = a
	}
	for _, f := range req.Fields {
		label := strings.TrimSpace(f.Prompt)
		if label == "" {
			label = f.ID
		}
		a := byID[f.ID]
		value := strings.TrimSpace(a.Value)
		switch f.Kind {
		case protocol.FormFieldConfirm:
			if f.Required && !strings.EqualFold(value, "true") {
				return label + " must be confirmed"
			}
		case protocol.FormFieldMulti:
			if f.Required && len(a.Selected) == 0 {
				return label + " requires at least one choice"
			}
		case protocol.FormFieldNumber:
			if value == "" {
				if f.Required {
					return label + " is required"
				}
			} else if n, err := strconv.ParseFloat(value, 64); err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return label + " must be a number"
			}
		case protocol.FormFieldSelect:
			choice := value
			if choice == "" && len(a.Selected) > 0 {
				choice = a.Selected[0]
			}
			if f.Required && choice == "" {
				return label + " is required"
			}
		default:
			if f.Required && value == "" {
				return label + " is required"
			}
		}
	}
	return ""
}

func (a *App) submitApprovalForm(req *protocol.ApprovalRequest) {
	st := a.approvalFormState(req)
	answers := a.draftFormAnswers(req, st)
	if msg := validateFormLocally(req, answers); msg != "" {
		st.err.Set(msg)
		return
	}
	st.err.Set("")
	a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Answers: answers})
}

func (a *App) approvalFormBody(req *protocol.ApprovalRequest) {
	st := a.approvalFormState(req)
	maxH := float32(260)
	if a.narrowViewport() {
		maxH = 200
	}
	ui.ScrollView().Label(T("Question form")).Style(s.Width(s.Fill), s.MaxHeight(maxH)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for _, f := range req.Fields {
				field := f
				label := strings.TrimSpace(field.Prompt)
				if label == "" {
					label = field.ID
				}
				if field.Required {
					label = fmt.Sprintf("%s *", label)
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Semibold),
						s.TextColor(s.Palette.Text), s.Wrap(true))
					switch field.Kind {
					case protocol.FormFieldSelect:
						a.formSelectField(field, st)
					case protocol.FormFieldMulti:
						a.formMultiField(field, st)
					case protocol.FormFieldConfirm:
						a.formConfirmField(field, st)
					case protocol.FormFieldNumber:
						a.formTextField(req, field, st, true)
					default:
						a.formTextField(req, field, st, false)
					}
				})
			}
		})
	})
	ui.Show(func() bool { return st.err.Get() != "" }, func() {
		ui.Text(func() string { return st.err.Get() }).Style(s.FontSize(11),
			s.TextColor(dangerColor), s.Wrap(true))
	})
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		approvalPrimaryButton("Submit answers").OnClick(func() { a.submitApprovalForm(req) })
		approvalGhostButton("Cancel").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
		})
	})
}

func (a *App) formTextField(req *protocol.ApprovalRequest, field protocol.FormField, st *approvalFormState, numeric bool) {
	sig := st.values[field.ID]
	ph := field.Placeholder
	if ph == "" {
		if numeric {
			ph = T("Enter a number…")
		} else {
			ph = T("Type your answer…")
		}
	}
	in := ui.TextInput(sig).Placeholder(ph)
	in.Label(field.Prompt)
	in.Style(s.Width(s.Fill))
	in.OnSubmit(func() { a.submitApprovalForm(req) })
}

func (a *App) formOptionButton(label string, selected func() bool, onTap func()) {
	ui.ButtonBase().Label(label).Style(s.Dynamic(func() s.Attr {
		base := s.Of(s.MinHeight(32), s.Padding(6, 10), s.Radius(8), s.FontSize(12),
			s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(borderColor),
			s.Hover(s.Background(hoverColor), s.BorderColor(s.Palette.Accent)))
		if selected() {
			return s.Of(base, s.Background(selectedColor), s.BorderColor(s.Palette.Accent),
				s.TextColor(s.Palette.Accent))
		}
		return base
	})).OnClick(onTap).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.SingleLine(true))
	})
}

func (a *App) formSelectField(field protocol.FormField, st *approvalFormState) {
	sig := st.selected[field.ID]
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
		for _, opt := range field.Options {
			choice := opt
			a.formOptionButton(choice, func() bool {
				sel := sig.Get()
				return len(sel) > 0 && sel[0] == choice
			}, func() {
				cur := sig.Peek()
				if len(cur) > 0 && cur[0] == choice {
					sig.Set(nil)
					return
				}
				sig.Set([]string{choice})
			})
		}
	})
}

func (a *App) formMultiField(field protocol.FormField, st *approvalFormState) {
	sig := st.selected[field.ID]
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
		for _, opt := range field.Options {
			choice := opt
			a.formOptionButton(choice, func() bool {
				for _, s := range sig.Get() {
					if s == choice {
						return true
					}
				}
				return false
			}, func() {
				cur := append([]string(nil), sig.Peek()...)
				next := make([]string, 0, len(cur)+1)
				found := false
				for _, s := range cur {
					if s == choice {
						found = true
						continue
					}
					next = append(next, s)
				}
				if !found {
					next = append(next, choice)
				}
				sig.Set(next)
			})
		}
	})
}

func (a *App) formConfirmField(field protocol.FormField, st *approvalFormState) {
	sig := st.values[field.ID]
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
		a.formOptionButton("Yes", func() bool {
			return strings.EqualFold(sig.Get(), "true")
		}, func() { sig.Set("true") })
		a.formOptionButton("No", func() bool {
			return strings.EqualFold(sig.Get(), "false")
		}, func() { sig.Set("false") })
	})
}

// approvalPlanReviewBody renders a plan for explicit approval or
// revision. Approving continues; revising sends the instructions back.
func (a *App) approvalPlanReviewBody(req *protocol.ApprovalRequest) {
	plan := req.Plan
	if strings.TrimSpace(plan) == "" {
		plan = req.Message
	}
	ui.ScrollView().Label(T("Plan under review")).Style(s.Width(s.Fill), s.MaxHeight(200),
		s.Background(chromeColor), s.Radius(8),
		s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		ui.Text(plan).Selectable().Style(s.FontSize(12), s.Wrap(true), s.Padding(8),
			s.Width(s.Fill), s.TextColor(s.Palette.Text))
	})
	rev := a.approvalSignal(req.ID)
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Text(T("Revision instructions (optional)")).Style(s.FontSize(10),
			s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		in := ui.TextInput(rev).Placeholder(T("What should change?"))
		in.Label(T("Revision instructions"))
		in.Style(s.Width(s.Fill))
	})
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		approvalPrimaryButton("Approve plan").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
		})
		approvalGhostButton("Request revision").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{
				Allow: false, Value: strings.TrimSpace(rev.Peek()), Reason: "revision requested"})
		})
		approvalGhostButton("Cancel").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
		})
	})
}

// queueBar renders the persisted ordered queue above the composer with
// pause/resume, inline edit, and remove controls. It wraps on narrow
// phones so 390x600 keeps every control reachable.
func (a *App) queueBar() {
	ui.Show(func() bool {
		id := a.activeID.Get()
		tv := a.views[id]
		if tv == nil {
			return false
		}
		return len(tv.Queue.Get()) > 0 || tv.QueuePaused.Get()
	}, func() {
		ui.Column().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.MaxWidth(752), s.Width(s.Fill), s.Dynamic(func() s.Attr {
				if a.narrowViewport() {
					return s.Padding(6, 10)
				}
				return s.Padding(8, 10)
			}), s.Gap(6),
				s.Radius(10), s.Background(popoverColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text(T("Queued")).Style(softBadge(s.Palette.Accent))
					ui.Text(func() string {
						id := a.activeID.Get()
						if tv := a.views[id]; tv != nil {
							n := len(tv.Queue.Get())
							if tv.QueuePaused.Get() {
								if r := tv.QueueReason.Get(); r != "" {
									return Tf("Paused — %s", r)
								}
								return T("Paused")
							}
							return Tf("%d waiting", n)
						}
						return ""
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
						s.Grow(1), s.MinWidth(0), s.Wrap(true))
					ui.ButtonBase().Label(func() string {
						id := a.activeID.Get()
						if tv := a.views[id]; tv != nil && tv.QueuePaused.Get() {
							return T("Resume")
						}
						return T("Pause")
					}).Style(borderedPillStyle()).OnClick(func() { a.toggleQueuePause() }).Children(func() {
						ui.Text(func() string {
							id := a.activeID.Get()
							if tv := a.views[id]; tv != nil && tv.QueuePaused.Get() {
								return T("Resume")
							}
							return T("Pause")
						}).Style(s.SingleLine(true))
					})
				})
				ui.Show(func() bool { return a.queueEditID.Get() != "" }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						in := ui.TextInput(a.queueEditText).Placeholder(T("Update the queued message…"))
						in.OnSubmit(func() { a.submitQueueEdit() })
						in.Style(s.Width(s.Fill))
						in.Label(T("Edit queued message"))
						ui.Show(func() bool { return a.queueErr.Get() != "" }, func() {
							ui.Text(func() string { return a.queueErr.Get() }).Style(
								s.FontSize(11), s.TextColor(dangerColor), s.Wrap(true))
						})
						ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
							approvalPrimaryButton("Save").OnClick(func() { a.submitQueueEdit() })
							approvalGhostButton("Cancel").OnClick(func() {
								a.queueEditID.Set("")
								a.queueErr.Set("")
							})
						})
					})
				})
				ui.Dynamic(func() {
					id := a.activeID.Get()
					tv := a.views[id]
					if tv == nil {
						return
					}
					items := tv.Queue.Get()
					if len(items) == 0 {
						return
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for _, it := range items {
							item := it
							ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
								ui.Text(truncateUTF8Runes(item.Message, 180)).Style(
									s.FontSize(12), s.Grow(1), s.MinWidth(120), s.Wrap(true),
									s.Dynamic(func() s.Attr {
										if a.narrowViewport() {
											return s.MaxLines(1)
										}
										return s.MaxLines(2)
									}), s.Ellipsis("…"))
								ghostPillButtonNamed(Tf("Edit queued message %s", item.ID), T("Edit")).
									Style(borderedPillStyle()).OnClick(func() {
									a.startQueueEdit(id, item)
								})
								ghostPillButtonNamed(Tf("Remove queued message %s", item.ID), T("Remove")).
									Style(borderedPillStyle()).OnClick(func() {
									a.removeQueueItem(id, item.ID)
								})
							})
						}
					})
				})
			})
		})
	})
}

func (a *App) toggleQueuePause() {
	b := a.backend
	id := a.activeID.Peek()
	if b == nil || id == "" {
		return
	}
	tv := a.views[id]
	paused := false
	if tv != nil {
		paused = tv.QueuePaused.Peek()
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "queue-pause:" + id
	valid := func() bool { return a.sessionSeq == ss && a.activeID.Peek() == id }
	a.callError(gen, "Could not update queue", scope, valid, func(ctx context.Context) error {
		return b.PauseQueue(ctx, id, !paused, "")
	}, func() { a.toggleQueuePause() }, nil, nil)
}

func (a *App) startQueueEdit(id string, item protocol.QueuedMessage) {
	a.queueEditID.Set(item.ID)
	a.queueEditText.Set(item.Message)
	a.queueErr.Set("")
	_ = id
}

func (a *App) submitQueueEdit() {
	b := a.backend
	id := a.activeID.Peek()
	itemID := a.queueEditID.Peek()
	text := strings.TrimSpace(a.queueEditText.Peek())
	if b == nil || id == "" || itemID == "" {
		return
	}
	if text == "" {
		a.queueErr.Set(T("Message cannot be empty."))
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "queue-edit:" + itemID
	valid := func() bool { return a.sessionSeq == ss && a.activeID.Peek() == id }
	retry := func() { a.submitQueueEdit() }
	a.callError(gen, "Could not edit queued message", scope, valid, func(ctx context.Context) error {
		return b.EditQueuedMessage(ctx, id, itemID, text)
	}, retry, func() {
		a.queueEditID.Set("")
		a.queueEditText.Set("")
		a.queueErr.Set("")
	}, func(err error) {
		// Rollback: keep the original queue item and the draft intact,
		// surface the reason inline so the edit can be retried.
		a.queueErr.Set(Tf("Edit failed: %s", err.Error()))
	})
}

func (a *App) removeQueueItem(id, itemID string) {
	b := a.backend
	if b == nil || id == "" || itemID == "" {
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "queue-remove:" + itemID
	valid := func() bool { return a.sessionSeq == ss && a.activeID.Peek() == id }
	a.callError(gen, "Could not remove queued message", scope, valid, func(ctx context.Context) error {
		return b.RemoveQueuedMessage(ctx, id, itemID)
	}, func() { a.removeQueueItem(id, itemID) }, nil, nil)
}

// enqueueCurrent appends the composer content to the ordered queue.
// Failure restores the composer text and pending images.
func (a *App) enqueueCurrent() {
	id := a.activeID.Peek()
	th := a.threads[id]
	text := strings.TrimSpace(a.composer.Peek())
	pending := append([]protocol.ImageAttachment(nil), a.pendingImages.Peek()...)
	if id == "" || th == nil || a.sessionReadOnly(id) || (text == "" && len(pending) == 0) {
		return
	}
	b := a.backend
	if b == nil {
		a.showActionError("Could not queue message: not connected to a daemon", "prompt:"+id, func() {
			a.enqueueTo(id, text, pending)
		})
		return
	}
	a.composer.Set("")
	a.drafts[id] = ""
	a.persistDraft(id, "")
	a.pendingImages.Set(nil)
	a.enqueueTo(id, text, pending)
}

func (a *App) enqueueTo(id, text string, images []protocol.ImageAttachment) {
	b := a.backend
	if b == nil || id == "" {
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "prompt:" + id
	valid := func() bool { return a.sessionSeq == ss && a.activeID.Peek() == id && a.threads[id] != nil }
	onFail := func(error) {
		if a.activeID.Peek() == id && a.composer.Peek() == "" {
			a.composer.Set(text)
			a.drafts[id] = text
			a.persistDraft(id, text)
		}
		if a.activeID.Peek() == id && len(a.pendingImages.Peek()) == 0 && len(images) > 0 {
			a.pendingImages.Set(images)
		}
	}
	a.callError(gen, "Could not queue message", scope, valid, func(ctx context.Context) error {
		stored := make([]protocol.ImageAttachment, 0, len(images))
		for _, im := range images {
			att, err := b.UploadImage(ctx, id, im.Name, im.MimeType, im.Data)
			if err != nil {
				return err
			}
			stored = append(stored, att)
		}
		_, err := b.EnqueuePrompt(ctx, id, protocol.QueuePromptRequest{Message: text, Images: stored})
		return err
	}, func() { a.enqueueTo(id, text, images) }, nil, onFail)
}

// forkEditBar shows the inline editor for editing and forking a user
// message. A failed fork keeps the dialog open with its text intact.
func (a *App) forkEditBar() {
	ui.Show(func() bool { return a.forkOpen.Get() && !a.activeReadOnly() }, func() {
		ui.Column().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 10, 0, 10)).Children(func() {
			ui.Column().Style(s.MaxWidth(752), s.Width(s.Fill), s.Padding(10, 12), s.Gap(6),
				s.Radius(10), s.Background(popoverColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Text(T("Edit message & fork")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
				area := ui.TextArea(a.forkText).Lines(2, 6).Placeholder(T("Edit the message before forking…"))
				area.OnSubmit(func() { a.submitFork() })
				area.Style(s.Width(s.Fill))
				area.Label(T("Message to fork"))
				ui.Show(func() bool { return a.forkErr.Get() != "" }, func() {
					ui.Text(func() string { return a.forkErr.Get() }).Style(
						s.FontSize(11), s.TextColor(dangerColor), s.Wrap(true))
				})
				ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
					approvalPrimaryButton("Fork session").Disabled(func() bool {
						return a.forkBusy.Get() || strings.TrimSpace(a.forkText.Get()) == ""
					}).OnClick(func() { a.submitFork() })
					approvalGhostButton("Cancel").Disabled(func() bool {
						return a.forkBusy.Get()
					}).OnClick(func() {
						a.forkOpen.Set(false)
						a.forkErr.Set("")
					})
				})
			})
		})
	})
}

// openForkEditor opens the edit/fork dialog for one user message.
func (a *App) openForkEditor(seq int64, text string) {
	a.forkSeq.Set(seq)
	a.forkText.Set(text)
	a.forkErr.Set("")
	a.forkBusy.Set(false)
	a.forkOpen.Set(true)
}

func (a *App) submitFork() {
	b := a.backend
	id := a.activeID.Peek()
	if b == nil || id == "" || a.forkBusy.Peek() {
		return
	}
	text := strings.TrimSpace(a.forkText.Peek())
	if text == "" {
		a.forkErr.Set(T("Message cannot be empty."))
		return
	}
	seq := a.forkSeq.Peek()
	gen := a.connGen
	ss := a.sessionSeq
	scope := "fork:" + id
	valid := func() bool { return a.sessionSeq == ss && a.activeID.Peek() == id }
	a.forkBusy.Set(true)
	var info protocol.SessionInfo
	a.callError(gen, "Could not fork conversation", scope, valid, func(ctx context.Context) error {
		var err error
		info, err = b.ForkSession(ctx, id, protocol.ForkSessionRequest{Seq: seq, Message: text})
		return err
	}, nil, func() {
		a.forkBusy.Set(false)
		a.forkOpen.Set(false)
		a.forkErr.Set("")
		list := append([]protocol.SessionInfo(nil), a.sessions.Peek()...)
		found := false
		for _, si := range list {
			if si.ID == info.ID {
				found = true
				break
			}
		}
		if info.ID != "" && !found {
			list = append(list, info)
		}
		a.sessionsSeq++
		a.sessions.Set(list)
		a.syncKeepAwake()
		if info.ID != "" {
			if th := a.threads[info.ID]; th != nil {
				th.Info = info
			} else {
				a.threads[info.ID] = NewSessionThread(info)
			}
			a.noteSessionMeta(info)
			a.threadsVer.Set(a.threadsVer.Peek() + 1)
			a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
			a.selectSession(info.ID)
		}
	}, func(err error) {
		// Rollback: keep the editor open with the typed text intact.
		a.forkBusy.Set(false)
		a.forkErr.Set(Tf("Fork failed: %s", err.Error()))
	})
}
