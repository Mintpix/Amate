package ui

import (
	"slices"
	"strconv"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// BriefView is the per-session Brief inspector's reactive state.
type BriefView struct {
	List     *ui.Signal[[]protocol.Brief]
	Editing  *ui.Signal[bool]
	EditID   *ui.Signal[string]
	Title    *ui.Signal[string]
	Goal     *ui.Signal[string]
	Plan     *ui.Signal[string]
	Criteria *ui.Signal[string]
	Notice   *ui.Signal[string]
	Err      *ui.Signal[string]
	Busy     *ui.Signal[bool]
}

func newBriefView() *BriefView {
	return &BriefView{
		List:     ui.NewSignalFunc([]protocol.Brief(nil), nil),
		Editing:  ui.NewSignal(false),
		EditID:   ui.NewSignal(""),
		Title:    ui.NewSignal(""),
		Goal:     ui.NewSignal(""),
		Plan:     ui.NewSignal(""),
		Criteria: ui.NewSignal(""),
		Notice:   ui.NewSignal(""),
		Err:      ui.NewSignal(""),
		Busy:     ui.NewSignal(false),
	}
}

func (a *App) briefInspector() {
	tv := a.threadView(a.activeID.Peek())
	bv := tv.BriefUI
	ui.Show(func() bool { return tv.PaneErr.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(8, 10),
			s.Radius(10), s.Background(dangerSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
			ui.Text(tv.PaneErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").OnClick(func() { a.loadPane(paneBrief) })
		})
	})
	ui.Show(func() bool { return bv.Err.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(8, 10),
			s.Radius(10), s.Background(dangerSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
			ui.Text(bv.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").OnClick(func() { a.saveBrief(tv) })
		})
	})
	ui.Show(func() bool { return bv.Notice.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(8, 10),
			s.Radius(10), s.Background(successSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(successColor))
			ui.Text(bv.Notice).Style(s.FontSize(12), s.TextColor(successColor),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
		})
	})
	ui.Show(bv.Editing, func() {
		a.briefEditor(tv)
	}, func() {
		a.briefReadView(tv)
	})
}

func (a *App) briefReadView(tv *ThreadView) {
	bv := tv.BriefUI
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Text(T("Brief")).Style(inspectorSectionTitleStyle(), s.Grow(1))
		ghostPillButton("New brief").OnClick(func() { a.openBriefEditor(tv, nil) })
		ui.Show(func() bool { return tv.Brief.Get() != nil }, func() {
			ghostPillButton("Edit").OnClick(func() { a.openBriefEditor(tv, tv.Brief.Get()) })
		})
	})
	ui.Show(func() bool { return tv.Brief.Get() == nil }, func() {
		ui.Text(T("No brief yet.")).Style(muted)
	}, func() {
		ui.Dynamic(func() {
			b := tv.Brief.Get()
			if b == nil {
				return
			}
			ui.Column().Style(inspectorCard(), s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text(b.Title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Wrap(true))
				if b.Goal != "" {
					ui.Text(b.Goal).Style(smallMuted, s.Wrap(true))
				}
				if b.PlanMarkdown != "" {
					markdown.View(b.PlanMarkdown, a.briefMarkdownOptions())
				}
				if len(b.AcceptanceCriteria) > 0 {
					ui.Text(T("Acceptance")).Style(gitSectionStyle)
					for i, c := range b.AcceptanceCriteria {
						ui.Row().Style(s.Gap(6)).Children(func() {
							ui.Icon(iconCheck).Style(s.Width(12), s.Height(12),
								s.TextColor(successColor))
							ui.Textf("%d. %s", i+1, c).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.Wrap(true))
						})
					}
				}
			})
		})
	})
	ui.Show(func() bool { return len(bv.List.Get()) > 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(8, 0, 0, 0),
			s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
			ui.Text(T("Saved briefs")).Style(inspectorSectionTitleStyle())
			ui.For(bv.List, func(b protocol.Brief) string { return b.ID }, func(b protocol.Brief) {
				bb := b
				selected := func() bool {
					cur := tv.Brief.Get()
					return cur != nil && cur.ID == bb.ID
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center),
					s.Padding(4, 6), s.Radius(6), s.Dynamic(func() s.Attr {
						if selected() {
							return s.Background(selectedColor)
						}
						return s.Hover(s.Background(hoverColor))
					})).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(bb.Title).Style(s.FontSize(12), s.FontWeight(s.Semibold),
							s.SingleLine(true), s.Ellipsis("…"))
						if bb.Goal != "" {
							ui.Text(bb.Goal).Style(smallMuted, s.SingleLine(true), s.Ellipsis("…"))
						}
					})
					ghostPillButton("Open").Label(Tf("Open brief %s", bb.Title)).OnClick(func() {
						tv.Brief.Set(&bb)
						bv.Notice.Set("")
						bv.Err.Set("")
					})
				})
			})
		})
	})
}

