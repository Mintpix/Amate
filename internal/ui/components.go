package ui

import (
	"fmt"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/mobile"
)

var (
	fillStyle  = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	muted      = s.TextColor(s.Palette.TextMuted)
	smallMuted = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	cardStyle  = s.Of(s.Padding(8), s.Radius(8), s.Background(s.Palette.Surface), s.Gap(4))
)

func (a *App) sidebarContent() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("Amate").Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.Text(func() string {
				if a.online.Get() {
					return "online"
				}
				return "offline"
			}).Style(s.Dynamic(func() s.Attr {
				if a.online.Get() {
					return s.TextColor(s.Palette.Success)
				}
				return s.TextColor(s.Palette.Danger)
			}))
		})
		ui.TextInput(a.daemonURLIn).Placeholder("Daemon URL").Label("Daemon URL")
		ui.TextInput(a.tokenIn).Placeholder("Token (optional)").Password(true).Label("Token")
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.PrimaryButton("Connect").OnClick(func() { a.Connect() })
			ui.Button("Clear").OnClick(func() {
				a.daemonURLIn.Set("")
				a.tokenIn.Set("")
			})
		})
		ui.Show(func() bool { return a.connErr.Get() != "" }, func() {
			ui.Text(a.connErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Show(func() bool { return a.sessionsErr.Get() != "" }, func() {
			ui.Text(a.sessionsErr).Style(smallMuted)
		})
		ui.Divider()
		ui.Text(func() string {
			n := len(a.needsYou.Get())
			return fmt.Sprintf("Needs you (%d)", n)
		}).Style(s.FontWeight(s.Bold))
		ui.For(a.needsYou, func(it protocol.NeedsYouItem) string { return it.SessionID }, func(it protocol.NeedsYouItem) {
			ui.Column().Style(s.Padding(6), s.Radius(6), s.Background(s.Palette.Surface), s.Gap(2)).
				OnClick(func() { a.selectSession(it.SessionID) }).Children(func() {
				ui.Text(func() string {
					if it.SessionName != "" {
						return it.SessionName
					}
					return it.SessionID
				}).Style(s.FontSize(13), s.FontWeight(s.Bold))
				ui.Text(it.Reason).Style(smallMuted)
			})
		})
		ui.Divider()
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Text("Sessions").Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.Button("Refresh").OnClick(a.refreshActive)
		})
		ui.For(a.sessions, func(si protocol.SessionInfo) string { return si.ID }, func(si protocol.SessionInfo) {
			active := ui.NewMemo(func() bool { return a.activeID.Get() == si.ID })
			ui.Column().Style(s.Dynamic(func() s.Attr {
				base := s.Of(s.Padding(6), s.Radius(6), s.Gap(2))
				if active.Get() {
					return s.Of(base, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
				}
				return base
			})).OnClick(func() { a.selectSession(si.ID) }).Children(func() {
				ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(a.agentBadge(si.Agent)).Style(s.FontSize(11))
					ui.Text(func() string {
						a.threadsVer.Get()
						if th := a.threads[si.ID]; th != nil {
							return sessionTitle(th.Info)
						}
						return sessionTitle(si)
					}).Style(s.FontSize(13), s.FontWeight(s.Bold), s.Grow(1))
					ui.Text(func() string {
						a.threadsVer.Get()
						st := si.Status
						if th := a.threads[si.ID]; th != nil {
							st = th.Info.Status
						}
						return a.statusBadge(st)
					}).Style(s.FontSize(11))
				})
				ui.Text(func() string {
					a.threadsVer.Get()
					info := si
					if th := a.threads[si.ID]; th != nil {
						info = th.Info
					}
					if info.Branch != "" {
						return info.Branch + " · " + string(info.Status)
					}
					return string(info.Status)
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
		})
		ui.Divider()
		ui.Text("New session").Style(s.FontWeight(s.Bold))
		ui.TextInput(a.cwdIn).Placeholder("Working directory (optional)").Label("Working directory")
		ui.Segmented(a.agentSel, "pi", "agy").Label("Agent")
		ui.Switch(a.manualAppr, "Manual approvals")
		ui.PrimaryButton("Create session").OnClick(func() { a.createSession() })
	})
}

func (a *App) chatBody() {
	ui.DynamicOn(a.activeID.Get, func(id string) {
		if id == "" {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Text("Connect to amated, then choose or create a session.").Style(muted)
				ui.Button("Connect").OnClick(func() { a.Connect() })
			})
			return
		}
		tv := a.threadView(id)
		ui.Column().Style(fillStyle).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.Padding(10), s.Gap(8)).FollowEnd().Children(func() {
				ui.Show(func() bool { return len(tv.Rows.Get()) == 0 }, func() {
					ui.Text("No messages yet. Send a prompt below.").Style(muted)
				}, func() {
					ui.For(tv.Rows, func(r *ChatRow) string { return r.ID }, func(r *ChatRow) {
						a.chatRow(r)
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
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Text(r.Text).Selectable().Style(s.Padding(8, 12), s.Radius(12), s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
		})
	case KindAssistant:
		ui.Column().Style(s.MaxWidth(760), s.Width(s.Fill)).Children(func() {
			done := ui.NewMemo(func() bool { return !r.Streaming.Get() })
			markdown.Stream(r.Text, done, &a.md)
		})
	case KindThinking:
		ui.Column().Style(cardStyle).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
			ui.Text(func() string {
				if r.Expanded.Get() {
					return "▾ Thinking"
				}
				return "▸ Thinking"
			}).Style(s.FontSize(11), s.FontWeight(s.Bold), muted)
			ui.Show(r.Expanded, func() {
				ui.Text(r.Text).Style(s.FontSize(12), muted)
			})
		})
	case KindTool:
		ui.Column().Style(cardStyle).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					name := r.ToolName.Get()
					if name == "" {
						name = "tool"
					}
					if r.IsError.Get() {
						return name + " ✗"
					}
					if r.Done.Get() {
						return name + " ✓"
					}
					return name + " …"
				}).Style(s.FontWeight(s.Bold), s.Grow(1))
				ui.Button(func() string {
					if r.Expanded.Get() {
						return "Hide"
					}
					return "Show"
				}).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) })
			})
			ui.Show(r.Expanded, func() {
				ui.Text(r.ToolArgs).Style(s.Font("monospace"), s.FontSize(11), muted)
				ui.Show(r.ShowRaw, func() {
					ui.Text(r.Raw).Selectable().Style(s.Font("monospace"), s.FontSize(11))
				}, func() {
					ui.Text(r.ToolResult).Selectable().Style(s.Font("monospace"), s.FontSize(11))
				})
				ui.Button("Raw").OnClick(func() { r.ShowRaw.Set(!r.ShowRaw.Get()) })
			})
		})
	case KindError:
		ui.Text(r.Text).Style(s.Padding(8), s.Radius(8), s.Background(s.Palette.Danger), s.TextColor(s.Palette.AccentText))
	default:
		ui.Text(r.Text).Style(smallMuted)
	}
}

