package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"vicesub/internal/sub"
	"vicesub/internal/win"
)

var (
	ink    = core.RGB(0xf3f3fa)
	muted  = core.RGB(0xa6adc5)
	accent = core.RGB(0x70ead3)
	panel  = core.RGB(0x1a1d2b)
	line   = core.RGB(0x2c3043)
	back   = core.RGB(0x10121d)
	pink   = core.RGB(0xff92ba)
)

func text(content string, size core.Points, color core.Color) core.Text {
	return core.Text{Content: content, Style: core.Style{FontSize: size, Color: color}}
}
func title(content string, size core.Points) core.Text {
	label := text(content, size, ink)
	label.Style.FontWeight = core.FontWeightBold
	return label
}
func dynamic(content func() string, size core.Points, color core.Color) core.Text {
	return core.Text{ContentFunc: content, Style: core.Style{FontSize: size, Color: color, FlexShrink: core.Shrink(1)}}
}
func box(style core.Style, children ...core.Node) core.View {
	return core.View{Style: style, Children: children}
}
func gap() core.Node { return box(core.Style{FlexGrow: 1}) }
func row(children ...core.Node) core.View {
	return box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, children...)
}
func column(children ...core.Node) core.View { return box(core.Style{Gap: 8}, children...) }
func card(children ...core.Node) core.View {
	return box(core.Style{Gap: 16, Background: panel, BorderColor: line, BorderWidth: 1, CornerRadius: 16, Padding: core.All(20)}, children...)
}
func divider() core.View { return box(core.Style{Height: core.Pt(1), Background: line}) }
func field(id, hint string, value func() string, change func(string)) core.Input {
	return core.Input{TestID: id, Value: value, OnChange: change, Placeholder: hint, Style: core.Style{
		Color: ink, Background: back, PlaceholderColor: muted, FontSize: 14, CaretColor: accent, Padding: core.Symmetric(9, 12),
		BorderWidth: 1, BorderColor: line, CornerRadius: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), Focus: &core.Style{BorderColor: accent}}}
}

func action(label string, active func() bool, press func()) base.Button {
	on := func() bool { return active != nil && active() }
	return base.Button{Label: label, OnPress: func(core.PressEvent) { press() }, StyleFunc: func() core.Style {
		color := line
		if on() {
			color = accent
		}
		return core.Style{Background: color, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(9, 15), CornerRadius: 9,
			Cursor: core.CursorPointer, Hover: &core.Style{Opacity: core.Alpha(.82)}, Active: &core.Style{Opacity: core.Alpha(.6)}}
	}, Children: []core.Node{core.Text{Content: label, StyleFunc: func() core.Style {
		color := ink
		if on() {
			color = back
		}
		return core.Style{Color: color, FontSize: 14, FontWeight: core.FontWeightSemibold}
	}}}}
}
func primary(label string, press func()) base.Button {
	return action(label, func() bool { return true }, press)
}
func when(condition func() bool, content func() core.Node) core.Show {
	return core.Show{When: condition, Then: func(*core.Scope) core.Node { return content() }}
}

func wave() core.Node {
	var bars []core.Node
	for index, height := range []core.Points{10, 20, 32, 16, 25, 12} {
		color := accent
		if index > 2 {
			color = pink
		}
		bars = append(bars, box(core.Style{Width: core.Pt(4), Height: core.Pt(height), Background: color, CornerRadius: 3}))
	}
	return box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3}, bars...)
}

func (app *application) layout() core.Node {
	nav := []core.Node{row(wave(), title("ViceSub", 23)), text("GTA VI  /  实时字幕", 13, muted), box(core.Style{Height: core.Pt(20)})}
	var pages []core.Node
	for index, name := range []string{"控制台", "资源管理", "字幕样式", "游戏进程"} {
		nav = append(nav, action(name, func() bool { return app.page.Get() == index }, func() { app.page.Set(index) }))
		pages = append(pages, core.Show{When: func() bool { return app.page.Get() == index }, Then: func(cx *core.Scope) core.Node {
			body := []func(*core.Scope) core.Node{app.dashboard, app.setupView, app.settings, app.picker}[index](cx)
			return core.Scroll{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: []core.Node{
				box(core.Style{Padding: core.All(30), Gap: 20}, row(title(name, 26), gap(), dynamic(app.resourceStatus, 14, accent)), body,
					when(func() bool { return app.saveError.Get() != "" }, func() core.Node { return dynamic(app.saveError.Get, 13, pink) })),
			}}
		}})
	}
	version := core.App().Version
	if version == "" {
		version = "dev"
	}
	nav = append(nav, gap(), divider(), text("ViceSub   /   "+version, 13, muted), text("本地识别 · 离线可用", 12, muted))
	side := box(core.Style{Width: core.Pt(196), Background: core.RGB(0x151724), Padding: core.Symmetric(30, 19), Gap: 12}, nav...)
	return box(core.Style{FlexGrow: 1, Direction: core.Row, Background: back}, side, box(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, pages...))
}

