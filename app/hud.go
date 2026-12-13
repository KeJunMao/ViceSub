package main

import (
	"strconv"
	"strings"
	"time"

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
			length := min(len(prefix), len(line.text))
			part := line.text[:length]
			draw.SetFillColor(block.role.color).FillText(part, left, center, line.font).SetFillColor(color)
			start += draw.MeasureText(part, line.font)
			line.text = line.text[length:]
			block.role.prefix = strings.TrimLeft(prefix[length:], " ")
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

func paintCaption(draw *core.Drawing, bounds core.Size, kind sub.Kind, config sub.Style, card sub.Card, previewScale float32) captionBox {
	if card.Opacity <= 0 {
		return captionBox{}
	}
	width, height := float32(bounds.Width), float32(bounds.Height)
	scale := max(previewScale, min(width/1600, height/900))
	size := max(10, float32(config.Size)*scale)
	left, span, align := captionPosition(kind, config, width)
	draw.SetTextAlign(align).SetTextBaseline(core.BaselineMiddle).SetLineJoin(core.JoinRound)
	draw.SetTextRendering(core.TextRenderingGeometricPrecision)
	current := wrapCaption(draw, captionLabel(kind, config, card), span, size)
	top := height*float32(config.Top)/100 - current.height/2
	opacity, color := float32(card.Opacity), tint(config.Color)
	padding := height * .02
	rect := captionBox{left: left - current.width/2, width: current.width, height: current.height}
	if kind == sub.Police {
		current.role = dispatchLabel(card.Role, config)
		rect.left = left
		top = height*float32(config.Top)/100 - size*.62
	} else if kind == sub.Music {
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

func captionLabel(kind sub.Kind, style sub.Style, card sub.Card) string {
	if kind == sub.Police && card.Lines[1] != "" {
		return dispatchLabel(card.Role, style).prefix + card.Lines[1]
	}
	return card.Lines[1]
}

func subtitle(kind sub.Kind, style func() sub.Style, frame func() sub.Card, previewScale float32) core.Node {
	return core.Canvas{
		Style:     core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100)},
		LabelFunc: func() string { return captionLabel(kind, style(), frame()) },
		Draw: func(draw *core.Drawing, bounds core.Size) {
			paintCaption(draw, bounds, kind, style(), frame(), previewScale)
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

func (app *application) overlay() {
	cards := core.NewSignal(app.cx, sub.Cards{})
	frame := core.NewSignal(app.cx, core.WindowFrame{})
	var panel *desktop.Window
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
		visible := status.Area.Width > 0 && !app.paused.GetUntracked() && next != (sub.Cards{})
		if visible {
			frame.Set(panelFrame(status.Area, app.cx.Env().Displays()))
		}
		if visible && panel == nil {
			panel = desktop.OpenPanel(app.cx, desktop.PanelOptions{Transparent: true, NoActivate: true, NoAnimation: true,
				PointerEvents: desktop.WindowPointerNone, Frame: frame.GetUntracked()}, func(cx *core.Scope) core.Node {
				cx.Effect(func() { desktop.SetWindowFrame(cx, frame.Get()) })
				var layers []core.Node
				for kind := range sub.Count {
					layers = append(layers, subtitle(kind, func() sub.Style { return app.config.Get().Styles[kind] }, func() sub.Card { return cards.Get()[kind] }, 0))
				}
				return core.View{TestID: "hud", Style: core.Style{FlexGrow: 1}, Children: layers}
			})
		}
		cards.Set(next)
		if visible && panel != nil {
			if !panel.Visible() {
				panel.Show()
			}
		} else if panel != nil && panel.Visible() {
			panel.Hide()
		}
		if (status.Plays != (sub.Plays{}) || status.Dispatch.Active()) && !app.paused.GetUntracked() {
			stop = app.cx.AfterFunc(time.Second/40, update)
		}
	}
	app.cx.Effect(func() {
		app.status.Get()
		app.paused.Get()
		app.config.Get()
		app.cx.Post(update)
	})
}
