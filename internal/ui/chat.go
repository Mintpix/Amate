// Chat workspace: message rows, thinking/tool cards, Q&A and permission
// cards, answered traces, composer.
package ui

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (a *App) emptyWorkspaceShortcuts() {
	ui.DynamicOn(a.workspacesVer.Get, func(_ int) {
		ws := a.workspaceList()
		if len(ws) == 0 {
			return
		}
		if len(ws) > 3 {
			ws = ws[:3]
		}
		ui.Text(T("Workspaces")).Style(s.FontSize(11), s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.Align(s.Start))
		for _, w := range ws {
			workspace := w
			name := workspaceDisplayName(workspace)
			ui.ButtonBase().Label(T("Start session in ") + name).
				Style(s.Of(surfaceCard(8, 10), s.Width(s.Fill), s.Justify(s.Start),
					s.Hover(s.Background(hoverColor)), microMotion())).
				OnClick(func() { a.openNewSessionDialogAt(workspace.Path) }).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(0)).Children(func() {
					ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Medium),
						s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(workspace.Path).Style(s.FontSize(10), s.Font("monospace"),
						s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
		}
	})
}

func (a *App) emptyRecentConversations() {
	ui.DynamicOn(a.sessionsVer.Get, func(_ int) {
		list := append([]protocol.SessionInfo(nil), a.sessions.Peek()...)
		if len(list) == 0 {
			return
		}
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].UpdatedAt.After(list[j].UpdatedAt)
		})
		if len(list) > 3 {
			list = list[:3]
		}
		ui.Text(T("Recent conversations")).Style(s.FontSize(11), s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.Align(s.Start))
		for _, item := range list {
			si := item
			title := sessionTitle(si)
			ui.ButtonBase().Label(T("Open recent conversation: ") + title).
				Style(s.Of(surfaceCard(8, 10), s.Width(s.Fill), s.Justify(s.Start),
					s.Hover(s.Background(hoverColor)), microMotion())).
				OnClick(func() { a.selectSession(si.ID) }).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Medium), s.Grow(1),
						s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(statusLabel(si.Status)).Style(s.FontSize(10),
						s.TextColor(s.Palette.TextMuted))
				})
			})
		}
	})
}

func (a *App) chatBody() {
	ui.DynamicOn(a.activeID.Get, func(id string) {
		if id == "" {
			// Empty state: workspace-first dashboard with recent
			// conversations and workspace shortcuts, plus the primary
			// actions, as in the welcome pane.
			ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.MinHeight(s.Percent(100)), s.Width(s.Fill),
					s.Align(s.Center), s.Justify(s.Center), s.Padding(16)).Children(func() {
					a.actionErrorStrip()
					ui.Column().Style(s.Align(s.Center), s.Gap(10), s.Padding(22, 24),
						s.MaxWidth(460), s.Width(s.Fill),
						s.Radius(16), s.Background(popoverColor),
						s.BorderWidth(1), s.BorderColor(borderColor),
						s.Shadow(shadowFloating)).Children(func() {
						iconTile(iconPty, s.Palette.Accent, 44, 22)
						ui.Text("Amate").Style(s.FontSize(20), s.FontWeight(s.Bold),
							s.LetterSpacing(-0.2))
						ui.Text(func() string {
							if a.online.Get() {
								return T("No session selected.")
							}
							return T("Not connected.")
						}).Style(muted, s.Wrap(true))
						ui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.Center)).Children(func() {
							ui.Show(func() bool { return !a.online.Get() }, func() {
								primaryButton("Connect").OnClick(a.openConnectDialog)
							})
							ui.Show(func() bool { return a.online.Get() }, func() {
								primaryButton("New session").OnClick(a.openNewSessionDialog)
								ghostButton("Past conversations").OnClick(a.openHistory)
							})
						})
						ui.Show(func() bool { return a.online.Get() }, func() {
							a.emptyWorkspaceShortcuts()
							a.emptyRecentConversations()
						})
					})
				})
			})
			return
		}
		tv := a.threadView(id)
		ui.Column().Style(fillStyle).Children(func() {
			ui.Show(tv.FindOpen.Get, func() { a.chatFindBar(id) })
			ui.Show(tv.HasEarlier.Get, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(4, 10, 0, 10)).Children(func() {
					ghostPillButton("Load earlier messages").
						OnClick(func() { a.loadEarlierChat(id) })
				})
			})
			ui.DynamicOn(a.autoScroll.Get, func(follow bool) {
				scroll := ui.ScrollView().TrackScroll(tv.ChatScroll).Style(s.Grow(1))
				if follow {
					scroll = scroll.FollowEnd()
				}
				tv.chatScrollEl = scroll
				scroll.Children(func() {
					// Comfortable centered reading column, max 820 DIPs.
					ui.Column().Style(s.Align(s.Center)).Children(func() {
						ui.Column().Style(s.MaxWidth(752), s.Width(s.Fill), s.Padding(16, 22), s.Gap(10)).Children(func() {
							ui.Show(func() bool {
								return len(tv.VisibleRows.Get()) == 0 && !a.threadRunning(id)
							}, func() {
								ui.Column().Style(s.Width(s.Fill), s.MinHeight(s.Percent(100)),
									s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(48, 16)).Children(func() {
									ui.Show(a.activeReadOnly, func() {
										iconTile(iconHistory, s.Palette.TextMuted, 40, 18)
									}, func() {
										iconTile(iconSend, s.Palette.TextMuted, 40, 18)
									})
									ui.Text(func() string {
										if a.activeReadOnly() {
											return T("No messages recorded in this conversation.")
										}
										return T("No messages yet.")
									}).Style(muted, s.FontSize(14), s.SingleLine(true), s.Ellipsis("…"))
								})
							}, func() {
								ui.For(tv.VisibleRows, func(r *ChatRow) string { return r.ID }, func(r *ChatRow) {
									a.chatRow(r, id)
								})
							})
							a.runningStatusStrip()
						})
					})
				})
			})
			ui.Show(tv.HasLater.Get, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 10, 4, 10)).Children(func() {
					ghostPillButton("Load newer messages").
						OnClick(func() { a.loadNewerChat(id) })
				})
			})
			// Long conversations show jump controls only while the
			// reader is scrolled away from the newest message.
			ui.Show(func() bool {
				sc := tv.ChatScroll
				return sc.MaxY()-sc.Y() > 12
			}, func() {
				ui.Column().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(6, 16, 8, 16), s.Gap(4)).Children(func() {
					ui.Show(func() bool { return tv.NewBelow.Get() > 0 }, func() {
						ui.ButtonBase().Label(Tf("%d new messages", tv.NewBelow.Get())).Style(s.Of(ghostPillStyle,
							s.Background(accentSoftColor), s.BorderWidth(1), s.BorderColor(s.Palette.Accent),
							s.Shadow(shadowFloating), s.Radius(999), s.Padding(4, 10))).
							Tooltip(T("Jump to first unread message")).
							OnClick(func() { a.jumpToUnread(id) }).Children(func() {
							ui.Icon(iconChevronDown).Style(s.Width(11), s.Height(11))
							ui.Text(Tf("%d new messages", tv.NewBelow.Get())).Style(s.SingleLine(true), s.FontSize(11))
						})
					})
					ui.ButtonBase().Label(T("Scroll to bottom")).Style(s.Of(ghostPillStyle,
						s.Background(popoverColor), s.BorderWidth(1), s.BorderColor(borderColor),
						s.Shadow(shadowFloating), s.Radius(999), s.Padding(4, 10))).
						Tooltip("Jump to the newest message").
						OnClick(func() { a.jumpToLatest(id) }).Children(func() {
						ui.Icon(iconChevronDown).Style(s.Width(11), s.Height(11))
						ui.Text(T("Scroll to bottom")).Style(s.SingleLine(true), s.FontSize(11))
					})
				})
			})
			ui.Show(func() bool { return len(tv.Pending.Get()) > 0 }, func() {
				ui.ScrollView().Label(T("Pending approvals")).Style(s.Width(s.Fill),
					s.Dynamic(func() s.Attr { return s.MaxHeight(approvalStackMaxHeight()) })).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.For(tv.Pending, func(req *protocol.ApprovalRequest) string { return req.ID }, func(req *protocol.ApprovalRequest) {
							a.approvalBar(req)
						})
					})
				})
			})
			a.agyStartupHint(id)
			a.reconnectStrip()
			a.actionErrorStrip()
			a.composerBar()
		})
	})
}

