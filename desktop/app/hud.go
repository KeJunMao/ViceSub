package main

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"vicesub/internal/sub"
	"vicesub/internal/win"
)

func tint(hex string) core.Color {
	value, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 24)
	if err != nil {
		return core.RGB(0xffffff)
	}
	return core.RGB(uint32(value))
}

type roleLabel struct {
	prefix string
	color  core.Color
}

var dispatchLabels = map[sub.DispatchRole]roleLabel{
	sub.DispatchCenter: {"调度中心：", core.RGB(0x82caff)},
	sub.AirDispatch:    {"空中调度：", core.RGB(0x73f2d0)},
	sub.Officer:        {"警员：", core.RGB(0xffd580)},
	sub.AirOfficer:     {"机组警员：", core.RGB(0xd9b1ff)},
	sub.Tower:          {"机场塔台：", core.RGB(0xff91bc)},
	sub.HelicopterPA:   {"空中喊话：", core.RGB(0xff996e)},
}

func dispatchLabel(role sub.DispatchRole, style sub.Style) roleLabel {
	if !style.ShowRole {
		return roleLabel{}
	}
	label, known := dispatchLabels[role]
	if known && style.Language == "原文" {
		label.prefix = string(role) + ": "
	}
	return label
}

type captionLine struct {
	text string
	font core.Font
	step float32
}

type captionBlock struct {
	lines         []captionLine
	width, height float32
	role          roleLabel
}

type captionBox struct {
	left, top, width, height float32
}

func wrapCaption(draw *core.Drawing, content string, width, size float32) captionBlock {
	var block captionBlock
	for index, paragraph := range strings.Split(content, "\n") {
		font := core.Font{Family: "Microsoft YaHei UI", Size: core.Points(size), Weight: core.FontWeightBold}
		if index > 0 {
			font.Family = "Segoe UI"
			font.Size *= .85
			font.Weight = core.FontWeightSemibold
		}
		step := float32(font.Size) * 1.24
		for _, line := range draw.WrapText(paragraph, width, font) {
			if text := strings.TrimSpace(line.Text); text != "" {
				block.lines = append(block.lines, captionLine{text, font, step})
				block.width = max(block.width, float32(line.Bounds.Size.Width))
				block.height += step
			}
		}
	}
	return block
}

func splitRolePrefix(text, prefix string) (string, string, string) {
	var matched int
	for matched < len(text) && matched < len(prefix) {
		tr, tw := utf8.DecodeRuneInString(text[matched:])
		pr, pw := utf8.DecodeRuneInString(prefix[matched:])
		if tr != pr || tw != pw {
			break
		}
		matched += tw
	}
	if matched == 0 {
		return "", text, ""
	}
	return text[:matched], text[matched:], strings.TrimLeft(prefix[matched:], " ")
}

func (block captionBlock) paint(draw *core.Drawing, left, top, opacity float32, color core.Color) {
	if opacity <= 0 {
		return
	}
	draw.SetAlpha(opacity).SetFillColor(color).SetStrokeColor(core.RGB(0x09090b))
	for _, line := range block.lines {
		center := top + line.step/2
		size := float32(line.font.Size)
		draw.SetLineWidth(max(1.5, size*.135))
		draw.StrokeText(line.text, left, center+size*.022, line.font)
		start := left
		if prefix := block.role.prefix; prefix != "" {
			part, rest, remaining := splitRolePrefix(line.text, prefix)
			if part != "" {
				draw.SetFillColor(block.role.color).FillText(part, left, center, line.font).SetFillColor(color)
				start += draw.MeasureText(part, line.font)
			}
			line.text = rest
			block.role.prefix = remaining
		}
		if line.text != "" {
			draw.FillText(line.text, start, center, line.font)
		}
		top += line.step
	}
}

func captionPosition(kind sub.Kind, style sub.Style, screen float32) (float32, float32, core.TextAlign) {
	center := float32(style.Left) / 100
	span := [sub.Count]float32{.58, .58, .30, .68, .26}[kind]
	span = min(span, 2*(min(center, 1-center)-.025))
	switch kind {
	case sub.Music:
		return (center + span/2) * screen, span * screen, core.TextAlignRight
	case sub.Police:
		return (center - span/2) * screen, span * screen, core.TextAlignLeft
	default:
		return center * screen, span * screen, core.TextAlignCenter
	}
}

