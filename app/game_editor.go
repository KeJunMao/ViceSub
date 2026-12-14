package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"vicesub/internal/live"
	"vicesub/internal/sub"
)

type gameEditor struct {
	window     *desktop.Window
	snapshot   live.Status
	instant    time.Time
	live       *core.Signal[sub.Cards]
	transition *core.Signal[dispatchFrame]
	editor     *studio
	placement  *core.Signal[core.Bounds]
	automatic  *core.Signal[bool]
	finish     func(bool)
}

func (game *gameEditor) frozen(styles sub.Styles) sub.Cards {
	cards := game.snapshot.Plays.View(game.instant, styles)
	cards[sub.Police] = game.snapshot.Dispatch.View(game.instant, styles[sub.Police])
	return cards
}

func (game *gameEditor) cards(editor *studio, styles sub.Styles) sub.Cards {
	if editor.focus.Get() {
		return game.live.Get()
	}
	cards := game.frozen(styles)
	for _, kind := range channels {
		if kind == sub.Radio {
			kind = editor.currentProgram(styles)
			if kind == sub.Radio {
				cards[sub.Podcast] = sub.Card{}
			} else {
				cards[sub.Radio] = sub.Card{}
			}
		}
		if cards[kind].Opacity <= 0 {
			cards[kind] = sample(kind, styles[kind].Language)
		}
	}
	return cards
}

func (game *gameEditor) commit(app *application) {
	if game.editor == nil {
		return
	}
	next := game.editor.config.GetUntracked().subtitleSettings
	if next != app.config.GetUntracked().subtitleSettings {
		app.history.Break()
		app.edit(func(config *preferences) { config.subtitleSettings = next })
		app.history.Break()
	}
}

func (game *gameEditor) content(cx *core.Scope, app *application) core.Node {
	game.live = core.NewSignal(cx, sub.Cards{})
	game.placement = core.NewSignal(cx, core.Bounds{})
	game.automatic = core.NewSignal(cx, false)
	config := app.config.GetUntracked()
	frozen := game.frozen(config.Styles)
	selected, program := app.kind.GetUntracked(), app.program.GetUntracked()
	if frozen[selected].Opacity <= 0 {
		for kind, card := range frozen {
			if card.Opacity > 0 {
				selected = sub.Kind(kind)
				break
			}
		}
	}
	if frozen[sub.Podcast].Opacity > 0 {
		program = sub.Podcast
	} else if frozen[sub.Radio].Opacity > 0 {
		program = sub.Radio
	}
	local := &application{cx: cx, config: core.NewSignal(cx, config), kind: core.NewSignal(cx, selected),
		program: core.NewSignal(cx, program), grid: core.NewSignal(cx, false),
		history: core.NewHistory(cx, config.subtitleSettings, core.HistoryOptions{})}
	surface := view{application: local, palette: midnight}
	surface.theme(cx)
	cancel := func() { game.finish(false) }
	editor := surface.newStudio(cx, cancel)
	editor.game = game
	game.editor = editor
	done := func() { game.finish(true) }
	cx.OnKey("enter", done)
	stage := core.View{TestID: "game-stage", Ref: &editor.stageRef, StyleFunc: func() core.Style {
		cursor := editor.cursor.Get()
		if editor.draft.Get().Size != 0 {
			cursor = core.CursorGrabbing
		}
		return core.Style{FlexGrow: 1, Cursor: cursor}
	}, OnMouseMove: editor.mouseMove, OnPan: editor.pan, OnPress: func(event core.PressEvent) {
		if editor.focus.GetUntracked() {
			editor.focus.Set(false)
		} else if kind := editor.hit(editor.local(event.PagePosition)); kind < sub.Count {
			editor.selectChannel(kind)
		}
	}, Children: []core.Node{core.Canvas{Draw: editor.draw, Style: core.Style{FlexGrow: 1}, LabelFunc: editor.captionLabels}}}
	return core.View{TestID: "game-editor", Style: core.Style{FlexGrow: 1, JustifyContent: core.JustifyCenter}, Children: []core.Node{
		stage, when(editor.editing, func() core.Node { return game.controls(editor, cancel, done) }),
	}}
}

