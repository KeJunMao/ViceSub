package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"vicesub/internal/sub"
)

func sample(kind sub.Kind, language string) sub.Card {
	result := sub.Card{Opacity: 1}
	switch kind {
	case sub.Music:
		for index := range result.Lines {
			result.Lines[index] = demoTracks[kind].Track.Cues[index].Text(language)
		}
	case sub.Police:
		result.Lines[1] = demoDispatch[0].Cues[0].Text(language)
		result.Role = demoDispatch[0].Role
	default:
		result.Lines[1] = demoTracks[kind].Track.Cues[0].Text(language)
	}
	return result
}

func (view view) languageOptions(read func() string, change func(string)) core.Node {
	var options []core.Node
	for index, name := range []string{"简中", "双语", "原文", "繁中", "繁双语"} {
		label := []string{"简体中文", "双语", "原文", "繁體中文", "繁中双语"}[index]
		options = append(options, view.option(label, func() bool { return read() == name }, func() { change(name) }))
	}
	return view.segments(options...)
}

func (studio *studio) programs() core.Node {
	var options []core.Node
	for _, kind := range []sub.Kind{sub.Radio, sub.Podcast} {
		options = append(options, studio.option(sub.Names[kind], func() bool { return studio.kind.Get() == kind },
			func() { studio.selectChannel(kind) }))
	}
	mode := choose(func() bool { return !studio.config.Get().SeparatePrograms }, func() core.Node {
		link := studio.link("同步", lucide.Link2(), studio.toggleProgramSync)
		link.Tooltip = text("两种节目共用样式，点击可分开调整", 12, studio.ink)
		return link
	}, func() core.Node {
		unlink := studio.action("独立", lucide.Link2Off(), studio.toggleProgramSync)
		unlink.Tooltip = text("点击将当前设置同步到两种节目", 12, studio.ink)
		return unlink
	})
	return row(flexible(studio.segments(options...)), mode)
}

func (studio *studio) languages() core.Node {
	traditional := func() bool { return strings.HasPrefix(studio.style().Language, "繁") }
	chinese := func() bool { return studio.style().Language != "原文" }
	bilingual := func() bool { return strings.HasSuffix(studio.style().Language, "双语") }
	selectLanguage := func(traditional, both bool) {
		name := "简中"
		switch {
		case both && traditional:
			name = "繁双语"
		case both:
			name = "双语"
		case traditional:
			name = "繁中"
		}
		studio.editStyle(func(style *sub.Style) { style.Language = name })
	}
	return stack(9, row(strong("显示语言", 13, studio.ink), gap(),
		when(func() bool { return studio.kind.Get() == sub.Police }, func() core.Node {
			return row(text("显示角色", 12, studio.muted), ui.Switch{Label: "显示角色", Size: ui.SizeSmall,
				Checked:  func() bool { return studio.style().ShowRole },
				OnChange: func(on bool) { studio.editStyle(func(style *sub.Style) { style.ShowRole = on }) }})
		}),
		when(func() bool { return studio.kind.Get() <= sub.Music && chinese() }, func() core.Node {
			return row(text("繁體", 12, studio.muted), ui.Switch{Label: "繁體中文", Size: ui.SizeSmall, Checked: traditional,
				OnChange: func(on bool) { selectLanguage(on, bilingual()) }})
		})), studio.segments(
		studio.option("中文", func() bool { return chinese() && !bilingual() }, func() { selectLanguage(traditional(), false) }),
		studio.option("双语", bilingual, func() { selectLanguage(traditional(), true) }),
		studio.option("原文", func() bool { return !chinese() }, func() { studio.editStyle(func(style *sub.Style) { style.Language = "原文" }) })))
}