func (app *application) dashboard(cx *core.Scope) core.Node {
	toggle := func() { app.paused.Set(!app.paused.Get()); app.notify() }
	header := card(row(text("游戏音频", 14, muted), gap(), action("选择进程", nil, func() { app.page.Set(processes) }),
		core.Show{When: app.paused.Get, Then: func(*core.Scope) core.Node { return primary("继续识别", toggle) }, Else: func(*core.Scope) core.Node { return primary("暂停识别", toggle) }}),
		dynamic(func() string {
			if app.paused.Get() {
				return "已暂停采集"
			}
			return app.status.Get().Message
		}, 21, ink),
		row(text("切到其他窗口时继续显示", 14, muted), ui.Switch{Label: "切出后继续显示", Checked: func() bool { return app.config.Get().Background }, OnChange: func(on bool) { app.edit(func(config *preferences) { config.Background = on }) }}))
	header.Style.Gradients = []core.Gradient{core.LinearGradient(110, core.RGB(0x192e38), core.RGB(0x26203b))}
	items := []core.Node{row(title("字幕频道", 18), gap(), text("点选频道调整样式", 13, muted))}
	for kind, name := range sub.Names {
		items = append(items, divider(), row(box(core.Style{Width: core.Pt(105)}, title(name, 15)),
			dynamic(func() string {
				style := app.config.Get().Styles[kind]
				return fmt.Sprintf("%s   ·   %d pt   ·   %+d ms", style.Language, style.Size, style.Offset)
			}, 14, muted), gap(), action("调整", nil, func() { app.kind.Set(sub.Kind(kind)); app.page.Set(appearance) }),
			ui.Switch{TestID: fmt.Sprintf("channel-%d", kind), Label: name, Checked: func() bool { return app.config.Get().Styles[kind].Enabled },
				OnChange: func(on bool) { app.edit(func(config *preferences) { config.Styles[kind].Enabled = on }) }}))
	}
	list := card(items...)
	list.Style.Gap = 10
	return box(core.Style{Gap: 16}, header, when(func() bool { return len(app.plan.Get().Items) > 0 && !app.plan.Get().Ready() }, func() core.Node {
		return row(text("部分频道需要安装资源", 14, pink), gap(), primary("打开设置", func() { app.page.Set(resources) }))
	}), list)
}

func (app *application) picker(cx *core.Scope) core.Node {
	search := core.NewSignal(cx, "")
	procs := core.NewSignal(cx, &[]win.Process{})
	warning := core.NewSignal(cx, "")
	refresh := func() {
		all, err := win.Processes()
		if err != nil {
			warning.Set(err.Error())
			return
		}
		procs.Set(&all)
	}
	refresh()
	selectProcess := func(target win.Process) {
		app.pid = target.ID
		app.edit(func(config *preferences) { config.Process = target.Name })
		app.page.Set(home)
	}
	apply := func() {
		name := strings.TrimSpace(search.Get())
		if name == "" {
			warning.Set("请输入游戏进程名")
			return
		}
		name = filepath.Base(strings.Trim(name, "\""))
		if !strings.HasSuffix(strings.ToLower(name), ".exe") {
			name += ".exe"
		}
		selectProcess(win.Process{Name: name})
	}
	filtered := func() []win.Process {
		var result []win.Process
		term := strings.ToLower(strings.TrimSpace(search.Get()))
		for _, proc := range *procs.Get() {
			if strings.Contains(strings.ToLower(fmt.Sprintf("%s %d", proc.Name, proc.ID)), term) {
				result = append(result, proc)
			}
		}
		return result
	}
	return column(card(dynamic(func() string { return "自动连接  ·  " + app.config.Get().Process }, 16, ink),
		text("按进程名或 PID 搜索。游戏尚未启动时，也可以直接保存进程名。", 14, muted),
		row(field("process", "vodka.exe", search.Get, search.Set), primary("使用此名称", apply), action("刷新", nil, refresh)),
		when(func() bool { return warning.Get() != "" }, func() core.Node { return dynamic(warning.Get, 13, pink) })),
		core.Each(filtered, func(proc win.Process) uint32 { return proc.ID }, func(cx *core.Scope, item func() win.Process, index func() int) core.Node {
			proc := item()
			return box(core.Style{Background: panel, CornerRadius: 9, Padding: core.Symmetric(9, 16)}, row(text(proc.Name, 14, ink), gap(), text(fmt.Sprintf("PID %d", proc.ID), 13, muted), action("连接", nil, func() { selectProcess(proc) })))
		}))
}
