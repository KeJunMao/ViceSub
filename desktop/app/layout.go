package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"vicesub/internal/live"
	"vicesub/internal/sub"
)

func (view view) goTo(page int) func() {
	return func() { view.page.Set(page) }
}

func (view view) tool(label string, symbol *core.SVG, press func()) base.Button {
	button := view.button(label, press, icon(symbol, 18, view.ink))
	button.Style.Padding, button.Style.Background = core.All(8), 0
	button.Style.Hover = &core.Style{Background: view.inset}
	button.Style.Selected = &core.Style{Background: view.active}
	button.Tooltip = text(label, 12, view.ink)
	return button
}

func (view view) dialog(id int, title string, height core.Points, render func(*core.Scope) core.Node) core.Node {
	return core.Show{When: func() bool { return view.page.Get() == id }, Then: func(cx *core.Scope) core.Node {
		back := view.goTo(home)
		if id == updateDetails {
			back = view.goTo(options)
		}
		width := core.Points(686)
		closeButton := view.tool("关闭", lucide.X(), back)
		if id == options || id == updateDetails || id == processes {
			width = 566
			closeButton.Style.Background = view.inset
			closeButton.Style.CornerRadius = 17
			closeButton.Style.Hover = &core.Style{Background: view.track.Faded(.65)}
			closeButton.Children = []core.Node{icon(lucide.X(), 16, view.muted)}
		}
		header := row(view.title(title, 22), gap(), closeButton)
		content := render(cx)
		switch id {
		case processes:
			width = 560
		case resources:
			header = view.libraryHeader(title)
		case recapPage:
			width = 748
			header = row(view.title(title, 22), dynamic(func() string {
				return fmt.Sprintf("本次游戏 · %d 条", view.recapSize.Get())
			}, 13, view.muted), gap(), closeButton)
		case updateDetails:
			width = 506
			header = view.updateHeader(closeButton)
		default:
			content = core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1)}, Children: []core.Node{content}}
		}
		animation := core.ModalFade
		if cx.Env().ReduceMotion() {
			animation = core.ModalNone
		}
		return base.Dialog{DefaultOpen: true, Label: title, Animation: animation, OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				back()
			}
		}, BackdropStyle: core.Style{Background: core.RGBA(0x0b0814, .62)},
			PopupStyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(width), MaxHeight: core.Pt(min(height, cx.Env().Window().Height-40)),
					CornerRadius: 22, Padding: core.All(22), Gap: 16, Background: view.pageBG, Overflow: core.Hidden}
			},
			Children: []core.Node{header, content}}
	}}
}

func (view view) settingGroup(items ...core.Node) core.View {
	var children []core.Node
	for _, item := range items {
		if item == nil {
			continue
		}
		if len(children) > 0 {
			divider := view.divider()
			divider.Style.Margin.Left = 30
			children = append(children, divider)
		}
		children = append(children, item)
	}
	card := view.card(children...)
	card.Style.Gap, card.Style.Padding, card.Style.CornerRadius = 0, core.Symmetric(2, 16), 16
	return card
}

func (view view) settingRow(symbol *core.SVG, label string, detail func() string, control core.Node) core.View {
	name := strong(label, 14, view.ink)
	content := flexible(name)
	if detail != nil {
		description := dynamic(detail, 13, view.muted)
		description.MaxLines = 2
		description.Role = core.RoleStatus
		content.Children = append(content.Children, description)
	}
	entry := row(icon(symbol, 18, view.muted), content)
	if control != nil {
		entry.Children = append(entry.Children, control)
	}
	entry.Style.MinHeight = core.Pt(48)
	if detail != nil {
		entry.Style.MinHeight = core.Pt(64)
	}
	entry.Style.Padding = core.Symmetric(8, 0)
	return entry
}