func (a *App) chatFindBar(id string) {
	tv := a.threadView(id)
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 12),
		s.Background(chromeColor), s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderColor)).Children(func() {
		in := ui.TextInput(tv.FindQuery).Placeholder(T("Find in conversation"))
		in.Label(T("Search this conversation"))
		in.Style(s.Grow(1), s.MinWidth(0))
		in.OnChange(func() { a.updateChatFind(id) })
		in.OnSubmit(func() { a.findNextMatch(id, 1) })
		ui.Show(func() bool { return tv.FindStatus.Get() != "" }, func() {
			ui.Text(tv.FindStatus).Style(smallMuted)
		})
		ghostPillButton("Previous").Label(T("Previous match")).
			OnClick(func() { a.findNextMatch(id, -1) })
		ghostPillButton("Next").Label(T("Next match")).
			OnClick(func() { a.findNextMatch(id, 1) })
		ghostIconButton(iconClose, T("Close search")).OnClick(func() { a.closeChatFind(id) })
	})
}

// chatRow wraps one row so its laid-out element can be scrolled into
// view by find, unread jump, and restored reading positions.
func (a *App) markdownCodeBlock(b *markdown.CodeBlockView) {
	sc := a.activeScheme()
	a.renderMarkdownCodeBlock(b, sc.Raised, sc.Border, sc.Muted)
}

func (a *App) renderMarkdownCodeBlock(b *markdown.CodeBlockView, background, border, muted s.Color) {
	label := "Code"
	if b.Language != "" {
		label += ", " + b.Language
	}
	ui.Column().Style(s.Background(background), s.BorderWidth(1), s.BorderColor(border),
		s.Radius(8), s.Overflow(s.Clip)).Role(ui.RoleGroup).Label(label).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(36), s.Gap(8), s.Align(s.Center), s.Padding(2, 8, 2, 12),
			s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(border)).Children(func() {
			if b.Language == "" {
				ui.Text(T("Code")).Unselectable().Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(muted))
			} else {
				ui.Text(b.Language).Unselectable().Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(muted))
			}
			ui.Spacer()
			b.CopyButton().Style(s.MinHeight(32), s.Padding(4, 10), s.Radius(6))
		})
		b.Body().Style(s.Padding(4, 0, 0, 0))
	})
}

func (a *App) chatThinkingCard(r *ChatRow) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		ui.ButtonBase().Label(func() string {
			if r.Streaming.Get() {
				return T("Thinking…")
			}
			return T("Thinking")
		}).Style(s.Of(ghostPillStyle, s.Width(s.Fill), s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				if a.narrowViewport() {
					return s.MinHeight(32)
				}
				return s.MinHeight(28)
			}), s.Padding(4, 6))).
			OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					if r.Expanded.Get() {
						ui.Icon(iconChevronDown).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted))
						return
					}
					ui.Icon(iconChevronRight).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted))
				})
				ui.Show(r.Streaming.Get, func() {
					breathingDot(6, s.Palette.Accent)
				})
				ui.Text(func() string {
					if r.Streaming.Get() {
						return T("Thinking…")
					}
					return T("Thinking")
				}).Style(s.FontSize(12), s.FontWeight(s.Medium), muted)
			})
		})
		ui.Show(r.Expanded, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 2, 10),
				s.BorderWidth(s.Pad(0, 0, 0, 2)), s.BorderColor(borderColor)).Children(func() {
				ui.ScrollView().Label(T("Thinking details")).Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
					ui.Text(r.Text).Selectable().Style(s.FontSize(12), s.LineHeight(1.45),
						s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.Wrap(true))
				})
			})
		})
	})
}

func (a *App) chatRow(r *ChatRow, sid string) {
	tv := a.views[sid]
	el := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.NoShrink(true)).Children(func() {
		a.chatRowBody(r, sid)
	})
	if tv != nil {
		tv.rowEls[r.ID] = el
		if tv.pendingScrollID == r.ID {
			tv.pendingScrollID = ""
			el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: tv.pendingAlign})
		}
	}
}