func (a *App) approvalBar(req *protocol.ApprovalRequest) {
	ui.Column().Style(s.Padding(10), s.Gap(6), s.Background(s.Palette.Surface),
		s.BorderWidth(s.Pad(0, 1, 0, 0)), s.BorderColor(s.Palette.Warning)).Children(func() {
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
					ui.Button(opt).OnClick(func() {
						a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: value})
					})
				}
			})
			ui.Button("Cancel").OnClick(func() {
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
				ui.Button("Cancel").OnClick(func() {
					a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
				})
			})
		default:
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.PrimaryButton("Allow").OnClick(func() {
					a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
				})
				ui.Button("Deny").OnClick(func() {
					a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: false, Reason: "denied"})
				})
				ui.Button("Cancel").OnClick(func() {
					a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
				})
			})
		}
	})
}

func (a *App) composerBar() {
	ui.Row().Style(s.Padding(10), s.Gap(6), s.Align(s.Center),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		in := ui.TextInput(a.composer).Placeholder("Message")
		in.OnSubmit(a.sendPrompt)
		in.Label("Message")
		in.Style(s.Grow(1))
		ui.Show(func() bool {
			a.threadsVer.Get()
			th := a.activeThread()
			return th != nil && th.Info.Status == protocol.StatusRunning
		}, func() {
			ui.Button("Stop").OnClick(a.abortActive)
		})
		ui.PrimaryButton("Send").Disabled(func() bool {
			return strings.TrimSpace(a.composer.Get()) == ""
		}).OnClick(a.sendPrompt)
	})
}