func (view view) settingLink(label string, press func()) base.Button {
	button := view.link(label, nil, press)
	button.Children = append(button.Children, icon(lucide.ChevronRight(), 15, view.muted))
	button.Style.Padding = core.Symmetric(9, 4)
	return button
}

func (view view) preferences(cx *core.Scope) core.Node {
	guide := view.link("新手引导", lucide.BookOpen(), view.goTo(welcome))
	guide.Disabled = view.busy
	return stack(12, view.settingGroup(
		view.settingRow(lucide.Moon(), "深色模式", nil,
			ui.Switch{Label: "深色模式", Checked: func() bool { return view.config.Get().Night },
				OnChange: func(on bool) { view.edit(func(config *preferences) { config.Night = on }) }}),
		view.settingRow(lucide.PictureInPicture2(), "切到其他窗口时继续显示字幕", nil,
			ui.Switch{Label: "切出后继续显示", Checked: func() bool { return view.config.Get().Background },
				OnChange: func(on bool) { view.edit(func(config *preferences) { config.Background = on }) }}),
		view.settingRow(lucide.EyeOff(), "防插帧与录屏捕获", func() string {
			return "使用小黄鸭等插帧工具时建议开启，无字幕时自动隐藏覆盖层，录屏也不会拍到字幕"
		}, ui.Switch{Label: "防插帧/录屏捕获", Checked: func() bool { return view.config.Get().ExcludeFromCapture },
			OnChange: func(on bool) { view.edit(func(config *preferences) { config.ExcludeFromCapture = on }) }})),
		view.settingGroup(
			view.settingRow(lucide.Gamepad2(), "游戏连接", func() string {
				return view.config.Get().Process + "  ·  " + view.status.Get().Message
			}, view.settingLink("选择进程", view.goTo(processes))),
			view.settingRow(lucide.Database(), "字幕资源", view.resourceStatus, view.settingLink("管理资源", view.goTo(resources)))),
		view.updateCard(cx),
		view.settingGroup(view.settingRow(lucide.Gamepad2(), "ViceSub Native", func() string {
			return "游戏内字幕模组 · GTA VI 1.0.2.1 与 VISE 0.5.2"
		}, view.settingLink("了解原生版", view.openNative)), nil),
		row(guide, view.link("闪退与反馈", lucide.MessageCircle(), view.goTo(diagnostics)), gap(),
			view.link("GitHub", lucide.ExternalLink(), view.openReleases)))
}

func (view view) newStudio(cx *core.Scope, escape func()) *studio {
	editor := &studio{view: view, scope: cx, elapsed: core.NewSignal(cx, -time.Second),
		running: core.NewSignal(cx, false), dragOver: core.NewSignal(cx, false),
		focus: core.NewSignal(cx, false), warning: core.NewSignal(cx, ""),
		hover: core.NewSignal(cx, sub.Count), draft: core.NewSignal(cx, sub.Style{}), cursor: core.NewSignal(cx, core.CursorDefault)}
	cx.OnKey("mod+z", func() { editor.restore(view.history.Undo) })
	cx.OnKey("mod+y", func() { editor.restore(view.history.Redo) })
	cx.OnKey("mod+shift+z", func() { editor.restore(view.history.Redo) })
	cx.OnKey("escape", func() {
		if editor.dragging {
			editor.pan(core.PanEvent{Phase: core.GestureCancelled})
			return
		}
		if editor.focus.GetUntracked() || escape == nil {
			editor.focus.Set(false)
		} else {
			escape()
		}
	})
	cx.OnKey("f", func() {
		if !editor.dragging {
			editor.focus.Set(!editor.focus.GetUntracked())
		}
	})
	cx.OnKey("g", func() { editor.grid.Set(!editor.grid.GetUntracked()) })
	for key, delta := range map[string][2]int{"left": {-1, 0}, "right": {1, 0}, "up": {0, -1}, "down": {0, 1}} {
		cx.OnKey(key, func() {
			if !editor.focus.GetUntracked() && !editor.dragging {
				editor.editStyle(func(style *sub.Style) {
					style.Left, style.Top = clampPosition(view.kind.GetUntracked(), style.Left+delta[0], style.Top+delta[1])
				})
			}
		})
	}
	for index, kind := range channels {
		cx.OnKey(fmt.Sprint(index+1), func() { editor.selectTrack(kind) })
	}
	return editor
}

