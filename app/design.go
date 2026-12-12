package main

import (
	_ "embed"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"vicesub/internal/sub"
)

//go:embed assets/coast.png
var coast []byte

//go:embed assets/Icon.png
var logo []byte

//go:embed assets/drive.png
var drive []byte

var (
	ink   = core.RGB(0x211f2c)
	white = core.RGB(0xffffff)
)

type palette struct {
	pageBG, side, panel, inset, line, track core.Color
	ink, muted, accent, fill, active        core.Color
	good, warning, shadow                   core.Color
}

var daylight = palette{
	pageBG: core.RGB(0xfaf9fc), side: core.RGB(0xf3f1f6), panel: white, inset: core.RGB(0xf1f0f5),
	line: core.RGB(0xe7e5ed), track: core.RGB(0xd4d2dc), ink: ink, muted: core.RGB(0x706e7f),
	accent: core.RGB(0xc6285c), fill: core.RGB(0xe7386d), active: core.RGB(0xfce2eb),
	good: core.RGB(0x128361), warning: core.RGB(0xb45013), shadow: core.RGBA(0x33224a, .06),
}

var midnight = palette{
	pageBG: core.RGB(0x16151c), side: core.RGB(0x1c1b24), panel: core.RGB(0x24232e), inset: core.RGB(0x32313e),
	line: core.RGB(0x383642), track: core.RGB(0x555362), ink: core.RGB(0xf9f7fc), muted: core.RGB(0xb4b0c2),
	accent: core.RGB(0xff88ae), fill: core.RGB(0xe7386d), active: core.RGB(0x492537),
	good: core.RGB(0x69d8ae), warning: core.RGB(0xffb079), shadow: core.RGBA(0x08070c, .16),
}

type view struct {
	*application
	palette
}

func (view view) theme(cx *core.Scope) {
	theme := core.DefaultTheme()
	colors := &theme.Light
	colors.Background, colors.Surface, colors.Border = view.pageBG, view.panel, view.line
	colors.Text, colors.TextMuted, colors.Accent = view.ink, view.muted, view.accent
	colors.Selection, colors.Focus = view.fill.Faded(.2), view.fill.Faded(.48)
	colors.Colors["accentFill"], colors.Colors["track"], colors.Colors["knob"] = view.fill, view.track, white
	colors.Colors["line"] = view.track
	theme.Dark = *colors
	cx.SetTheme(theme)
}

func text(content string, size core.Points, color core.Color) core.Text {
	return core.Text{Content: content, Style: core.Style{FontSize: size, Color: color}}
}

func strong(content string, size core.Points, color core.Color) core.Text {
	label := text(content, size, color)
	label.Style.FontWeight = core.FontWeightSemibold
	return label
}

func (view view) title(content string, size core.Points) core.Text {
	label := text(content, size, view.ink)
	label.Style.FontWeight = core.FontWeightBold
	return label
}

func dynamic(content func() string, size core.Points, color core.Color) core.Text {
	return core.Text{ContentFunc: content, Style: core.Style{FontSize: size, Color: color, FlexShrink: core.Shrink(1)}}
}

func icon(symbol *core.SVG, size core.Points, color core.Color) core.Icon {
	return core.Icon{SVG: symbol, Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), Color: color}}
}

func mark(size core.Points) core.Node {
	return core.Image{Source: core.ImageSource{Data: logo}, ResizeMode: core.Contain,
		Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)}}
}

func scenery() core.Image {
	return core.Image{Source: core.ImageSource{Data: coast}, ResizeMode: core.Cover,
		Style: core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100), Background: core.RGB(0x664275)}}
}

func box(style core.Style, children ...core.Node) core.View {
	return core.View{Style: style, Children: children}
}

func gap() core.View { return box(core.Style{FlexGrow: 1}) }

func row(children ...core.Node) core.View {
	return box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, children...)
}

func stack(spacing core.Points, children ...core.Node) core.View {
	return box(core.Style{Gap: spacing}, children...)
}

func centered(spacing core.Points, children ...core.Node) core.View {
	return box(core.Style{Gap: spacing, AlignItems: core.AlignCenter}, children...)
}

func flexible(children ...core.Node) core.View {
	return box(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4}, children...)
}

func shadow(blur, offset core.Points, color core.Color) []core.BoxShadow {
	return []core.BoxShadow{{Blur: blur, Offset: core.Point{Y: offset}, Color: color}}
}

func (view view) card(children ...core.Node) core.View {
	return box(core.Style{Gap: 15, Background: view.panel, BorderColor: view.line, BorderWidth: 1, CornerRadius: 18,
		Padding: core.All(20), Shadows: shadow(9, 3, view.shadow)}, children...)
}

func (view view) divider() core.View {
	return box(core.Style{Height: core.Pt(1), Background: view.line})
}

func (view view) field(id, label, hint string, value func() string, change func(string)) core.Input {
	return core.Input{TestID: id, Label: label, Value: value, OnChange: change, Placeholder: hint, Style: core.Style{
		Color: view.ink, Background: view.pageBG, PlaceholderColor: view.muted, FontSize: 14, CaretColor: view.accent, Padding: core.Symmetric(10, 13),
		BorderWidth: 1, BorderColor: view.track, CornerRadius: 10, FlexGrow: 1, FlexShrink: core.Shrink(1),
		Focus: &core.Style{BorderColor: view.fill, Shadows: []core.BoxShadow{core.Ring(3, view.fill.Faded(.13))}}}}
}