func (a *App) inspectorView(p inspectorPane) {
	switch p {
	case paneDiff:
		a.diffInspector()
	case paneBrief:
		a.briefInspector()
	case paneGit:
		a.gitInspector()
	case paneFiles:
		a.filesInspector()
	case panePTY:
		a.ptyInspector()
	default:
		ui.Text("Choose Diff, Git, Files, Brief or PTY.").Style(muted)
	}
}

func (a *App) diffInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Text("Workspace diff").Style(s.FontWeight(s.Bold))
	ui.Show(func() bool { return tv.PaneErr.Get() != "" }, func() {
		ui.Text(tv.PaneErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	ui.Show(func() bool { return tv.Diff.Get() == nil }, func() {
		ui.Text("Loading diff…").Style(muted)
	}, func() {
		ui.Dynamic(func() {
			d := tv.Diff.Get()
			if d == nil {
				return
			}
			ui.Text(func() string {
				if d.Branch != "" {
					return d.Branch
				}
				return d.Cwd
			}).Style(smallMuted)
			ui.ScrollView().Style(s.Grow(1), s.Gap(6)).Children(func() {
				for _, f := range d.Files {
					file := f
					open := ui.NewSignal(false)
					ui.Column().Style(cardStyle).Children(func() {
						ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
							ui.Text(fmt.Sprintf("%s %s +%d/-%d", file.Status, file.Path, file.Added, file.Removed)).
								Style(s.FontSize(12), s.Grow(1))
							ui.Button(func() string {
								if open.Get() {
									return "Hide"
								}
								return "Show"
							}).OnClick(func() { open.Set(!open.Get()) })
						})
						ui.Show(open, func() {
							ui.Text(file.Patch).Selectable().Style(s.Font("monospace"), s.FontSize(11))
						})
					})
				}
				if len(d.Files) == 0 {
					ui.Text("Working tree clean").Style(muted)
				}
			})
		})
	})
}

func (a *App) briefInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Text("Brief").Style(s.FontWeight(s.Bold))
	ui.Show(func() bool { return tv.Brief.Get() == nil }, func() {
		ui.Text("No brief for this session.").Style(muted)
	}, func() {
		ui.Dynamic(func() {
			b := tv.Brief.Get()
			if b == nil {
				return
			}
			ui.Text(b.Title).Style(s.FontWeight(s.Bold))
			ui.Text(b.Goal).Style(smallMuted)
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				markdown.View(b.PlanMarkdown, &a.md)
			})
			for i, c := range b.AcceptanceCriteria {
				ui.Textf("%d. %s", i+1, c).Style(s.FontSize(12))
			}
		})
	})
}

func (a *App) ptyInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Text("PTY snapshot").Style(s.FontWeight(s.Bold))
	ui.Show(func() bool { return tv.SnapErr.Get() != "" }, func() {
		ui.Text(tv.SnapErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Text(tv.Snapshot).Selectable().Style(s.Font("monospace"), s.FontSize(11))
	})
	ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
		for _, key := range []string{"Enter", "Esc", "y", "n", "1", "2", "Ctrl-C"} {
			k := key
			ui.Button(k).OnClick(func() { a.sendKeys(k) })
		}
	})
}

func mobileDrawer(a *App) {
	mobile.Drawer(a.drawerOpen, mobile.DrawerOptions{}, func() {
		ui.ScrollView().Style(fillStyle).Children(a.sidebarContent)
	})
}

func mobileSheet(a *App) {
	mobile.Sheet(a.sheetOpen, mobile.SheetOptions{Detents: []float32{0.9}, Label: "Inspector"}, func() {
		ui.Column().Style(fillStyle).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(8)).Children(func() {
				ui.Text("Inspector").Style(s.FontWeight(s.Bold), s.Grow(1))
				ui.Button("Close").OnClick(func() { a.sheetOpen.Set(false) })
			})
			ui.ScrollView().Style(s.Grow(1), s.Padding(10)).Children(func() {
				ui.DynamicOn(a.sheetPane.Get, func(p inspectorPane) { a.inspectorView(p) })
			})
		})
	})
}