func (view view) workspace(cx *core.Scope) core.Node {
	editor := view.newStudio(cx, nil)
	cx.OnKey("p", editor.toggleDemo)
	return box(core.Style{FlexGrow: 1},
		when(editor.editing, editor.header),
		when(editor.showNativeIntro, editor.nativeBanner),
		box(core.Style{Direction: core.Row, FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 20},
			core.View{TestID: "canvas-panel", StyleFunc: func() core.Style {
				if !editor.editing() {
					return core.Style{Width: core.Pt(editor.dimensions().Width), Height: core.Pt(editor.dimensions().Height)}
				}
				return core.Style{Width: core.Pt(max(506, editor.dimensions().Width) + 32), Height: core.Pt(editor.panelHeight()),
					Padding: core.All(15), Gap: 12, CornerRadius: 19, Background: editor.panel, BorderWidth: 1,
					BorderColor: editor.line, Shadows: shadow(14, 4, editor.shadow)}
			}, Children: []core.Node{
				when(editor.editing, editor.toolbar),
				box(core.Style{FlexGrow: 1, JustifyContent: core.JustifyCenter}, editor.stage()),
				when(editor.editing, editor.tracks),
			}},
			core.Show{When: editor.editing, Then: editor.inspector}),
		when(editor.focus.Get, func() core.Node {
			return centered(0, view.action("退出纯净预览", lucide.Minimize2(), func() { editor.focus.Set(false) }),
				box(core.Style{Height: core.Pt(14)}))
		}),
		view.dialog(resources, "资源库", 740, view.library),
		view.dialog(recapPage, "概要", 650, view.recapPanel),
		view.dialog(options, "设置", 640, view.preferences),
		view.dialog(updateDetails, "发现新版本", 540, view.updateInfo),
		view.dialog(diagnostics, "闪退与反馈", 600, view.feedback),
		view.dialog(processes, "游戏连接", 680, view.picker))
}

func (studio *studio) editing() bool { return !studio.focus.Get() }

const introHeight = 64

func (studio *studio) showNativeIntro() bool {
	return studio.editing() && studio.nativeIntro.Get() && studio.activeEditor.Get() == nil
}

func (studio *studio) nativeBanner() core.Node {
	card := row(icon(lucide.Gamepad2(), 22, studio.accent),
		flexible(strong("ViceSub Native 现已推出", 14, studio.ink),
			text("在游戏内直接显示字幕，可复用桌面版字幕库。需 GTA VI 1.0.2.1 和 VISE 0.5.2。", 12, studio.muted)),
		studio.link("继续使用桌面版", nil, func() { studio.nativeIntro.Set(false) }),
		studio.primary("了解原生版", studio.openNative))
	card.Style.Padding, card.Style.Background, card.Style.CornerRadius = core.Symmetric(8, 16), studio.active, 14
	return box(core.Style{Height: core.Pt(introHeight), Padding: core.Symmetric(0, 24)}, card)
}

func (studio *studio) workspaceHeight() core.Points {
	height := studio.scope.Env().Window().Height
	if studio.showNativeIntro() {
		height -= introHeight
	}
	return height
}

func (studio *studio) panelHeight() core.Points {
	return min(studio.workspaceHeight()-100, max(510, studio.dimensions().Height+180))
}

func (studio *studio) sidebarWidth() core.Points {
	if studio.scope.Env().Window().Width < 1000 {
		return 260
	}
	return 298
}