// briefMarkdownOptions renders plan notes with compact, uniform
// headings so a Brief reads as one calm document rather than a full
// Markdown article.
func (a *App) briefMarkdownOptions() *markdown.Options {
	sc := a.activeScheme()
	opts := &markdown.Options{
		WrapCode: a.md.WrapCode,
		CodeBlock: func(b *markdown.CodeBlockView) {
			a.renderMarkdownCodeBlock(b, sc.Bg, sc.Border, sc.Muted)
		},
	}
	if a.md.Theme != nil {
		th := *a.md.Theme
		th.FontSize = 12
		th.CodeBlockBackground = sc.Bg
		th.CodeBlockBorder = sc.Border
		for i := range th.Headings {
			th.Headings[i].Size = 1.12
			th.Headings[i].Weight = s.Semibold
			th.Headings[i].Rule = false
			th.Headings[i].Top = 0.5
			th.Headings[i].Bottom = 0.3
		}
		opts.Theme = &th
	}
	return opts
}

func (a *App) openBriefEditor(tv *ThreadView, b *protocol.Brief) {
	bv := tv.BriefUI
	if b == nil {
		bv.EditID.Set("")
		bv.Title.Set("")
		bv.Goal.Set("")
		bv.Plan.Set("")
		bv.Criteria.Set("")
	} else {
		bv.EditID.Set(b.ID)
		bv.Title.Set(b.Title)
		bv.Goal.Set(b.Goal)
		bv.Plan.Set(b.PlanMarkdown)
		bv.Criteria.Set(strings.Join(b.AcceptanceCriteria, "\n"))
	}
	bv.Err.Set("")
	bv.Notice.Set("")
	bv.Editing.Set(true)
}

func (a *App) briefEditor(tv *ThreadView) {
	bv := tv.BriefUI
	heading := "New brief"
	if bv.EditID.Get() != "" {
		heading = "Edit brief"
	}
	ui.Text(T(heading)).Style(s.FontWeight(s.Semibold))
	title := ui.TextInput(bv.Title).Placeholder(T("Brief title"))
	title.Label(T("Brief title"))
	title.Style(s.Width(s.Fill))
	goal := ui.TextInput(bv.Goal).Placeholder(T("Goal (optional)"))
	goal.Label(T("Brief goal"))
	goal.Style(s.Width(s.Fill))
	plan := ui.TextArea(bv.Plan).Placeholder(T("Plan Markdown")).Lines(3, 10)
	plan.Label(T("Brief plan"))
	plan.Style(s.Width(s.Fill), s.MinHeight(90))
	crit := ui.TextArea(bv.Criteria).Placeholder(T("One acceptance criterion per line"))
	crit.Label(T("Acceptance criteria"))
	crit.Style(s.Width(s.Fill), s.MinHeight(70))
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		primaryButton("Save brief").Disabled(func() bool { return bv.Busy.Get() }).OnClick(func() {
			a.saveBrief(tv)
		})
		ghostPillButton("Cancel").OnClick(func() {
			bv.Editing.Set(false)
			bv.Err.Set("")
		})
	})
}

func (a *App) saveBrief(tv *ThreadView) {
	b := a.backend
	if b == nil || tv == nil {
		return
	}
	bv := tv.BriefUI
	if bv.Busy.Peek() {
		return
	}
	title := strings.TrimSpace(bv.Title.Peek())
	if title == "" {
		bv.Err.Set("Brief title is required")
		return
	}
	var criteria []string
	for line := range strings.SplitSeq(bv.Criteria.Peek(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			criteria = append(criteria, line)
		}
	}
	req := protocol.SaveBriefRequest{
		ID:                 bv.EditID.Peek(),
		Title:              title,
		Goal:               strings.TrimSpace(bv.Goal.Peek()),
		PlanMarkdown:       bv.Plan.Peek(),
		AcceptanceCriteria: criteria,
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	sid := tv.Thread.Info.ID
	bv.Busy.Set(true)
	bv.Err.Set("")
	bv.Notice.Set("")
	var saved protocol.Brief
	var serr error
	a.guarded(gen, func() {
		saved, serr = b.SaveBrief(ctx, req)
	}, func() bool {
		return a.views[sid] == tv
	}, func() {
		bv.Busy.Set(false)
		if serr != nil {
			bv.Err.Set("Could not save brief: " + serr.Error())
			return
		}
		list := append([]protocol.Brief(nil), bv.List.Peek()...)
		replaced := false
		for i, item := range list {
			if item.ID == saved.ID {
				list[i] = saved
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, saved)
		}
		slices.SortFunc(list, func(x, y protocol.Brief) int { return strings.Compare(x.ID, y.ID) })
		bv.List.Set(list)
		bv.Editing.Set(false)
		bv.EditID.Set(saved.ID)
		bv.Notice.Set("Saved brief " + strconv.Quote(saved.Title))
		tv.Brief.Set(&saved)
		tv.PaneErr.Set("")
	})
}
