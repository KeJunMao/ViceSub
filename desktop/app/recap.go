package main

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"vicesub/internal/sub"
)

type recapFilter struct {
	pid     uint32
	dropped int
	kind    sub.Kind
	term    string
	styles  sub.Styles
}

func (filter recapFilter) matches(entry sub.Entry) bool {
	if filter.kind != sub.Count && filter.kind != entry.Kind {
		return false
	}
	if filter.term == "" {
		return true
	}
	style := filter.styles[entry.Kind]
	content := entry.Title + "\n" + dispatchLabel(entry.Role, style).prefix + entry.Cue.Text(style.Language)
	return strings.Contains(strings.ToLower(content), filter.term)
}

type recapRows struct {
	sub.RecapPage
	loading, failed bool
}

func (view view) recapResults(cx *core.Scope, selected *core.Signal[sub.Kind], search *core.Signal[string], cursor *core.Signal[*sub.RecapCursor]) *core.Signal[*recapRows] {
	rows := core.NewSignal(cx, &recapRows{})
	filter := core.NewMemo(cx, func() recapFilter {
		view.recapSize.Get()
		return recapFilter{pid: view.recapPID, dropped: view.recap.Dropped, kind: selected.Get(),
			term: strings.ToLower(strings.TrimSpace(search.Get())), styles: view.config.Get().Styles}
	})
	cx.Effect(func() {
		filter.Get()
		cursor.Set(&sub.RecapCursor{})
	})
	cx.Effect(func() {
		target := cursor.Get()
		if target == nil {
			return
		}
		query := filter.GetUntracked()
		ctx := cx.Context()
		snapshot := view.recap.Snapshot()
		show := func(page sub.RecapPage, err error) {
			if ctx.Err() != nil || target != cursor.GetUntracked() || query != filter.GetUntracked() {
				return
			}
			if err != nil {
				rows.Set(&recapRows{failed: true})
				return
			}
			updated, ok := view.recap.Update(page, query.matches)
			if !ok {
				cursor.Set(&sub.RecapCursor{})
				return
			}
			rows.Set(&recapRows{RecapPage: updated})
		}
		if !snapshot.Archived() || *target == (sub.RecapCursor{}) && query.kind == sub.Count && query.term == "" {
			show(snapshot.Page(ctx, *target, query.matches))
			return
		}
		rows.Set(&recapRows{loading: true})
		go func() {
			page, err := snapshot.Page(ctx, *target, query.matches)
			cx.Post(func() { show(page, err) })
		}()
	})
	cx.Effect(func() {
		view.recapSize.Get()
		current := rows.GetUntracked()
		if current.loading || current.failed || current.Later {
			return
		}
		page, ok := view.recap.Update(current.RecapPage, filter.GetUntracked().matches)
		if !ok {
			cursor.Set(&sub.RecapCursor{})
			return
		}
		rows.Set(&recapRows{RecapPage: page})
	})
	return rows
}