func (studio *studio) dimensions() core.Size {
	window := studio.scope.Env().Window()
	width, height := window.Width-48, window.Height-74
	ratio := studio.ratio()
	if studio.editing() {
		width, height = width-studio.sidebarWidth()-52, studio.workspaceHeight()-280
	}
	width = max(1, min(width, height*ratio))
	return core.Size{Width: width, Height: width / ratio}
}

func (studio *studio) ratio() core.Points {
	if studio.scene.Get() == 2 {
		pixels := studio.screenshot.Get()
		return pixels.Width / pixels.Height
	}
	if area := studio.status.Get().Area; area.Height > 0 && area.Width > 0 {
		return core.Points(area.Width) / core.Points(area.Height)
	}
	return 16.0 / 9
}

func (studio *studio) statusLabel() string {
	status := studio.status.Get()
	switch {
	case studio.task.Get() == installResources:
		return fmt.Sprintf("安装中  %.0f%%", studio.progress.Get()*100)
	case studio.task.Get() == detectLocal:
		return "检查本地资源"
	case strings.HasPrefix(studio.notice.Get(), "安装未完成"):
		return "安装未完成"
	case status.Failure:
		return "检查字幕库"
	case len(studio.plan.Get().Items) != 0 && !studio.plan.Get().Ready():
		return "准备字幕资源"
	case studio.paused.Get():
		return "已暂停识别"
	case status.PID > 0:
		if status.Audio == live.Connecting {
			return "正在连接音频"
		}
		if status.Area.Width == 0 {
			if !studio.config.Get().Background {
				return "切回游戏显示"
			}
			return "等待游戏窗口"
		}
		if status.Audio == live.Silent {
			return "等待游戏声音"
		}
		return "已连接游戏"
	case strings.HasPrefix(status.Message, "等待 "):
		return "等待游戏启动"
	case strings.Contains(status.Message, "重试"):
		return "正在重新连接"
	default:
		return "正在准备"
	}
}

func (studio *studio) header() core.Node {
	needsSetup := func() bool {
		return studio.status.Get().Failure || studio.task.Get() == installResources || studio.task.Get() == detectLocal ||
			strings.HasPrefix(studio.notice.Get(), "安装未完成") ||
			len(studio.plan.Get().Items) > 0 && !studio.plan.Get().Ready()
	}
	dot := core.View{StyleFunc: func() core.Style {
		color := core.RGB(0xf2ac4b)
		if needsSetup() {
			color = studio.fill
		} else if studio.paused.Get() {
			color = studio.muted
		} else if status := studio.status.Get(); status.Audio == live.Receiving && status.Area.Width > 0 {
			color = core.RGB(0x4ed4a4)
		}
		return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: color, Shadows: []core.BoxShadow{core.Ring(3, color.Faded(.13))}}
	}}
	status := studio.button("", func() {
		if needsSetup() {
			studio.page.Set(resources)
		} else {
			studio.page.Set(processes)
		}
	}, dot, dynamic(studio.statusLabel, 13, studio.ink), icon(lucide.ChevronDown(), 14, studio.muted))
	status.LabelFunc = studio.statusLabel
	status.Style.Gap, status.Style.CornerRadius, status.Style.Background = 10, 20, studio.panel
	status.Tooltip = dynamic(studio.statusMessage, 12, studio.ink)
	toggle := func() { studio.paused.Set(!studio.paused.GetUntracked()); studio.notify() }
	pause := choose(studio.paused.Get,
		func() core.Node { return studio.tool("继续识别", lucide.Play(), toggle) },
		func() core.Node { return studio.tool("暂停识别", lucide.Pause(), toggle) })
	assets := studio.button("资源库", studio.goTo(resources), icon(lucide.Database(), 17, studio.muted), strong("资源库", 14, studio.ink))
	assets.Style.Background = 0
	recap := studio.button("概要", studio.goTo(recapPage), icon(lucide.ScrollText(), 17, studio.muted), strong("概要", 14, studio.ink))
	recap.Style.Background = 0
	settings := studio.tool("设置", lucide.Settings(), studio.goTo(options))
	settings.HintFunc = func() string {
		if studio.hasUpdate() {
			return "有新版本可用"
		}
		return ""
	}
	settings.Tooltip = dynamic(func() string {
		if studio.hasUpdate() {
			return "设置 · 有新版本可用"
		}
		return "设置"
	}, 12, studio.ink)
	settings.Children = append(settings.Children, when(studio.hasUpdate, func() core.Node {
		return core.View{TestID: "update-dot", Style: core.Style{Position: core.Absolute, Top: core.Pt(2), Right: core.Pt(2),
			Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: studio.fill}}
	}))
	return box(core.Style{Height: core.Pt(72), Direction: core.Row, Padding: core.Symmetric(0, 24), AlignItems: core.AlignCenter, Gap: 10},
		mark(36), studio.title("ViceSub", 21), box(core.Style{Width: core.Pt(10)}), status, pause, gap(),
		when(studio.unreadCrash, func() core.Node {
			return studio.link("查看闪退报告", nil, studio.goTo(diagnostics))
		}), recap, assets, box(core.Style{Width: core.Pt(1), Height: core.Pt(19), Background: studio.line}),
		settings)
}

