// Chat workspace: message rows, thinking/tool cards, approval bar,
// composer.
package ui

import (
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (a *App) chatBody() {
	ui.DynamicOn(a.activeID.Get, func(id string) {
		if id == "" {
			// Empty state: a centered raised card with the primary
			// actions, as Condr's welcome pane.
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Column().Style(s.Align(s.Center), s.Gap(10), s.Padding(24), s.Radius(12),
					s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
					ui.Icon(iconPty).Style(s.Width(28), s.Height(28), s.TextColor(s.Palette.Accent))
					ui.Text("Amate").Style(s.FontSize(16), s.FontWeight(s.Semibold))
					ui.Text(func() string {
						if a.online.Get() {
							return "Choose a session, or create a new one."
						}
						return "Connect to amated, then choose or create a session."
					}).Style(muted)
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Show(func() bool { return !a.online.Get() }, func() {
							ui.PrimaryButton("Connect").OnClick(func() { a.connectDlg.Set(true) })
						})
						ui.Show(func() bool { return a.online.Get() }, func() {
							ui.PrimaryButton("New session").OnClick(func() { a.newSessDlg.Set(true) })
						})
					})
				})
			})
			return
		}
		tv := a.threadView(id)
		ui.Column().Style(fillStyle).Children(func() {
			ui.ScrollView().Style(s.Grow(1)).FollowEnd().Children(func() {
				// Comfortable centered reading column, max 820 DIPs.
				ui.Column().Style(s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.MaxWidth(780), s.Width(s.Fill), s.Padding(20, 24), s.Gap(14)).Children(func() {
						ui.Show(func() bool { return len(tv.Rows.Get()) == 0 }, func() {
							ui.Text("No messages yet. Send a prompt below.").Style(muted)
						}, func() {
							ui.For(tv.Rows, func(r *ChatRow) string { return r.ID }, func(r *ChatRow) {
								a.chatRow(r)
							})
						})
					})
				})
			})
			ui.For(tv.Pending, func(req *protocol.ApprovalRequest) string { return req.ID }, func(req *protocol.ApprovalRequest) {
				a.approvalBar(req)
			})
			a.composerBar()
		})
	})
}

func (a *App) chatRow(r *ChatRow) {
	switch r.Kind {
	case KindUser:
		// Raised bubble with a hairline border — not a solid accent.
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Text(r.Text).Selectable().Style(s.Padding(9, 14), s.Radius(12),
				s.MaxWidth(580),
				s.Background(raisedColor),
				s.BorderWidth(1), s.BorderColor(borderColor))
		})
	case KindAssistant:
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
			done := ui.NewMemo(func() bool { return !r.Streaming.Get() })
			markdown.Stream(r.Text, done, &a.md)
		})
	case KindThinking:
		// Low-key left hairline + chevron; no card chrome.
		ui.Column().Style(s.Gap(2),
			s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(borderColor),
			s.Padding(2, 0, 2, 8)).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					if r.Expanded.Get() {
						ui.Icon(iconChevronDown).Style(s.Width(10), s.Height(10), s.TextColor(s.Palette.TextMuted))
						return
					}
					ui.Icon(iconChevronRight).Style(s.Width(10), s.Height(10), s.TextColor(s.Palette.TextMuted))
				})
				ui.Text("Thinking").Style(s.FontSize(11), s.FontWeight(s.Semibold), muted)
			})
			ui.Show(r.Expanded, func() {
				ui.Text(r.Text).Style(s.FontSize(12), muted)
			})
		})
	case KindTool:
		// Compact tool card: status glyph, mono name, arg preview,
		// Raw toggle and a fold button; expanded output is dark mono.
		ui.Column().Style(cardStyle, s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(func() *ui.SVG {
					if r.IsError.Get() {
						return iconAlert
					}
					if r.Done.Get() {
						return iconCheck
					}
					return iconDot
				}).Style(s.Width(12), s.Height(12), s.Dynamic(func() s.Attr {
					if r.IsError.Get() {
						return s.TextColor(dangerColor)
					}
					if r.Done.Get() {
						return s.TextColor(successColor)
					}
					return s.TextColor(warningColor)
				}))
				ui.Text(func() string {
					if n := r.ToolName.Get(); n != "" {
						return n
					}
					return "tool"
				}).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Semibold))
				ui.Text(r.ToolArgs).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				ui.ButtonBase().Label(func() string {
					if r.Expanded.Get() {
						return "Hide"
					}
					return "Show"
				}).Style(ghostPillStyle).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
					ui.Text(func() string {
						if r.Expanded.Get() {
							return "Hide"
						}
						return "Show"
					}).Style(s.SingleLine(true))
				})
			})
			ui.Show(r.Expanded, func() {
				ui.Text(r.ToolArgs).Selectable().Style(s.Font("monospace"), s.FontSize(11),
					s.TextColor(s.Palette.TextMuted))
				ui.Show(r.ShowRaw, func() {
					ui.Text(r.Raw).Selectable().Style(toolOutStyle)
				}, func() {
					ui.Text(r.ToolResult).Selectable().Style(toolOutStyle)
				})
				ghostPillButton("Raw").OnClick(func() { r.ShowRaw.Set(!r.ShowRaw.Get()) })
			})
		})
	case KindError:
		ui.Text(r.Text).Style(s.Padding(7, 10), s.Radius(8), s.Gap(0),
			s.BorderWidth(s.Pad(0, 0, 0, 2)), s.BorderColor(dangerColor),
			s.Background(raisedColor), s.TextColor(dangerColor))
	default:
		ui.Text(r.Text).Style(smallMuted)
	}
}