func (studio *studio) swatches() []core.Node {
	var items []core.Node
	for _, hex := range []string{"#FFFFFF", "#FFD580", "#FF91BC", "#D9B1FF", "#9BBEFF", "#73F2D0"} {
		swatch := studio.button(hex, func() { studio.editStyle(func(style *sub.Style) { style.Color = hex }) })
		swatch.Selected = func() bool { return studio.style().Color == hex }
		swatch.Style = core.Style{Width: core.Pt(21), Height: core.Pt(21), CornerRadius: 11, BorderWidth: 1,
			Background: tint(hex), BorderColor: ink.Faded(.16), Hover: &core.Style{Transform: core.Transform{Scale: 1.1}},
			Selected:     &core.Style{Shadows: []core.BoxShadow{core.Ring(2, studio.panel), core.Ring(4, studio.fill)}},
			FocusVisible: &core.Style{Shadows: []core.BoxShadow{core.Ring(3, studio.muted)}}}
		items = append(items, swatch)
	}
	return items
}

func (studio *studio) colors(cx *core.Scope) core.Node {
	var items []core.Node
	for _, swatch := range studio.swatches() {
		items = append(items, swatch, gap())
	}
	pick := studio.tool("屏幕取色", lucide.Pipette(), func() {
		kind := studio.kind.GetUntracked()
		cx.PickScreenColor(func(color core.Color, ok bool) {
			if ok {
				studio.history.Break()
				studio.edit(styleChange(kind, func(style *sub.Style) { style.Color = fmt.Sprintf("#%06X", uint32(color)>>8) }))
			}
		})
	})
	pick.Style.Background = studio.inset
	colors := row(append(items, pick)...)
	colors.Style.Gap = 4
	return stack(6, row(strong("字幕颜色", 13, studio.ink), gap(), dynamic(func() string { return studio.style().Color }, 12, studio.muted)), colors)
}

func (studio *studio) slider(label, unit string, low, high, step float64, field func(*sub.Style) *int) core.Node {
	read := func() int { style := studio.style(); return *field(&style) }
	name := strong(label, 13, studio.ink)
	value := dynamic(func() string { return strconv.Itoa(read()) + unit }, 13, studio.muted)
	slider := ui.Slider{Label: label, Min: low, Max: high, Step: step,
		Value: func() float64 { return float64(read()) },
		OnChange: func(value float64) {
			if studio.lastSlider != label {
				studio.history.Break()
				studio.lastSlider = label
			}
			studio.editSlider(styleChange(studio.kind.GetUntracked(), func(style *sub.Style) { *field(style) = int(value) }))
		}}
	return choose(func() bool { return studio.panelHeight() >= 600 }, func() core.Node {
		return stack(5, row(name, gap(), value), slider)
	}, func() core.Node {
		title, number, compact := name, value, slider
		title.Style.Width = core.Pt(54)
		if label == "末句额外停留" {
			title.Style.Width = core.Pt(80)
		}
		number.Style.Width, number.Style.TextAlign = core.Pt(48), core.TextAlignRight
		if unit == " ms" {
			number.Style.Width = core.Pt(65)
		}
		compact.Style = core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}
		control := row(title, compact, number)
		control.Style.Gap = 6
		return control
	})
}

func (studio *studio) placement() core.Node {
	nudge := func(axis string, amount int) func() {
		return func() {
			studio.editStyle(func(style *sub.Style) {
				if axis == "X" {
					style.Left += amount
				} else {
					style.Top += amount
				}
				style.Left, style.Top = clampPosition(studio.kind.GetUntracked(), style.Left, style.Top)
			})
		}
	}
	stepper := func(axis string) core.Node {
		down := studio.tool("减小"+axis, lucide.Minus(), nudge(axis, -1))
		up := studio.tool("增大"+axis, lucide.Plus(), nudge(axis, 1))
		down.Style.Padding, up.Style.Padding = core.All(4), core.All(4)
		return box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Background: studio.inset, CornerRadius: 8,
			Padding: core.Symmetric(3, 5), Gap: 3}, text(axis, 12, studio.muted), gap(), dynamic(func() string {
			if axis == "X" {
				return fmt.Sprintf("%d%%", studio.style().Left)
			}
			return fmt.Sprintf("%d%%", studio.style().Top)
		}, 13, studio.ink), gap(), down, up)
	}
	var rows []core.Node
	for vertical, top := range []int{10, 50, 90} {
		var cells []core.Node
		for horizontal, left := range []int{18, 50, 82} {
			label := []string{"左上", "顶部居中", "右上", "左侧", "居中", "右侧", "左下", "底部居中", "右下"}[vertical*3+horizontal]
			cell := studio.button(label, func() {
				studio.editStyle(func(style *sub.Style) { style.Left, style.Top = left, top })
			}, core.View{StyleFunc: func() core.Style {
				style := studio.style()
				color := studio.muted
				if style.Left == left && style.Top == top {
					color = studio.fill
				}
				return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: color}
			}})
			cell.Style.Padding, cell.Style.CornerRadius = core.Symmetric(7, 10), 6
			cell.Selected = func() bool { return studio.style().Left == left && studio.style().Top == top }
			cell.Style.Selected = &core.Style{Background: studio.active}
			cells = append(cells, cell)
		}
		rows = append(rows, box(core.Style{Direction: core.Row}, cells...))
	}
	pad := box(core.Style{Padding: core.All(4), CornerRadius: 10, Background: studio.inset}, rows...)
	return stack(9, strong("字幕位置", 13, studio.ink), row(pad, flexible(stepper("X"), stepper("Y"))))
}