func captionOpacity(style sub.Style, fade float64) float32 {
	return float32(fade) * float32(100-min(100, max(0, style.Transparency))) / 100
}

func paintCaption(draw *core.Drawing, bounds core.Size, kind sub.Kind, config sub.Style, card sub.Card, previewScale float32, motion dispatchFrame) captionBox {
	if card.Opacity <= 0 {
		return captionBox{}
	}
	width, height := float32(bounds.Width), float32(bounds.Height)
	scale := max(previewScale, min(width/1600, height/900))
	size := max(10, float32(config.Size)*scale)
	left, span, align := captionPosition(kind, config, width)
	draw.SetTextAlign(align).SetTextBaseline(core.BaselineMiddle).SetLineJoin(core.JoinRound)
	draw.SetTextRendering(core.TextRenderingGeometricPrecision)
	if kind == sub.Police {
		return paintDispatch(draw, config, card, left, span, size, height, motion)
	}
	current := wrapCaption(draw, captionLabel(kind, config, card), span, size)
	top := height*float32(config.Top)/100 - current.height/2
	opacity, color := captionOpacity(config, card.Opacity), tint(config.Color)
	padding := height * .02
	rect := captionBox{left: left - current.width/2, width: current.width, height: current.height}
	if kind == sub.Music {
		previous := wrapCaption(draw, card.Lines[0], span, size*.84)
		next := wrapCaption(draw, card.Lines[2], span, size*.84)
		gap := size * .38
		offset := (previous.height+current.height)/2 + gap
		shift := float32(card.Shift)
		top = max(padding+previous.height+gap, min(top, height-padding-current.height-next.height-gap))
		top += offset * shift
		previous.paint(draw, left, top-gap-previous.height, opacity*(.55+.45*shift), color)
		next.paint(draw, left, top+current.height+gap, opacity*.62*(1-shift), color)
		opacity *= 1 - .38*shift
		rect.width = max(previous.width, current.width, next.width)
		rect.left = left - rect.width
		rect.top = -previous.height - gap
		rect.height += previous.height + next.height + 2*gap
	}
	top = max(padding, min(top, height-current.height-padding))
	current.paint(draw, left, top, opacity, color)
	rect.top += top
	return rect
}

func dispatchMessages(card sub.Card) []sub.DispatchMessage {
	if card.Dispatch[0].Opacity == 0 {
		return []sub.DispatchMessage{{Text: card.Lines[1], Role: card.Role, Opacity: card.Opacity}}
	}
	count := 0
	for _, message := range card.Dispatch {
		if message.Opacity <= 0 {
			break
		}
		count++
	}
	return card.Dispatch[:count]
}

type dispatchFrame struct {
	previous  [3]sub.DispatchMessage
	remaining float32
	outgoing  float32
}

type dispatchMotion struct {
	current, previous [3]sub.DispatchMessage
	started, last     time.Duration
}

func (motion *dispatchMotion) frame(card sub.Card, now time.Duration) dispatchFrame {
	if now < 0 || now < motion.last || card.Dispatch[0].Opacity == 0 {
		*motion = dispatchMotion{current: card.Dispatch, last: now, started: now - time.Second}
		return dispatchFrame{}
	}
	for index, message := range card.Dispatch {
		if !message.SamePlay(motion.current[index]) {
			motion.previous, motion.started = motion.current, now
			break
		}
	}
	motion.current, motion.last = card.Dispatch, now
	age := now - motion.started
	if motion.previous[2].Opacity > 0 && card.Dispatch[2].Opacity > 0 && !motion.previous[0].SamePlay(card.Dispatch[0]) {
		const exit = 75 * time.Millisecond
		if age < exit {
			return dispatchFrame{previous: motion.previous, outgoing: 1 - float32(age)/float32(exit)}
		}
		age -= exit
	}
	remaining := 1 - float32(age)/float32(220*time.Millisecond)
	if remaining <= 0 {
		return dispatchFrame{}
	}
	return dispatchFrame{previous: motion.previous, remaining: remaining * remaining * (3 - 2*remaining)}
}