func (a *App) chatRowBody(r *ChatRow, sid string) {
	switch r.Kind {
	case KindUser:
		// Neutral raised bubble aligned right: 82% of the desktop
		// reading column, 94% on narrow screens.
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			bubble := s.Dynamic(func() s.Attr {
				if a.narrowViewport() {
					return s.MaxWidth(s.Percent(94))
				}
				return s.MaxWidth(s.Percent(82))
			})
			ui.Column().Style(s.Align(s.End), s.Gap(6), bubble).Children(func() {
				ui.Show(func() bool { return r.Text.Get() != "" }, func() {
					ui.Text(r.Text).Selectable().Style(s.Padding(8, 13), s.Radius(10),
						s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor))
				})
				ui.Dynamic(func() {
					imgs := r.Images.Get()
					if len(imgs) == 0 {
						return
					}
					ui.Row().Style(s.Gap(6), s.Wrap(true), s.Justify(s.End)).Children(func() {
						for _, im := range imgs {
							a.imageThumb(sid, im, 160, 120)
						}
					})
				})
				ui.Show(func() bool {
					return r.Seq > 0 && !a.sessionReadOnly(sid)
				}, func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Justify(s.End)).Children(func() {
						ghostPillButtonNamed(T("Edit & fork message"), T("Edit & fork")).OnClick(func() {
							a.openForkEditor(r.Seq, r.Text.Peek())
						})
					})
				})
			})
		})
	case KindAssistant:
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
			text := ui.NewMemo(func() string { return cleanAssistantText(r.Text.Get()) })
			done := ui.NewMemo(func() bool { return !r.Streaming.Get() })
			ui.Show(func() bool { return text.Get() != "" || r.Streaming.Get() }, func() {
				markdown.Stream(text, done, &a.md)
			})
			ui.Show(func() bool { return !r.Streaming.Get() && text.Get() != "" }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					ui.ButtonBase().Label(func() string {
						if r.Copied.Get() {
							return T("Copied")
						}
						return T("Copy")
					}).Style(s.Dynamic(func() s.Attr {
						if r.Copied.Get() {
							return s.Of(ghostPillStyle, s.TextColor(successColor))
						}
						return ghostPillStyle
					})).Tooltip(T("Copy reply")).OnClick(func() { a.copyReply(r) }).Children(func() {
						ui.Dynamic(func() {
							if r.Copied.Get() {
								ui.Icon(iconCheck).Style(s.Width(11), s.Height(11))
								return
							}
							ui.Icon(iconCopy).Style(s.Width(11), s.Height(11))
						})
						ui.Text(func() string {
							if r.Copied.Get() {
								return T("Copied")
							}
							return T("Copy")
						}).Style(s.SingleLine(true))
					})
				})
			})
		})
	case KindThinking:
		a.chatThinkingCard(r)
	case KindTool:
		a.chatToolCard(r)
	case KindDecision:
		rec := r.Decision.Get()
		ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Gap(4),
			s.Background(chromeColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(iconCheck).Style(s.Width(11), s.Height(11), s.TextColor(successColor))
				ui.Text(T("Answered")).Style(s.FontSize(10), s.FontWeight(s.Semibold),
					s.TextColor(successColor), s.LetterSpacing(0.2))
				ui.Text(func() string { return approvalKindLabel(rec.Kind) }).Style(s.FontSize(10), muted)
			})
			ui.Text(rec.Title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Wrap(true))
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text("→").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				ui.Text(rec.Answer).Style(s.FontSize(12), s.TextColor(s.Palette.Accent),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
	case KindError:
		a.chatErrorCard(r, sid)
	default:
		ui.Text(r.Text).Style(smallMuted)
	}
}

func (a *App) chatToolCard(r *ChatRow) {
	ui.Column().Style(s.Dynamic(func() s.Attr {
		if r.Expanded.Get() {
			return s.Of(s.Width(s.Fill), s.Gap(6), s.Padding(8, 10), s.Radius(8),
				s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor), microMotion())
		}
		return s.Of(s.Width(s.Fill), s.Gap(4), s.Padding(2, 4), s.Radius(6),
			s.Hover(s.Background(hoverColor)), microMotion())
	})).Children(func() {
		a.chatToolSummary(r)
		ui.Show(r.Expanded, func() { a.chatToolDetails(r) })
	})
}

func (a *App) chatToolSummary(r *ChatRow) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Grow(1), s.MinWidth(0),
			microMotion()).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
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
			ui.Text(func() string {
				return toolArgPreview(r.ToolName.Get(), r.ToolArgs.Get())
			}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.ButtonBase().Label(func() string {
			if r.Expanded.Get() {
				return T("Hide")
			}
			return T("Show")
		}).Style(s.Of(ghostPillStyle, s.TextColor(s.Palette.TextMuted),
			s.Dynamic(func() s.Attr {
				if a.narrowViewport() {
					return s.Of(s.MinWidth(32), s.MinHeight(32))
				}
				return s.Of(s.MinWidth(28), s.MinHeight(28))
			}), s.Padding(4))).
			Tooltip(func() string {
				if r.Expanded.Get() {
					return T("Hide")
				}
				return T("Show")
			}).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
			ui.Dynamic(func() {
				if r.Expanded.Get() {
					ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12))
					return
				}
				ui.Icon(iconChevronRight).Style(s.Width(12), s.Height(12))
			})
		})
	})
}

func (a *App) chatToolDetails(r *ChatRow) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8, 10)).Children(func() {
		ui.Text(T("Arguments")).Style(s.FontSize(10), s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted))
		ui.ScrollView().Label(T("Tool arguments")).Style(s.Width(s.Fill), s.MaxHeight(120)).Children(func() {
			ui.Text(func() string { return prettyToolArgs(r.ToolArgs.Get()) }).Selectable().Style(
				s.Font("monospace"), s.FontSize(11), s.LineHeight(1.4), s.TextColor(s.Palette.Text),
				s.Width(s.Fill), s.Wrap(true))
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(borderColor))
		ui.Text(T("Output")).Style(s.FontSize(10), s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted))
		ui.Show(r.ShowRaw, func() { a.chatToolOutput(r, true) }, func() { a.chatToolOutput(r, false) })
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 0, 0, 0),
			s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
			a.chatToolFooter(r)
		})
	})
}