func (studio *studio) inspector(cx *core.Scope) core.Node {
	reset := studio.tool("恢复默认", lucide.RotateCcw(), func() {
		studio.editStyle(func(style *sub.Style) {
			enabled := style.Enabled
			*style = sub.Defaults()[studio.kind.GetUntracked()]
			style.Enabled = enabled
		})
	})
	reset.Children = []core.Node{icon(lucide.RotateCcw(), 16, studio.muted)}
	reset.Tooltip = text("恢复当前频道默认样式", 12, studio.ink)
	reset.Disabled = func() bool {
		style := studio.style()
		defaults := sub.Defaults()[studio.kind.Get()]
		defaults.Enabled = style.Enabled
		return style == defaults
	}
	var headers []core.Node
	for kind := range sub.Count {
		headers = append(headers, when(func() bool { return studio.kind.Get() == kind }, func() core.Node {
			header := row(studio.channelIcon(channelFor(kind)), studio.title(channelName(kind), 17), gap(), reset,
				ui.Switch{TestID: fmt.Sprintf("channel-%d", kind), Label: "启用" + sub.Names[kind],
					Checked:  func() bool { return studio.style().Enabled },
					OnChange: func(on bool) { studio.editStyle(func(style *sub.Style) { style.Enabled = on }) }})
			header.Style.Gap = 8
			return header
		}))
	}
	controls := stack(16, box(core.Style{}, headers...),
		when(func() bool { return channelFor(studio.kind.Get()) == sub.Radio }, studio.programs),
		studio.divider(), studio.languages(), studio.colors(cx),
		studio.slider("字号", " pt", 14, 48, 1, func(style *sub.Style) *int { return &style.Size }),
		studio.slider("透明度", "%", 0, 100, 1, func(style *sub.Style) *int { return &style.Transparency }),
		studio.divider(), studio.placement(),
		studio.slider("时间偏移", " ms", -2000, 2000, 25, func(style *sub.Style) *int { return &style.Offset }),
		when(func() bool { return studio.kind.Get() == sub.Police }, func() core.Node {
			return studio.slider("末句额外停留", " 秒", 0, 20, 1, func(style *sub.Style) *int { return &style.ExtraSeconds })
		}))
	controls.StyleFunc = func() core.Style {
		spacing := core.Points(16)
		if studio.kind.Get() == sub.Police || channelFor(studio.kind.Get()) == sub.Radio {
			spacing = 12
		}
		if studio.panelHeight() < 550 && (studio.kind.Get() == sub.Police || channelFor(studio.kind.Get()) == sub.Radio) {
			spacing = 9
		}
		return core.Style{Gap: spacing, Padding: core.Symmetric(spacing+3, 18)}
	}
	return core.View{TestID: "inspector-panel", StyleFunc: func() core.Style {
		return core.Style{Width: core.Pt(studio.sidebarWidth()), Height: core.Pt(studio.panelHeight()), CornerRadius: 19, BorderWidth: 1, BorderColor: studio.line,
			Background: studio.panel, Overflow: core.Hidden, Shadows: shadow(14, 4, studio.shadow)}
	}, Children: []core.Node{core.Scroll{Style: core.Style{FlexGrow: 1}, Children: []core.Node{controls}}}}
}