func paintDispatch(draw *core.Drawing, style sub.Style, card sub.Card, left, span, size, height float32, motion dispatchFrame) captionBox {
	if motion.outgoing > 0 {
		card.Dispatch = motion.previous
		card.Dispatch[0].Opacity *= float64(motion.outgoing)
		motion = dispatchFrame{}
	}
	messages := dispatchMessages(card)
	var blocks [len(card.Dispatch)]captionBlock
	gap, padding := size*.35, height*.02
	measure := func(message sub.DispatchMessage) captionBlock {
		role := dispatchLabel(message.Role, style)
		block := wrapCaption(draw, role.prefix+message.Text, span, size)
		block.role = role
		return block
	}
	anchor := func(total float32) float32 {
		return max(padding, min(height*float32(style.Top)/100-size*.62, height-padding-total))
	}
	rect := captionBox{left: left, height: gap * float32(len(messages)-1)}
	for index, message := range messages {
		block := measure(message)
		blocks[index] = block
		rect.width = max(rect.width, block.width)
		rect.height += block.height
	}
	rect.top = anchor(rect.height)
	var offsets [len(card.Dispatch)]float32
	var extent float32
	for index, previous := range motion.previous {
		if previous.Opacity <= 0 {
			break
		}
		offsets[index] = extent
		extent += measure(previous).height + gap
	}
	oldTop := anchor(extent - gap)
	top := rect.top
	for index, message := range messages {
		from := max(top+size*.4, oldTop+extent)
		alpha := 1 - motion.remaining
		for prior, previous := range motion.previous {
			if previous.Opacity > 0 && message.SamePlay(previous) {
				from, alpha = oldTop+offsets[prior], 1
				break
			}
		}
		position := top + (from-top)*motion.remaining
		blocks[index].paint(draw, left, position, captionOpacity(style, message.Opacity)*alpha, tint(style.Color))
		top += blocks[index].height + gap
	}
	return rect
}

func captionLabel(kind sub.Kind, style sub.Style, card sub.Card) string {
	if kind == sub.Police && card.Lines[1] != "" {
		var labels []string
		for _, message := range dispatchMessages(card) {
			labels = append(labels, dispatchLabel(message.Role, style).prefix+message.Text)
		}
		return strings.Join(labels, "\n")
	}
	return card.Lines[1]
}

func subtitle(kind sub.Kind, style func() sub.Style, frame func() sub.Card, previewScale float32, motion *core.Signal[dispatchFrame]) core.Node {
	return core.Canvas{
		Style:     core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100)},
		LabelFunc: func() string { return captionLabel(kind, style(), frame()) },
		Draw: func(draw *core.Drawing, bounds core.Size) {
			var transition dispatchFrame
			if kind == sub.Police && motion != nil {
				transition = motion.Get()
			}
			paintCaption(draw, bounds, kind, style(), frame(), previewScale, transition)
		},
	}
}

func panelFrame(area win.Area, displays []core.DisplayInfo) core.WindowFrame {
	left, top := core.Points(area.Left), core.Points(area.Top)
	width, height := core.Points(area.Width), core.Points(area.Height)
	result := core.WindowFrame{Move: true, X: left, Y: top, Width: width, Height: height}
	var least, overlap core.Points
	for _, display := range displays {
		if display.Scale > 0 && (least == 0 || core.Points(display.Scale) < least) {
			least = core.Points(display.Scale)
		}
	}
	for _, display := range displays {
		scale := core.Points(display.Scale)
		origin, size := display.Frame.Origin, display.Frame.Size
		startX, startY := origin.X*least, origin.Y*least
		across := min(left+width, startX+size.Width*scale) - max(left, startX)
		down := min(top+height, startY+size.Height*scale) - max(top, startY)
		if across > 0 && down > 0 && across*down > overlap {
			overlap = across * down
			result = core.WindowFrame{Move: true, X: origin.X + (left-startX)/scale, Y: origin.Y + (top-startY)/scale, Width: width / scale, Height: height / scale}
		}
	}
	return result
}

func hasVisibleCaption(cards sub.Cards, styles sub.Styles) bool {
	for kind := range sub.Count {
		card, style := cards[kind], styles[kind]
		if kind == sub.Police {
			if captionOpacity(style, 1) <= 0 {
				continue
			}
			for _, message := range dispatchMessages(card) {
				if message.Opacity > 0 && message.Text != "" {
					return true
				}
			}
			continue
		}
		if captionOpacity(style, card.Opacity) > 0 && (card.Lines[0] != "" || card.Lines[1] != "" || card.Lines[2] != "") {
			return true
		}
	}
	return false
}