func (a *App) chatToolOutput(r *ChatRow, raw bool) {
	ui.ScrollView().Label(T("Tool output")).Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
		ui.Text(func() string {
			if raw {
				if r.Raw.Get() == "" {
					return "(no raw record)"
				}
				return r.Raw.Get()
			}
			if r.ToolResult.Get() == "" {
				return "(no output)"
			}
			return r.ToolResult.Get()
		}).Selectable().Style(toolOutStyle, s.Width(s.Fill), s.Wrap(true))
	})
}

func (a *App) chatToolFooter(r *ChatRow) {
	ui.ButtonBase().Label(func() string {
		if r.ShowRaw.Get() {
			return T("Pretty")
		}
		return T("Raw")
	}).Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 8))).
		OnClick(func() { r.ShowRaw.Set(!r.ShowRaw.Get()) }).Children(func() {
		ui.Text(func() string {
			if r.ShowRaw.Get() {
				return T("Pretty")
			}
			return T("Raw")
		}).Style(s.SingleLine(true))
	})
	ui.ButtonBase().Label(func() string {
		if r.Copied.Get() {
			return T("Copied")
		}
		return T("Copy tool output")
	}).Style(s.Dynamic(func() s.Attr {
		if r.Copied.Get() {
			return s.Of(ghostPillStyle, s.MinHeight(32), s.TextColor(successColor))
		}
		return s.Of(ghostPillStyle, s.MinHeight(32))
	})).Tooltip(T("Copy tool output")).OnClick(func() {
		text := r.ToolResult.Peek()
		if r.ShowRaw.Peek() && r.Raw.Peek() != "" {
			text = r.Raw.Peek()
		}
		a.copyRowText(r, text)
	}).Children(func() {
		ui.Dynamic(func() {
			if r.Copied.Get() {
				ui.Icon(iconCheck).Style(s.Width(11), s.Height(11))
				return
			}
			ui.Icon(iconCopy).Style(s.Width(11), s.Height(11))
		})
		ui.Text(func() string {
			if r.Copied.Get() {
				return T("Copied")
			}
			return T("Copy")
		}).Style(s.SingleLine(true))
	})
}

// chatErrorCard renders a turn failure with retry and terminal actions
// only when the thread is live; read-only history stays informational.
func (a *App) chatErrorCard(r *ChatRow, sid string) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Gap(7),
		s.BorderWidth(1), s.BorderColor(dangerColor.Alpha(0.45)),
		s.Background(dangerSoftColor)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(13), s.Height(13), s.TextColor(dangerColor))
			ui.Text(T("Error")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(dangerColor))
		})
		ui.Text(func() string {
			if msg := strings.TrimSpace(r.Text.Get()); msg != "" {
				return msg
			}
			return T("Agent turn failed")
		}).Selectable().Style(s.FontSize(12), s.TextColor(s.Palette.Text),
			s.Grow(1), s.MinWidth(0), s.Wrap(true))
		ui.Show(func() bool {
			a.threadsVer.Get()
			if a.sessionReadOnly(sid) {
				return false
			}
			if a.lastUserPromptNow(sid) != "" {
				return true
			}
			th := a.threads[sid]
			return th != nil && th.Info.Agent == protocol.AgentAgy
		}, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return a.lastUserPrompt(sid) != "" }, func() {
					ghostPillButton("Retry").Style(borderedPillStyle()).OnClick(func() { a.retryLastPrompt(sid) })
				})
				ui.Show(func() bool {
					a.threadsVer.Get()
					th := a.threads[sid]
					return th != nil && th.Info.Agent == protocol.AgentAgy
				}, func() {
					ghostPillButton("Open Terminal").Style(borderedPillStyle()).OnClick(func() { a.SetTerminalMode(sid, 1) })
				})
			})
		})
	})
}

func approvalGhostButton(label string) ui.Element {
	label = T(label)
	return ui.ButtonBase().Label(label).Style(s.Of(ghostStyle,
		s.MinHeight(32), s.Padding(5, 12), s.Radius(8),
		s.TextColor(s.Palette.Text),
		s.BorderWidth(1), s.BorderColor(borderColor),
		s.Hover(s.Background(hoverColor), s.BorderColor(s.Palette.Accent)),
	)).Children(func() {
		ui.Text(label).Style(s.SingleLine(true))
	})
}

// inlineCodeText renders inline `code` spans in approval prompts with a
// monospace tinted chip so command snippets stay legible.
func inlineCodeText(text string, styles ...s.Attr) ui.Element {
	if strings.Count(text, "`")%2 != 0 || !strings.Contains(text, "`") {
		return ui.Text(text).Style(styles...)
	}
	parts := strings.Split(text, "`")
	row := ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(2), s.Align(s.Center))
	row.Children(func() {
		for i, part := range parts {
			if part == "" {
				continue
			}
			if i%2 == 1 {
				ui.Text(part).Selectable().Style(s.Of(styles...),
					s.Font("monospace"), s.FontSize(11.5), s.Padding(1, 4), s.Radius(4),
					s.Background(selectedColor))
				continue
			}
			ui.Text(part).Selectable().Style(styles...)
		}
	})
	return row
}

func approvalPrimaryButton(label string) ui.Element {
	return primaryButton(label).Style(s.MinHeight(32))
}

// approvalStackMaxHeight bounds the pending-approval stack so multiple
// or long requests scroll instead of pushing the composer off screen.
func approvalStackMaxHeight() float32 {
	h := ui.Current().Size().Get().Height
	if h <= 0 {
		return 280
	}
	maxH := h * 0.5
	if maxH > 420 {
		maxH = 420
	}
	if maxH < 180 {
		maxH = 180
	}
	return maxH
}

func approvalMessageText(message string) ui.Element {
	styles := []s.Attr{s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Wrap(true)}
	if strings.Count(message, "\n") >= 4 || utf8.RuneCountInString(message) > 280 {
		return ui.ScrollView().Label(T("Approval message")).
			Style(s.Width(s.Fill), s.MaxHeight(100)).Children(func() {
			inlineCodeText(message, styles...)
		})
	}
	return inlineCodeText(message, styles...)
}