func (a *App) approvalBar(req *protocol.ApprovalRequest) {
	// Centered with the reading column; an amber left stripe marks it.
	// The outer padding keeps its edges aligned with the composer bar.
	ui.Column().Style(s.Align(s.Center), s.Padding(0, 10, 0, 10)).Children(func() {
		ui.Row().Style(s.MaxWidth(820), s.Width(s.Fill), s.Radius(8),
			s.Background(raisedColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.Overflow(s.Clip)).Children(func() {
			ui.Box().Style(s.Width(3), s.Height(s.Fill), s.Background(warningColor))
			ui.Column().Style(s.Padding(10), s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					title := req.Title
					if title == "" {
						title = "Approval needed"
					}
					return title
				}).Style(s.FontWeight(s.Bold))
				ui.Text(req.Message).Style(smallMuted)
				switch req.Kind {
				case protocol.ApprovalSelect:
					ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
						for _, opt := range req.Options {
							value := opt
							ghostPillButton(opt).OnClick(func() {
								a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: value})
							})
						}
					})
					ghostButton("Cancel").OnClick(func() {
						a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
					})
				case protocol.ApprovalInput, protocol.ApprovalEditor:
					sig := a.approvalSignal(req.ID)
					in := ui.TextInput(sig).Placeholder("Answer")
					in.OnSubmit(func() {
						a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: sig.Peek()})
					})
					in.Label("Approval answer")
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.PrimaryButton("Submit").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: sig.Peek()})
						})
						ghostButton("Cancel").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
						})
					})
				default:
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.PrimaryButton("Allow").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
						})
						ghostButton("Deny").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: false, Reason: "denied"})
						})
						ghostButton("Cancel").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
						})
					})
				}
			})
		})
	})
}

func (a *App) composerBar() {
	// Floating rounded bar, centered with the reading column: raised
	// fill, input border, FocusWithin focus ring, icon buttons. The
	// outer padding matches the approval bar so both edges align.
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill),
		s.Padding(8, 10, 10, 10)).Children(func() {
		ui.Row().Style(s.MaxWidth(820), s.Width(s.Fill),
			s.Padding(4, 4, 4, 10), s.Gap(4), s.Align(s.Center), s.Radius(10),
			s.Background(raisedColor),
			s.BorderWidth(1), s.BorderColor(inputBorderColor),
			s.FocusWithin(s.BorderColor(s.Palette.Focus))).Children(func() {
			in := ui.TextInput(a.composer).Placeholder("Message")
			in.OnSubmit(a.sendPrompt)
			in.Label("Message")
			// The rounded container owns the frame; the field itself is
			// fully borderless so there is no double border.
			in.Style(s.Of(borderlessInputStyle(), s.Grow(1)))
			ui.Show(func() bool {
				a.threadsVer.Get()
				th := a.activeThread()
				return th != nil && th.Info.Status == protocol.StatusRunning
			}, func() {
				iconButton(iconSquare, "Stop").Tooltip("Stop").OnClick(a.abortActive)
			})
			ui.ButtonBase().Label("Send").Disabled(func() bool {
				return strings.TrimSpace(a.composer.Get()) == ""
			}).Style(s.Dynamic(func() s.Attr {
				if strings.TrimSpace(a.composer.Get()) == "" {
					return s.Of(ghostIconStyle, s.Opacity(0.45))
				}
				return ghostIconStyle
			})).Tooltip("Send").OnClick(a.sendPrompt).Children(func() {
				ui.Icon(iconSend).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
					if strings.TrimSpace(a.composer.Get()) == "" {
						return s.TextColor(s.Palette.TextMuted)
					}
					return s.TextColor(s.Palette.Accent)
				}))
			})
		})
	})
}