func sameVisualCards(left, right sub.Cards) bool {
	for kind := range sub.Count {
		a, b := left[kind], right[kind]
		if a.Lines != b.Lines || a.Role != b.Role || a.Opacity != b.Opacity || a.Shift != b.Shift {
			return false
		}
		for index := range a.Dispatch {
			x, y := a.Dispatch[index], b.Dispatch[index]
			if x.Text != y.Text || x.Role != y.Role || x.Opacity != y.Opacity {
				return false
			}
		}
	}
	return true
}

func nextOverlayDelay(now time.Time, plays sub.Plays, dispatch sub.DispatchQueue, styles sub.Styles, animation dispatchFrame) (time.Duration, bool) {
	if animation.remaining > 0 || animation.outgoing > 0 {
		return time.Second / 60, true
	}
	wait, ok := plays.NextChange(now, styles)
	if dispatchWait, dispatchOK := dispatch.NextChange(now, styles[sub.Police]); dispatchOK && (!ok || dispatchWait < wait) {
		wait, ok = dispatchWait, true
	}
	if !ok {
		return 0, false
	}
	if wait <= 0 {
		return time.Second / 40, true
	}
	return max(time.Millisecond, wait+time.Millisecond), true
}

func (app *application) overlay() {
	cards := core.NewSignalFunc(app.cx, sub.Cards{}, sameVisualCards)
	transition := core.NewSignal(app.cx, dispatchFrame{})
	var motion dispatchMotion
	origin := time.Now()
	frame := core.NewSignal(app.cx, core.WindowFrame{})
	excludeCapture := core.NewMemo(app.cx, func() bool {
		return app.config.Get().ExcludeFromCapture
	})
	var panel *desktop.Window
	editor := core.NewSignal(app.cx, (*gameEditor)(nil))
	app.activeEditor = editor
	app.editorKey = core.NewSignal(app.cx, desktop.HotKeyPending)
	toggleEditor := func(fromMain bool) {
		if active := editor.GetUntracked(); active != nil {
			active.finish(true)
			return
		}
		status := app.status.GetUntracked()
		if status.PID != 0 && status.Area.Width == 0 && !app.config.GetUntracked().Background {
			status.Area = win.Locate(status.PID, true)
		}
		if status.PID == 0 || status.Area.Width <= 0 || status.Area.Height <= 0 || app.paused.GetUntracked() {
			return
		}
		frame.Set(panelFrame(status.Area, app.cx.Env().Displays()))
		session := &gameEditor{snapshot: status, instant: time.Now(), transition: transition}
		session.finish = func(save bool) {
			if editor.GetUntracked() != session {
				return
			}
			if save && session.editor != nil && session.editor.dragging {
				return
			}
			if save && session.window.Visible() && !app.paused.GetUntracked() && app.status.GetUntracked().PID == status.PID {
				session.commit(app)
			}
			editor.Set(nil)
			session.window.Close()
		}
		initialFrame := frame.GetUntracked()
		initialExclude := excludeCapture.GetUntracked()
		session.window = desktop.OpenPanel(app.cx, desktop.PanelOptions{Transparent: true, HideOnBlur: true,
			NoAnimation: true, ExcludeFromCapture: initialExclude, Frame: initialFrame}, func(cx *core.Scope) core.Node {
			appliedFrame := initialFrame
			cx.Effect(func() {
				if next := frame.Get(); next != appliedFrame {
					appliedFrame = next
					desktop.SetWindowFrame(cx, next)
				}
			})
			appliedExclude := initialExclude
			cx.Effect(func() {
				if next := excludeCapture.Get(); next != appliedExclude {
					appliedExclude = next
					desktop.SetWindowExcludedFromCapture(cx, next)
				}
			})
			return session.content(cx, app)
		})
		if session.window == nil {
			return
		}
		editor.Set(session)
		if panel.Visible() {
			panel.Hide()
		}
		if fromMain {
			win.RaiseGame(status.PID)
			desktop.MinimizeWindow(app.cx)
		}
		session.window.Focus()
	}
	app.openEditor = func() { toggleEditor(true) }
	connected := core.NewMemo(app.cx, func() bool {
		return app.status.Get().PID != 0 && !app.paused.Get()
	})
	editorArea := core.NewMemo(app.cx, func() win.Area {
		status := app.status.Get()
		if active := editor.Get(); active != nil && active.snapshot.PID == status.PID && status.Area.Width == 0 && !app.config.Get().Background {
			return win.Locate(status.PID, true)
		}
		return status.Area
	})
	app.cx.Effect(func() {
		if connected.Get() {
			key := desktop.RegisterHotKey(app.cx, "ctrl+alt+e", func() {
				if editor.GetUntracked() != nil || win.Locate(app.status.GetUntracked().PID, false).Width > 0 {
					toggleEditor(false)
				}
			})
			app.cx.Effect(func() { app.editorKey.Set(key.State()) })
		}
	})
	var stop func() bool
	var update func()
	update = func() {
		if stop != nil {
			stop()
			stop = nil
		}
		status := app.status.GetUntracked()
		config := app.config.GetUntracked()
		now := time.Now()
		next := status.Plays.View(now, config.Styles)
		next[sub.Police] = status.Dispatch.View(now, config.Styles[sub.Police])
		if status.PID != 0 && status.PID == app.recapPID && !app.paused.GetUntracked() {
			app.recap.Observe(now, next)
			app.recapSize.Set(app.recap.Len())
		}
		active := editor.GetUntracked()
		if active != nil && active.window.Visible() {
			status.Area = editorArea.GetUntracked()
		}
		visible := status.Area.Width > 0 && status.Area.Height > 0 && !app.paused.GetUntracked()
		if active != nil && (!visible || status.PID != active.snapshot.PID || !active.window.Visible()) {
			active.finish(false)
			active = nil
		}
		if visible {
			frame.Set(panelFrame(status.Area, app.cx.Env().Displays()))
		}
		animation := motion.frame(next[sub.Police], now.Sub(origin))
		showPanel := visible && active == nil && (!config.ExcludeFromCapture || hasVisibleCaption(next, config.Styles) || animation.remaining > 0 || animation.outgoing > 0)
		if showPanel && panel == nil {
			initialFrame := frame.GetUntracked()
			initialExclude := excludeCapture.GetUntracked()
			panel = desktop.OpenPanel(app.cx, desktop.PanelOptions{Transparent: true, NoActivate: true, NoAnimation: true,
				PointerEvents: desktop.WindowPointerNone, ExcludeFromCapture: initialExclude, Frame: initialFrame}, func(cx *core.Scope) core.Node {
				appliedFrame := initialFrame
				cx.Effect(func() {
					if next := frame.Get(); next != appliedFrame {
						appliedFrame = next
						desktop.SetWindowFrame(cx, next)
					}
				})
				appliedExclude := initialExclude
				cx.Effect(func() {
					if next := excludeCapture.Get(); next != appliedExclude {
						appliedExclude = next
						desktop.SetWindowExcludedFromCapture(cx, next)
					}
				})
				var layers []core.Node
				for kind := range sub.Count {
					layers = append(layers, subtitle(kind, func() sub.Style { return app.config.Get().Styles[kind] }, func() sub.Card { return cards.Get()[kind] }, 0, transition))
				}
				return core.View{TestID: "hud", Style: core.Style{FlexGrow: 1}, Children: layers}
			})
		}
		transition.Set(animation)
		cards.Set(next)
		if active != nil && active.editor != nil && active.editor.focus.GetUntracked() {
			styles := active.editor.config.GetUntracked().Styles
			preview := status.Plays.View(now, styles)
			preview[sub.Police] = status.Dispatch.View(now, styles[sub.Police])
			active.live.Set(preview)
		}
		if showPanel && panel != nil {
			if !panel.Visible() {
				panel.Show()
			}
		} else if panel != nil && panel.Visible() {
			panel.Hide()
		}
		if !app.paused.GetUntracked() {
			delay, scheduled := nextOverlayDelay(now, status.Plays, status.Dispatch, config.Styles, animation)
			if active != nil && active.editor != nil && active.editor.focus.GetUntracked() {
				if previewDelay, ok := nextOverlayDelay(now, status.Plays, status.Dispatch, active.editor.config.GetUntracked().Styles, animation); ok && (!scheduled || previewDelay < delay) {
					delay, scheduled = previewDelay, true
				}
			}
			if scheduled {
				stop = app.cx.AfterFunc(delay, update)
			}
		}
	}
	app.cx.Effect(func() {
		if active := editor.Get(); active != nil {
			active.window.Visible()
			if active.editor != nil {
				active.editor.focus.Get()
				active.editor.config.Get()
			}
		}
		app.status.Get()
		app.paused.Get()
		app.config.Get()
		app.cx.Post(update)
	})
}