func (a *App) approvalBar(req *protocol.ApprovalRequest) {
	isPermission := req.Kind == protocol.ApprovalToolPermission
	stripe := s.Palette.Accent
	eyebrow := T("Agent question")
	icon := iconQuestion
	if isPermission {
		stripe = warningColor
		eyebrow = T("Tool permission")
		icon = iconAlert
	}
	// Centered with the reading column; accent marks questions, amber
	// marks tool permissions, and the outer padding aligns with composer.
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 16, 6, 16)).Children(func() {
		ui.Row().Style(s.MaxWidth(752), s.Width(s.Fill), s.Radius(10),
			s.Background(popoverColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.Overflow(s.Clip)).Children(func() {
			ui.Box().Style(s.Width(3), s.Height(s.Fill), s.Background(stripe))
			ui.Column().Style(s.Padding(12, 14), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(stripe))
					ui.Text(eyebrow).Style(s.FontSize(11), s.FontWeight(s.Semibold),
						s.LetterSpacing(0.3), s.TextColor(stripe), s.Grow(1))
				})
				inlineCodeText(approvalQuestionSummary(req),
					s.FontSize(13), s.FontWeight(s.Bold), s.Wrap(true))
				ui.Show(func() bool { return strings.TrimSpace(req.Message) != "" }, func() {
					approvalMessageText(req.Message)
				})
				if a.sessionReadOnly(a.activeID.Peek()) {
					ui.Text(T("Historical request — read-only")).Style(smallMuted)
					return
				}
				switch req.Kind {
				case protocol.ApprovalSelect:
					a.approvalSelectBody(req)
				case protocol.ApprovalConfirm:
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						approvalPrimaryButton("Yes").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
						})
						approvalGhostButton("No").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: false, Reason: "declined"})
						})
						approvalGhostButton("Cancel").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
						})
					})
				case protocol.ApprovalInput, protocol.ApprovalEditor:
					a.approvalInputBody(req)
				case protocol.ApprovalToolPermission:
					a.approvalToolPermissionBody(req)
				case protocol.ApprovalForm:
					a.approvalFormBody(req)
				case protocol.ApprovalPlanReview:
					a.approvalPlanReviewBody(req)
				default:
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						approvalGhostButton("Cancel").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
						})
					})
				}
			})
		})
	})
}

func (a *App) approvalSelectBody(req *protocol.ApprovalRequest) {
	sig := a.approvalSignal(req.ID)
	submit := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: value})
	}
	if len(req.Options) > 0 {
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for i, opt := range req.Options {
					value := opt
					index := strconv.Itoa(i + 1)
					ui.ButtonBase().Label(opt).Style(s.Of(
						s.Width(s.Fill), s.MinHeight(32), s.Padding(8, 10), s.Gap(8), s.Align(s.Center),
						s.Radius(8), s.Background(s.Palette.Background),
						s.BorderWidth(1), s.BorderColor(borderColor),
						s.Hover(s.Background(hoverColor), s.BorderColor(s.Palette.Accent)),
						s.Pressed(s.Background(selectedColor)),
					)).OnClick(func() { submit(value) }).Children(func() {
						ui.Column().Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center),
							s.Radius(9), s.Background(selectedColor)).Children(func() {
							ui.Text(index).Style(s.AlignSelf(s.Center), s.TextAlign(s.Center),
								s.SingleLine(true), s.Font("monospace"), s.FontSize(10),
								s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
						})
						ui.Text(opt).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.Wrap(true))
					})
				}
			})
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Text(T("Custom answer")).Style(s.FontSize(10), s.FontWeight(s.Semibold), muted)
		ui.Row().Style(s.Width(s.Fill), s.Padding(2, 8), s.Gap(4), s.Align(s.Center),
			s.Radius(7), s.Background(s.Palette.Background),
			s.BorderWidth(1), s.BorderColor(inputBorderColor),
			s.FocusWithin(s.BorderColor(s.Palette.Focus))).Children(func() {
			in := ui.TextInput(sig).Placeholder(T("Or type a custom answer…"))
			in.OnSubmit(func() { submit(sig.Peek()) })
			in.Style(s.Of(borderlessInputStyle(), s.Grow(1), s.MinWidth(0)))
			in.Label(T("Custom answer input"))
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			approvalPrimaryButton("Send answer").Disabled(func() bool {
				return strings.TrimSpace(sig.Get()) == ""
			}).OnClick(func() { submit(sig.Peek()) })
			approvalGhostButton("Cancel").OnClick(func() {
				a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
			})
		})
	})
}

func (a *App) approvalInputBody(req *protocol.ApprovalRequest) {
	sig := a.approvalSignal(req.ID)
	submit := func() {
		value := sig.Peek()
		if strings.TrimSpace(value) == "" {
			return
		}
		a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: value})
	}
	if req.Kind == protocol.ApprovalEditor {
		area := ui.TextArea(sig).Placeholder(T("Write your answer…")).Lines(3, 8)
		area.OnSubmit(submit)
		area.Style(s.Width(s.Fill), s.MinWidth(0))
		area.Label(T("Your answer"))
	} else {
		in := ui.TextInput(sig).Placeholder(T("Type your answer…"))
		in.OnSubmit(submit)
		in.Style(s.Width(s.Fill))
		in.Label(T("Your answer"))
	}
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		approvalPrimaryButton("Submit").Disabled(func() bool {
			return strings.TrimSpace(sig.Get()) == ""
		}).OnClick(submit)
		approvalGhostButton("Cancel").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
		})
	})
}

func (a *App) approvalToolPermissionBody(req *protocol.ApprovalRequest) {
	toolName := strings.TrimSpace(req.ToolName)
	if toolName == "" {
		toolName = "tool"
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Text(T("Tool")).Style(s.FontSize(10), s.FontWeight(s.Semibold), muted)
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(iconPty).Style(s.Width(13), s.Height(13), s.TextColor(warningColor))
			ui.Text(toolName).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Semibold))
		})
		ui.Text(T("Arguments")).Style(s.FontSize(10), s.FontWeight(s.Semibold), muted)
		ui.ScrollView().Label(T("Permission arguments")).Style(s.Width(s.Fill), s.MaxHeight(160),
			s.Background(deepTerminalBg), s.Radius(6)).Children(func() {
			ui.Text(prettyToolArgs(string(req.ToolArgs))).Selectable().Style(
				s.Font("monospace"), s.FontSize(11), s.Padding(8),
				s.TextColor(terminalFg), s.Width(s.Fill))
		})
	})
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		reason := a.approvalReasonSignal(req.ID)
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			ui.Text(T("Rejection reason (optional)")).Style(s.FontSize(10),
				s.FontWeight(s.Semibold), muted)
			in := ui.TextInput(reason).Placeholder(T("Tell the agent why…"))
			in.Style(s.Width(s.Fill))
			in.Label(T("Rejection reason"))
		})
	})
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		approvalPrimaryButton("Allow").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
		})
		approvalGhostButton("Allow for session").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Scope: "session"})
		})
		approvalGhostButton("Deny").OnClick(func() {
			reason := strings.TrimSpace(a.approvalReasonSignal(req.ID).Peek())
			if reason == "" {
				reason = "denied"
			}
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: false, Reason: reason})
		})
		approvalGhostButton("Cancel").OnClick(func() {
			a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
		})
	})
}