func (game *gameEditor) controls(editor *studio, cancel, done func()) core.Node {
	var panel core.Ref
	var start, previous core.Bounds
	grip := core.View{TestID: "game-tools-grip", Label: "拖动面板", Style: core.Style{
		Width: core.Pt(28), Height: core.Pt(34), Cursor: core.CursorGrab, CornerRadius: 8,
		AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
		Hover: &core.Style{Background: editor.inset}, Active: &core.Style{Cursor: core.CursorGrabbing},
	}, Children: []core.Node{icon(lucide.GripVertical(), 18, editor.muted)}, OnPan: func(event core.PanEvent) {
		switch event.Phase {
		case core.GestureBegan:
			previous = game.placement.GetUntracked()
			start, _ = panel.Bounds()
		case core.GestureCancelled:
			game.placement.Set(previous)
			return
		}
		next := start
		next.Origin.X += event.Translation.X
		next.Origin.Y += event.Translation.Y
		game.placement.Set(next)
	}}
	tracks := []core.Node{grip}
	for kind := range sub.Count {
		button := editor.button(sub.Names[kind], func() { editor.selectChannel(kind) },
			icon(channelSymbol(channelFor(kind)), 15, channelColor(channelFor(kind))), strong(sub.Names[kind], 12, white))
		button.Selected = func() bool { return editor.kind.Get() == kind }
		button.Style.Background, button.Style.Padding = 0, core.Symmetric(7, 9)
		button.Style.Selected = &core.Style{Background: editor.track.Faded(.72)}
		tracks = append(tracks, button)
	}
	undo := editor.tool("撤销", lucide.Undo2(), func() { editor.restore(editor.history.Undo) })
	redo := editor.tool("重做", lucide.Redo2(), func() { editor.restore(editor.history.Redo) })
	undo.Disabled = func() bool { return !editor.history.CanUndo() }
	redo.Disabled = func() bool { return !editor.history.CanRedo() }
	tracks = append(tracks, gap(), undo, redo)
	header := row(tracks...)
	header.Style.Gap = 3
	resize := func(delta int) func() {
		return func() {
			editor.editStyle(func(style *sub.Style) { style.Size = min(48, max(14, style.Size+delta)) })
		}
	}
	size := row(editor.tool("缩小字号", lucide.Minus(), resize(-1)),
		dynamic(func() string { return fmt.Sprint(editor.style().Size) }, 14, white),
		editor.tool("放大字号", lucide.Plus(), resize(1)))
	size.Style.Gap = 2
	enabled := func() bool { return editor.style().Enabled }
	toggle := func() { editor.editStyle(func(style *sub.Style) { style.Enabled = !style.Enabled }) }
	visibility := choose(enabled, func() core.Node { return editor.tool("隐藏频道", lucide.Eye(), toggle) },
		func() core.Node { return editor.tool("显示频道", lucide.EyeOff(), toggle) })
	language := editor.button("切换字幕语言", func() {
		editor.editStyle(func(style *sub.Style) {
			switch style.Language {
			case "简中":
				style.Language = "双语"
			case "繁中":
				style.Language = "繁双语"
			case "双语":
				style.Language = "原文"
			case "原文":
				style.Language = "简中"
				if editor.kind.GetUntracked() <= sub.Music {
					style.Language = "繁中"
				}
			default:
				style.Language = "简中"
			}
		})
	}, dynamic(func() string { return editor.style().Language }, 12, white))
	language.Style.Padding = core.Symmetric(8, 7)
	colors := row(editor.swatches()...)
	colors.Style.Gap = 10
	tools := row(visibility, size, language, colors, gap(), editor.action("取消", nil, cancel), editor.primary("完成", done))
	tools.Style.Gap = 8
	hint := dynamic(func() string {
		style := editor.style()
		if !style.Enabled {
			return "此频道已关闭，点击眼睛图标打开"
		}
		source := "定格"
		if game.frozen(editor.config.Get().Styles)[editor.kind.Get()].Opacity <= 0 {
			source = "示例"
		}
		return fmt.Sprintf("%s   ·   横向 %d%%   纵向 %d%%   ·   拖动四角缩放", source, style.Left, style.Top)
	}, 12, editor.muted)
	preview := editor.link("实时预览  F", lucide.Maximize2(), func() { editor.focus.Set(true) })
	manual := func() bool { return game.placement.Get().Size.Width > 0 }
	center := func() {
		game.automatic.Set(false)
		game.placement.Set(core.Bounds{})
	}
	reset := when(manual, func() core.Node {
		return editor.tool("面板居中", lucide.LocateFixed(), center)
	})
	mode := choose(func() bool { return game.automatic.Get() && !manual() }, func() core.Node {
		return editor.link("面板居中", lucide.LocateFixed(), center)
	}, func() core.Node {
		return editor.link("自动避让", lucide.MoveVertical(), func() {
			game.automatic.Set(true)
			game.placement.Set(core.Bounds{})
		})
	})
	return core.View{TestID: "game-tools", Ref: &panel, StyleFunc: func() core.Style {
		style := core.Style{Position: core.Absolute, AlignSelf: core.AlignCenter, Width: core.Pt(578),
			Background: core.RGBA(0x171620, .96), BorderWidth: 1, BorderColor: white.Faded(.18),
			CornerRadius: 22, Padding: core.Symmetric(10, 14), Gap: 6, Shadows: shadow(24, 8, ink.Faded(.36))}
		if position := game.placement.Get(); position.Size.Width > 0 {
			window := editor.scope.Env().Window()
			style.Left = core.Pt(max(0, min(position.Origin.X, window.Width-position.Size.Width)))
			style.Top = core.Pt(max(0, min(position.Origin.Y, window.Height-position.Size.Height)))
		} else if game.automatic.Get() {
			if editor.style().Top >= 50 {
				style.Top = core.Pt(18)
			} else {
				style.Bottom = core.Pt(18)
			}
		}
		return style
	}, Children: []core.Node{header, editor.divider(), tools, row(hint, gap(), reset, mode, preview)}}
}