func (studio *studio) statusMessage() string {
	if !studio.plan.Get().Ready() {
		return studio.resourceStatus()
	}
	status := studio.status.Get()
	if status.PID != 0 {
		return studio.config.Get().Process + " · " + status.Message
	}
	return status.Message
}

func (studio *studio) toolbar() core.Node {
	var scenes []core.Node
	for index, picture := range [][]byte{drive, coast} {
		name := []string{"霓虹街景", "落日海岸"}[index]
		pick := studio.button(name, func() {
			studio.sceneRequest++
			studio.scene.Set(index)
			studio.warning.Set("")
		},
			core.Image{Source: core.ImageSource{Data: picture}, ResizeMode: core.Cover,
				Style: core.Style{Width: core.Pt(45), Height: core.Pt(27), CornerRadius: 6}})
		pick.Tooltip = text(name, 12, studio.ink)
		pick.Selected = func() bool { return studio.scene.Get() == index }
		pick.Style.Padding, pick.Style.CornerRadius = core.All(2), 8
		pick.Style.Selected = &core.Style{Shadows: []core.BoxShadow{core.Ring(2, studio.fill)}}
		scenes = append(scenes, pick)
	}
	undo := studio.tool("撤销", lucide.Undo2(), func() { studio.restore(studio.history.Undo) })
	redo := studio.tool("重做", lucide.Redo2(), func() { studio.restore(studio.history.Redo) })
	undo.Disabled = func() bool { return !studio.history.CanUndo() }
	redo.Disabled = func() bool { return !studio.history.CanRedo() }
	grid := studio.tool("参考线", lucide.Grid3x3(), func() { studio.grid.Set(!studio.grid.GetUntracked()) })
	grid.Selected = studio.grid.Get
	grid.Tooltip = text("参考线 · G", 12, studio.ink)
	focus := studio.tool("纯净预览", lucide.Maximize2(), func() { studio.focus.Set(true) })
	focus.Tooltip = text("纯净预览 · F", 12, studio.ink)
	add := studio.tool("使用游戏截图", lucide.ImagePlus(), studio.pickScene)
	add.Tooltip = text("选择截图，或直接拖入画布", 12, studio.ink)
	add.Selected = func() bool { return studio.scene.Get() == 2 }
	play := choose(studio.inDemo, func() core.Node {
		return studio.link("停止", lucide.Square(), studio.toggleDemo)
	}, func() core.Node {
		return studio.link("试播", lucide.Play(), studio.toggleDemo)
	})
	bar := row(studio.title("字幕画布", 17), when(func() bool { return studio.scene.Get() == 2 && studio.dimensions().Width >= 580 }, func() core.Node {
		return text("截图比例", 12, studio.muted)
	}), play, gap(), row(scenes...), add,
		box(core.Style{Width: core.Pt(1), Height: core.Pt(18), Background: studio.line}), undo, redo, grid,
		focus, studio.gameEditorButton())
	bar.Style.Gap = 6
	return bar
}