func (a *App) runningStatusStrip() {
	ui.Show(func() bool {
		a.threadsVer.Get()
		if a.showProgress == nil || !a.showProgress.Get() {
			return false
		}
		id := a.activeID.Get()
		if id == "" {
			return false
		}
		th := a.threads[id]
		return th != nil && (th.Info.Status == protocol.StatusRunning ||
			(th.Info.Status == protocol.StatusIdle && th.Progress != ""))
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
			s.Padding(6, 10), s.Radius(8), s.Background(popoverColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			breathingDot(7, s.Palette.Accent)
			ui.Text(func() string {
				label, _ := a.runningStatusParts()
				return label
			}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
			ui.Text(func() string {
				_, detail := a.runningStatusParts()
				return detail
			}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
}

func (a *App) runningStatusParts() (label, detail string) {
	a.threadsVer.Get()
	th := a.activeThread()
	if th == nil {
		return "Running…", ""
	}
	if th.Info.Status != protocol.StatusRunning {
		// Startup setStatus/notify progress may exist before the first
		// message; show it honestly without claiming the agent runs.
		// Only authentic idle sessions use the Idle strip so a pending
		// approval is never mislabeled as idle progress.
		if th.Info.Status == protocol.StatusIdle {
			return "Idle", th.Progress
		}
		return "Running…", ""
	}
	label, detail = a.activityStatusParts(th)
	if th.Progress != "" {
		if detail == "Waiting for the first token" || detail == "" {
			detail = th.Progress
		} else {
			detail = th.Progress + " · " + detail
		}
	}
	return label, detail
}

func (a *App) activityStatusParts(th *SessionThread) (label, detail string) {
	if th.openThinking != nil && th.openThinking.Streaming {
		return "Thinking…", "Streaming reasoning"
	}
	for _, it := range slices.Backward(th.Items) {
		if it.Kind == KindTool && !it.Done {
			name := it.ToolName
			if name == "" {
				name = "tool"
			}
			return "Running " + name + "…", "Tool execution in progress"
		}
	}
	if th.openText != nil && th.openText.Streaming {
		return "Running…", "Streaming response"
	}
	return "Running…", "Waiting for the first token"
}

func (a *App) threadRunning(id string) bool {
	a.threadsVer.Get()
	th := a.threads[id]
	return th != nil && th.Info.Status == protocol.StatusRunning
}

func (a *App) activeRunning() bool {
	a.threadsVer.Get()
	th := a.activeThread()
	return th != nil && th.Info.Status == protocol.StatusRunning
}

func (a *App) copyReply(r *ChatRow) {
	if r == nil {
		return
	}
	a.copyRowText(r, cleanAssistantText(r.Text.Peek()))
}

func (a *App) copyRowText(r *ChatRow, text string) {
	if r == nil || text == "" {
		return
	}
	if a.ctx != nil {
		a.ctx.WriteClipboard(text)
	}
	r.Copied.Set(true)
	if r.copyCancel != nil {
		r.copyCancel()
		r.copyCancel = nil
	}
	if a.ctx != nil {
		r.copyCancel = a.ctx.After(1600*time.Millisecond, func() {
			r.Copied.Set(false)
			r.copyCancel = nil
		})
	}
}

func (a *App) lastUserPrompt(sid string) string {
	a.threadsVer.Get()
	return a.lastUserPromptNow(sid)
}

func (a *App) lastUserPromptNow(sid string) string {
	th := a.threads[sid]
	if th == nil {
		return ""
	}
	for _, it := range slices.Backward(th.Items) {
		if it.Kind == KindUser && strings.TrimSpace(it.Text) != "" {
			return it.Text
		}
	}
	return ""
}

func (a *App) retryLastPrompt(sid string) {
	if sid == "" || a.sessionReadOnly(sid) {
		return
	}
	text := a.lastUserPromptNow(sid)
	if text == "" {
		return
	}
	running := false
	if th := a.threads[sid]; th != nil {
		running = th.Info.Status == protocol.StatusRunning
	}
	a.sendPromptTo(sid, text, running)
}

func (a *App) composerBar() {
	ui.Show(func() bool { return a.activeReadOnly() }, func() {
		a.historyComposerFooter()
	}, func() {
		a.composerActive()
	})
}

// truncateUTF8Runes bounds text to max runes without allocating a
// []rune copy of the whole message.
func truncateUTF8Runes(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

// conversationHandoffSummary builds an editable summary prompt for a
// conversation whose agent cannot be resumed in place. It scans from
// the end for the latest eight valid messages and only bounds those
// entries. The original stored conversation is untouched.
func conversationHandoffSummary(th *SessionThread) string {
	if th == nil {
		return ""
	}
	type line struct {
		role string
		text string
	}
	lines := make([]line, 0, 8)
	for i := len(th.Items) - 1; i >= 0 && len(lines) < 8; i-- {
		it := th.Items[i]
		if it == nil || (it.Kind != KindUser && it.Kind != KindAssistant) {
			continue
		}
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		role := T("User")
		if it.Kind == KindAssistant {
			role = T("Assistant")
		}
		lines = append(lines, line{role: role, text: truncateUTF8Runes(text, 1200)})
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	var b strings.Builder
	b.WriteString(Tf("Continue from the earlier conversation \"%s\".", sessionTitle(th.Info)))
	b.WriteByte('\n')
	b.WriteString(T("The original conversation remains saved as read-only history."))
	b.WriteString("\n\n")
	b.WriteString(T("Summary of previous conversation:"))
	b.WriteByte('\n')
	if len(lines) == 0 {
		b.WriteString(T("(No message text was found in the saved transcript.)"))
		b.WriteByte('\n')
	}
	for _, l := range lines {
		b.WriteString(l.role)
		b.WriteString(": ")
		b.WriteString(l.text)
		b.WriteByte('\n')
	}
	return b.String()
}

// historySummaryReady reports whether this visit's historical replay
// completed successfully. Partial old messages never bypass the replay
// requirement, so a handoff summary is only generated from a complete
// snapshot.
func (a *App) historySummaryReady(id string) bool {
	return id != "" && a.historyReplayReady[id]
}

// openSummaryNewSession opens the New session dialog prefilled with an
// editable handoff summary as an unsent draft target. It is used for
// stopped conversations without a reliable native resume path.
func (a *App) openSummaryNewSession() {
	th := a.activeThread()
	if th == nil {
		return
	}
	if !a.historySummaryReady(th.Info.ID) {
		a.showActionError("Conversation history is still loading. Wait for the messages, then try the summary again.", "summary:"+th.Info.ID, nil)
		return
	}
	a.clearActionErrorScope("summary:" + th.Info.ID)
	summary := conversationHandoffSummary(th)
	draft := a.composer.Peek()
	if strings.TrimSpace(draft) == "" {
		draft = a.drafts[th.Info.ID]
	}
	if strings.TrimSpace(draft) != "" {
		summary += "\n\n" + T("Unsent draft from the original conversation:") + "\n" + draft
	}
	title := sessionTitle(th.Info)
	cwd := th.Info.Cwd
	agent := 0
	if th.Info.Agent == protocol.AgentAgy {
		agent = 1
	}
	a.openNewSessionDialogAt(cwd)
	a.newAgentSel.Set(agent)
	a.newSessName.Set(title + " (continued)")
	a.newSessSummary.Set(summary)
	a.newSessHandoff.Set(true)
}

// historyComposerFooter replaces the composer for stored/stopped
// conversations so they never look sendable.
func (a *App) historyComposerFooter() {
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill),
		s.Padding(8, 16, 14, 16)).Children(func() {
		ui.Column().Style(s.MaxWidth(752), s.Width(s.Fill),
			s.Padding(10, 12), s.Gap(8), s.Radius(10),
			s.Background(popoverColor), s.BorderWidth(1), s.BorderColor(borderColor)).Label(T("Read-only history")).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
				ui.Icon(iconHistory).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
				ui.Text(T("Read-only history")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1))
				ui.Text(func() string {
					th := a.activeThread()
					if th != nil && a.resumeContextMissing[th.Info.ID] {
						return T("Native context missing")
					}
					if th != nil && canResumeConversation(th.Info) {
						if th.Info.Interrupted {
							return T("Interrupted")
						}
						return T("Stopped")
					}
					if th != nil && th.Info.Agent == protocol.AgentAgy {
						return T("Stopped · no agy conversation ID")
					}
					if th != nil && th.Info.Agent == protocol.AgentPi {
						return T("Stopped · pi context unavailable")
					}
					return T("Stopped")
				}).Style(softBadge(s.Palette.TextMuted))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Show(func() bool {
					th := a.activeThread()
					return th != nil && !a.resumeContextMissing[th.Info.ID] &&
						canResumeConversation(th.Info) && a.connState.Get() == "online"
				}, func() {
					primaryButton("Continue conversation").Style(s.MinHeight(32)).OnClick(a.resumeActive)
				})
				ui.Show(func() bool {
					th := a.activeThread()
					return th != nil && th.Info.Archived
				}, func() {
					ghostPillButton("Restore to sidebar").Style(borderedPillStyle()).
						OnClick(a.restoreActive)
				})
				ui.Show(func() bool {
					th := a.activeThread()
					if th == nil || !a.historySummaryReady(th.Info.ID) {
						return false
					}
					return true
				}, func() {
					ui.Dynamic(func() {
						th := a.activeThread()
						if th == nil {
							return
						}
						if a.resumeContextMissing[th.Info.ID] {
							primaryButton("New conversation with summary").Style(s.MinHeight(32)).OnClick(a.openSummaryNewSession)
							return
						}
						ghostPillButton("New conversation with summary").
							Style(borderedPillStyle()).
							OnClick(a.openSummaryNewSession)
					})
				})
				ghostPillButton("New session here").Style(borderedPillStyle()).
					OnClick(func() {
						cwd := ""
						if th := a.activeThread(); th != nil {
							cwd = th.Info.Cwd
						}
						a.openNewSessionDialogAt(cwd)
					})
			})
		})
	})
}