func when(condition func() bool, content func() core.Node) core.Show {
	return core.Show{When: condition, Then: func(*core.Scope) core.Node { return content() }}
}

func choose(condition func() bool, yes, no func() core.Node) core.Show {
	node := when(condition, yes)
	node.Else = func(*core.Scope) core.Node { return no() }
	return node
}

func (view view) button(label string, press func(), nodes ...core.Node) base.Button {
	return base.Button{Label: label, OnPress: func(core.PressEvent) { press() }, Children: nodes,
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 7,
			Padding: core.Symmetric(9, 14), CornerRadius: 10, Background: view.inset,
			Transition:   core.Transition{Duration: 130 * time.Millisecond, Properties: core.TransitionBackground | core.TransitionTransform},
			FocusVisible: &core.Style{Shadows: []core.BoxShadow{core.Ring(3, view.fill.Faded(.38))}},
			Active:       &core.Style{Opacity: core.Alpha(.75), Transform: core.Transform{Scale: .975}},
			Hover:        &core.Style{Background: view.track.Faded(.65)}, Disabled: &core.Style{Opacity: core.Alpha(.45)}}}
}

func (view view) action(label string, symbol *core.SVG, press func()) base.Button {
	button := view.button(label, press, strong(label, 13, view.ink))
	if symbol != nil {
		button.Children = append([]core.Node{icon(symbol, 16, view.ink)}, button.Children...)
	}
	return button
}

func (view view) link(label string, symbol *core.SVG, press func()) base.Button {
	button := view.button(label, press, strong(label, 13, view.accent))
	if symbol != nil {
		button.Children = append([]core.Node{icon(symbol, 16, view.accent)}, button.Children...)
	}
	button.Style.Background = 0
	button.Style.Padding = core.Symmetric(7, 9)
	button.Style.Hover = &core.Style{Background: view.fill.Faded(.09)}
	return button
}

func (view view) primary(label string, press func()) base.Button {
	button := view.button(label, press, strong(label, 14, white))
	button.Style.Background = view.fill
	button.Style.Gradients = []core.Gradient{core.LinearGradient(110, core.RGB(0xee4164), core.RGB(0xd7266a))}
	button.Style.Shadows = shadow(10, 3, view.fill.Faded(.18))
	button.Style.Padding = core.Symmetric(10, 20)
	button.Style.Hover = &core.Style{Background: core.RGB(0xce245a)}
	return button
}

func (view view) option(label string, selected func() bool, press func()) base.Button {
	button := view.button(label, press, core.Text{Content: label, StyleFunc: func() core.Style {
		style := core.Style{Color: view.muted, FontSize: 13, FontWeight: core.FontWeightSemibold}
		if selected() {
			style.Color = view.ink
		}
		return style
	}})
	button.Selected = selected
	button.Style.Background = 0
	button.Style.FlexGrow, button.Style.FlexBasis = 1, core.Pt(0)
	button.Style.Padding, button.Style.CornerRadius = core.Symmetric(7, 5), 8
	button.Style.Hover = &core.Style{Background: view.panel.Faded(.5)}
	button.Style.Selected = &core.Style{Background: view.panel, Shadows: shadow(5, 1, view.shadow)}
	return button
}

func (view view) segments(options ...core.Node) core.View {
	return box(core.Style{Direction: core.Row, Background: view.inset, Padding: core.All(4), CornerRadius: 12, Gap: 3}, options...)
}

func channelSymbol(kind sub.Kind) *core.SVG {
	return [sub.Count]*core.SVG{lucide.Radio(), lucide.Mic(), lucide.Music2(), lucide.MessagesSquare(), lucide.Siren()}[kind]
}

func channelColor(kind sub.Kind) core.Color {
	return [sub.Count]core.Color{core.RGB(0xf5823e), core.RGB(0xa179ef), core.RGB(0xee4778), core.RGB(0x20ad96), core.RGB(0x4788ed)}[kind]
}

func (view view) channelIcon(kind sub.Kind) core.View {
	symbol, color := channelSymbol(kind), channelColor(kind)
	return box(core.Style{Width: core.Pt(34), Height: core.Pt(34), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
		CornerRadius: 10, Background: color, Gradients: []core.Gradient{core.LinearGradient(160, white.Faded(.2), white.Faded(0))}},
		icon(symbol, 20, white))
}

func (view view) entrance(cx *core.Scope) *core.AnimatedStyle {
	if cx.Env().ReduceMotion() {
		return nil
	}
	fade := core.NewAnimatedValue(cx, 0)
	cx.StartAnimation(core.Timing(fade, 1, core.TimingConfig{Duration: 240 * time.Millisecond, Easing: ui.EaseOutCubic}), nil)
	return &core.AnimatedStyle{Opacity: fade, TranslateY: ui.Lerp(fade, 7, 0)}
}