func (studio *studio) gameEditorButton() core.Node {
	return when(func() bool {
		status := studio.status.Get()
		return status.PID != 0 && !studio.paused.Get() && (status.Area.Width > 0 || !studio.config.Get().Background)
	}, func() core.Node {
		label := func() string {
			if studio.activeEditor.Get() != nil {
				return "退出编辑"
			}
			return "游戏内编辑"
		}
		entry := studio.button("", studio.openEditor, icon(lucide.Gamepad2(), 18, studio.accent),
			when(func() bool { return studio.dimensions().Width >= 640 }, func() core.Node {
				title := dynamic(label, 13, studio.accent)
				title.Style.FontWeight = core.FontWeightSemibold
				return title
			}))
		entry.LabelFunc = label
		entry.Style.Background, entry.Style.Padding = studio.active, core.Symmetric(8, 10)
		entry.Style.Hover = &core.Style{Background: studio.fill.Faded(.22)}
		entry.Tooltip = dynamic(func() string {
			action := "游戏内编辑"
			if studio.activeEditor.Get() != nil {
				action = "保存并退出编辑"
			}
			switch studio.editorKey.Get() {
			case core.HotKeyTaken:
				return action + " · Ctrl+Alt+E 已被占用"
			case core.HotKeyRegistered:
				return action + " · Ctrl+Alt+E"
			}
			return action + " · 编辑时游戏不会暂停"
		}, 12, studio.ink)
		return entry
	})
}

func (studio *studio) tracks() core.Node {
	var tracks []core.Node
	for _, kind := range channels {
		name := channelName(kind)
		disabled := func() bool {
			styles := studio.config.Get().Styles
			return !styles[kind].Enabled && (kind != sub.Radio || !styles[sub.Podcast].Enabled)
		}
		button := studio.button(name, func() { studio.selectTrack(kind) },
			core.Icon{SVG: channelSymbol(kind), StyleFunc: func() core.Style {
				color := channelColor(kind)
				if disabled() {
					color = studio.muted
				}
				return core.Style{Width: core.Pt(18), Height: core.Pt(18), Color: color}
			}}, strong(name, 13, studio.ink),
			when(disabled, func() core.Node {
				return icon(lucide.EyeOff(), 13, studio.muted)
			}))
		button.Selected = func() bool { return channelFor(studio.kind.Get()) == kind }
		button.Style.FlexGrow, button.Style.FlexBasis, button.Style.Padding = 1, core.Pt(0), core.Symmetric(13, 2)
		button.Style.Background, button.Style.CornerRadius = studio.inset, 12
		button.Style.Selected = &core.Style{Background: channelColor(kind).Faded(.15),
			Shadows: []core.BoxShadow{core.Ring(1, channelColor(kind).Faded(.78))}}
		tracks = append(tracks, button)
	}
	rail := row(tracks...)
	rail.Style.Gap = 9
	message := dynamic(func() string {
		if studio.warning.Get() != "" {
			return studio.warning.Get()
		}
		return "当前频道已关闭"
	}, 12, studio.muted)
	hasMessage := func() bool { return studio.warning.Get() != "" || !studio.style().Enabled }
	footer := choose(studio.inDemo, studio.timeline, func() core.Node { return message })
	return stack(8, rail, when(func() bool { return studio.inDemo() || hasMessage() }, func() core.Node {
		return box(core.Style{Height: core.Pt(34), JustifyContent: core.JustifyCenter}, footer)
	}))
}