// agyStartupHint tells the reader how to handle a fresh-workspace
// trust prompt without ever accepting it on the user's behalf.
func (a *App) agyStartupHint(id string) {
	ui.Show(func() bool {
		a.threadsVer.Get()
		th := a.threads[id]
		if th == nil || th.Info.Agent != protocol.AgentAgy ||
			th.Info.NativeConversationID != "" ||
			th.Info.Status != protocol.StatusRunning || a.sessionReadOnly(id) {
			return false
		}
		hasUser := false
		for _, it := range th.Items {
			if it == nil {
				continue
			}
			switch it.Kind {
			case KindAssistant, KindThinking, KindTool, KindDecision:
				return false
			case KindUser:
				hasUser = true
			}
		}
		return hasUser
	}, func() {
		ui.Column().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 10, 4, 10)).Children(func() {
			ui.Row().Style(s.MaxWidth(752), s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
				s.Padding(6, 10), s.Radius(8), s.Background(popoverColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(warningColor))
				ui.Text(T("Workspace trust may be required")).
					Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.Wrap(true))
				ghostPillButton("Open Terminal").OnClick(func() { a.SetTerminalMode(id, 1) })
			})
		})
	})
}

// narrowViewport reports a phone-width window.
func (a *App) narrowViewport() bool {
	w := a.winSize.Get().Width
	return w > 0 && w < narrowBelow
}