func (view view) recapPanel(cx *core.Scope) core.Node {
	selected := core.NewSignal(cx, sub.Count)
	search := core.NewSignal(cx, "")
	cursor := core.NewSignal(cx, (*sub.RecapCursor)(nil))
	rows := view.recapResults(cx, selected, search, cursor)
	var filters []core.Node
	for _, kind := range []sub.Kind{sub.Count, sub.Police, sub.NPC, sub.Radio, sub.Podcast, sub.Music} {
		name, symbol, color := "全部", lucide.ScrollText(), view.accent
		if kind != sub.Count {
			name, symbol, color = sub.Names[kind], channelSymbol(kind), channelColor(kind)
		}
		count := dynamic(func() string {
			total := view.recapSize.Get()
			if kind != sub.Count {
				total = view.recap.Counts[kind]
			}
			return fmt.Sprint(total)
		}, 12, view.muted)
		button := view.button("筛选"+name, func() { selected.Set(kind) }, icon(symbol, 17, color), strong(name, 14, view.ink), gap(), count)
		button.Selected = func() bool { return selected.Get() == kind }
		button.Style.Padding, button.Style.Background = core.Symmetric(12, 11), 0
		button.Style.Selected = &core.Style{Background: view.active}
		filters = append(filters, button)
	}
	field := view.field("recap-search", "搜索概要", "搜索字幕、角色或节目名", search.Get, search.Set)
	list := core.List{
		TestID: "recap-list", EstimatedSize: 76, Alignment: core.ListAlignEnd,
		Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		Count:     func() int { return len(rows.Get().Entries) },
		Key:       func(index int) any { return rows.GetUntracked().Entries[index].ID },
		Separator: func(*core.Scope) core.Node { return view.divider() },
		Row: func(cx *core.Scope, cell core.ListRow) core.Node {
			return view.recapRow(func() sub.Entry {
				entries := rows.Get().Entries
				index := cell.Index()
				if index < 0 || index >= len(entries) {
					return sub.Entry{}
				}
				return entries[index]
			})
		},
	}
	body := choose(func() bool { return len(rows.Get().Entries) > 0 }, func() core.Node {
		return list
	}, func() core.Node {
		empty := centered(12, icon(lucide.ScrollText(), 32, view.muted), dynamic(func() string {
			switch {
			case rows.Get().loading:
				return "正在查找字幕…"
			case rows.Get().failed:
				return "暂时无法读取较早的字幕"
			case view.recapSize.Get() == 0:
				return "识别到的字幕会显示在这里"
			case strings.TrimSpace(search.Get()) != "":
				return "没有匹配的字幕"
			default:
				return "这个频道还没有字幕"
			}
		}, 14, view.muted))
		empty.Style.FlexGrow, empty.Style.JustifyContent = 1, core.JustifyCenter
		return empty
	})
	sidebar := box(core.Style{Width: core.Pt(158), Gap: 4}, filters...)
	feed := flexible(row(field), body)
	feed.Style.Gap, feed.Style.Padding, feed.Style.Background, feed.Style.CornerRadius = 10, core.All(14), view.panel, 14
	earlier := view.link("更早", lucide.ChevronLeft(), func() {
		entries := rows.GetUntracked().Entries
		if len(entries) > 0 {
			cursor.Set(&sub.RecapCursor{Before: entries[0].ID})
		}
	})
	earlier.Disabled = func() bool { return !rows.Get().Earlier }
	later := view.link("更新", lucide.ChevronRight(), func() {
		entries := rows.GetUntracked().Entries
		if len(entries) > 0 {
			cursor.Set(&sub.RecapCursor{After: entries[len(entries)-1].ID})
		}
	})
	later.Disabled = func() bool { return !rows.Get().Later }
	latest := view.link("最新", nil, func() { cursor.Set(&sub.RecapCursor{}) })
	latest.Disabled = func() bool { return !rows.Get().Later && !rows.Get().failed }
	note := dynamic(func() string {
		view.recapSize.Get()
		if view.recap.Dropped > 0 {
			return "临时存储受限，部分字幕未保留"
		}
		return "退出游戏或切换进程后清空"
	}, 12, view.muted)
	return stack(14, core.View{StyleFunc: func() core.Style {
		return core.Style{Direction: core.Row, Height: core.Pt(min(500, cx.Env().Window().Height-206)), Gap: 16}
	}, Children: []core.Node{sidebar, feed}},
		row(icon(lucide.Gamepad2(), 15, view.muted), note, gap(),
			dynamic(func() string { return fmt.Sprintf("本页 %d 条", len(rows.Get().Entries)) }, 12, view.muted), earlier, later, latest))
}

func (view view) recapRow(item func() sub.Entry) core.Node {
	stamp := dynamic(func() string { return item().Time.Format("15:04:05") }, 12, view.muted)
	source := dynamic(func() string {
		entry := item()
		label := sub.Names[entry.Kind]
		if entry.Title != "" {
			label += " · " + entry.Title
		}
		return label
	}, 12, view.muted)
	source.MaxLines = 1
	dot := core.View{StyleFunc: func() core.Style {
		return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: channelColor(item().Kind)}
	}}
	content := core.Text{Style: core.Style{Color: view.ink, FontSize: 15}, SpansFunc: func() []core.Span {
		entry := item()
		style := view.config.Get().Styles[entry.Kind]
		label := dispatchLabel(entry.Role, style)
		if !view.config.Get().Night {
			label.color = view.accent
		}
		return []core.Span{{Content: label.prefix, Style: core.Style{Color: label.color, FontWeight: core.FontWeightSemibold}},
			{Content: entry.Cue.Text(style.Language)}}
	}}
	return box(core.Style{Padding: core.Symmetric(12, 4), Gap: 6}, row(dot, source, gap(), stamp), content)
}