// newlineButton gives touch keyboards an explicit newline control,
// since phones have no Shift+Enter.
func (a *App) newlineButton() {
	ui.Show(a.narrowViewport, func() {
		ui.ButtonBase().Label(T("New line")).Style(s.Of(
			s.MinWidth(32), s.MinHeight(32), s.Padding(5, 8), s.Radius(8), s.FontSize(11),
			s.Background(selectedColor), s.TextColor(s.Palette.TextMuted),
			s.Hover(s.Background(hoverColor)), s.Align(s.Center), s.Justify(s.Center),
			microMotion())).Tooltip(T("Insert a new line without sending")).OnClick(func() {
			if el := a.composerEl; el != nil {
				start, end := el.TextSelection()
				el.ReplaceText(start, end, "\n")
				el.SetTextSelection(start+1, start+1)
				return
			}
			cur := a.composer.Peek()
			a.composer.Set(cur + "\n")
		}).Children(func() {
			ui.Text(T("New line")).Style(s.FontSize(11), s.SingleLine(true))
		})
	})
}

func (a *App) composerActive() {
	// Floating rounded bar, centered with the reading column: raised
	// fill, input border, FocusWithin focus ring, icon buttons. The
	// outer padding matches the approval bar so both edges align.
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill),
		s.Padding(8, 16, 14, 16), s.Gap(6)).Children(func() {
		a.queueBar()
		a.handoffBar()
		a.forkEditBar()
		a.completionBar()
		a.pendingImagesBar()
		a.piRuntimeBoundaryNote()
		ui.Show(func() bool { return a.activeRunning() }, func() {
			ui.Row().Style(s.MaxWidth(752), s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(T("Steer")).Style(softBadge(s.Palette.Accent))
			})
		})
		ui.Row().Style(s.MaxWidth(752), s.Width(s.Fill),
			s.Padding(6, 10, 6, 12), s.Gap(4), s.Align(s.Center), s.Radius(16),
			s.Background(raisedColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.FocusWithin(s.BorderColor(s.Palette.Focus))).Children(func() {
			a.newlineButton()
			in := ui.TextArea(a.composer).Placeholder(func() string {
				if a.narrowViewport() {
					return T("Message…")
				}
				if a.activeRunning() {
					return T("Steer — interject while running…")
				}
				if a.sendShortcutSel != nil && a.sendShortcutSel.Get() == 1 {
					return T("Ctrl+Enter sends · Enter newline")
				}
				return T("Enter sends · Shift+Enter newline")
			})
			// Enter-send mode sends on plain Enter; Ctrl/Cmd+Enter always
			// sends; Shift+Enter always inserts a newline.
			in.OnTextKey(func(k ui.TextKey) bool {
				if a.completionMenuOpen() && k.Mods == 0 {
					switch k.Key {
					case ui.KeyUp:
						a.moveCompletion(-1)
						return true
					case ui.KeyDown:
						a.moveCompletion(1)
						return true
					case ui.KeyTab:
						a.completeCurrent()
						return true
					case ui.KeyEscape:
						a.completionItems.Set(nil)
						a.completionIndex.Set(0)
						return true
					case ui.KeyEnter:
						a.completeCurrent()
						return true
					}
				}
				if k.Key != ui.KeyEnter {
					return false
				}
				if k.Mods != 0 && k.Mods&ui.Shift == 0 && k.Mods&(ui.Ctrl|ui.Super) != 0 {
					a.sendPrompt()
					return true
				}
				if a.sendShortcutSel != nil && a.sendShortcutSel.Get() == 1 {
					return false
				}
				if k.Mods != 0 {
					return false
				}
				a.sendPrompt()
				return true
			})
			in.OnSubmit(a.sendPrompt)
			in.Lines(1, 8)
			a.composerEl = in
			in.Label(T("Message"))
			// The rounded container owns the frame; the field itself is
			// fully borderless so there is no double border, and
			// MinHeight(0) keeps the empty composer one line high.
			in.Style(s.Of(borderlessInputStyle(), s.Grow(1), s.MinWidth(0), s.MinHeight(0)))
			ui.Show(func() bool { return a.activeRunning() }, func() {
				ui.ButtonBase().Label(T("Queue")).Style(s.Of(
					s.Height(32), s.Padding(6, 10), s.Radius(16), s.Align(s.Center), s.Justify(s.Center),
					s.Background(selectedColor), s.TextColor(s.Palette.Text),
					s.Hover(s.Background(hoverColor)), microMotion(),
				)).Tooltip(T("Queue this message for after the current turn")).OnClick(a.enqueueCurrent).Children(func() {
					ui.Text(T("Queue")).Style(s.FontSize(11), s.SingleLine(true))
				})
			})
			ui.Show(func() bool { return a.activeRunning() }, func() {
				ui.ButtonBase().Label(T("Stop")).Style(s.Of(
					s.Width(32), s.Height(32), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
					s.Background(selectedColor), s.TextColor(s.Palette.Text),
					s.Hover(s.Background(hoverColor)),
					s.Pressed(s.Background(selectedColor)), microMotion(),
				)).Tooltip(T("Stop turn (interrupts the running turn)")).OnClick(a.abortActive).Children(func() {
					ui.Box().Style(s.Width(10), s.Height(10), s.Radius(2), s.Background(s.Palette.Text))
				})
			})
			ui.ButtonBase().Label(T("Send")).Disabled(func() bool {
				return strings.TrimSpace(a.composer.Get()) == "" && len(a.pendingImages.Get()) == 0
			}).Style(s.Dynamic(func() s.Attr {
				base := s.Of(
					s.Width(32), s.Height(32), s.Radius(16),
					s.Align(s.Center), s.Justify(s.Center), microMotion())
				if strings.TrimSpace(a.composer.Get()) == "" && len(a.pendingImages.Get()) == 0 {
					return s.Of(base, s.Background(selectedColor), s.Opacity(0.55))
				}
				return s.Of(base, s.Background(s.Palette.Accent),
					s.Hover(s.Background(s.Palette.AccentHover)),
					s.Pressed(s.Background(s.Palette.AccentPressed)))
			})).Tooltip(func() string {
				if a.activeRunning() {
					return T("Send steer")
				}
				return T("Send")
			}).OnClick(a.sendPrompt).Children(func() {
				ui.Icon(iconSend).Style(s.Width(15), s.Height(15), s.Dynamic(func() s.Attr {
					if strings.TrimSpace(a.composer.Get()) == "" && len(a.pendingImages.Get()) == 0 {
						return s.TextColor(s.Palette.TextMuted)
					}
					return s.TextColor(s.Palette.AccentText)
				}))
			})
		})
	})
}
