package main

import (
	"math"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"vicesub/internal/sub"
)

type studio struct {
	view
	game         *gameEditor
	scope        *core.Scope
	warning      *core.Signal[string]
	dragOver     *core.Signal[bool]
	sceneRequest int
	elapsed      *core.Signal[time.Duration]
	running      *core.Signal[bool]
	stopTick     func() bool
	focus        *core.Signal[bool]
	hover        *core.Signal[sub.Kind]
	draft        *core.Signal[sub.Style]
	frames       [sub.Count]captionBox
	dispatch     dispatchMotion
	stageRef     core.Ref
	stageSize    core.Size
	corner       core.Point
	cursor       *core.Signal[core.Cursor]
	origin       sub.Style
	dragging     bool
	lastSlider   string
}

var channels = [...]sub.Kind{sub.Radio, sub.Music, sub.NPC, sub.Police}

func channelFor(kind sub.Kind) sub.Kind {
	if kind == sub.Podcast {
		return sub.Radio
	}
	return kind
}

func channelName(kind sub.Kind) string {
	if channelFor(kind) == sub.Radio {
		return "电台与播客"
	}
	return sub.Names[kind]
}

func (studio *studio) currentProgram(styles sub.Styles) sub.Kind {
	kind := studio.program.Get()
	if !styles[kind].Enabled && styles[sub.Radio].Enabled != styles[sub.Podcast].Enabled {
		if styles[sub.Podcast].Enabled {
			return sub.Podcast
		}
		return sub.Radio
	}
	return kind
}

func (studio *studio) selectTrack(kind sub.Kind) {
	if kind == sub.Radio {
		styles := studio.config.GetUntracked().Styles
		kind = studio.currentProgram(styles)
		if studio.inDemo() {
			cards := studio.cards(styles)
			if cards[sub.Podcast].Opacity > 0 {
				kind = sub.Podcast
			} else if cards[sub.Radio].Opacity > 0 {
				kind = sub.Radio
			}
		}
	}
	studio.selectChannel(kind)
}

func (studio *studio) style() sub.Style {
	if draft := studio.draft.Get(); draft.Size != 0 {
		return draft
	}
	return studio.config.Get().Styles[studio.kind.Get()]
}

func (studio *studio) selectChannel(kind sub.Kind) {
	if studio.dragging {
		return
	}
	if channelFor(kind) == sub.Radio {
		studio.program.Set(kind)
	}
	if studio.inDemo() {
		studio.pauseDemo()
		styles := studio.config.GetUntracked().Styles
		if studio.cards(styles)[kind].Opacity < .1 {
			cue := [sub.Count]time.Duration{3, 8, 4, 3, 5}[kind] * time.Second
			elapsed := cue + time.Duration(styles[kind].Offset)*time.Millisecond
			if kind == sub.Radio {
				podcastStart := 6*time.Second + time.Duration(styles[sub.Podcast].Offset)*time.Millisecond
				elapsed = min(elapsed, podcastStart-time.Second)
			}
			studio.elapsed.Set(elapsed)
		}
	}
	studio.history.Break()
	studio.kind.Set(kind)
}

func (studio *studio) edit(change func(*preferences)) {
	if studio.game != nil {
		studio.update(change)
		return
	}
	studio.application.edit(change)
}

func (studio *studio) editStyle(change func(*sub.Style)) {
	studio.history.Break()
	studio.lastSlider = ""
	studio.edit(styleChange(studio.kind.GetUntracked(), change))
}

func styleChange(kind sub.Kind, change func(*sub.Style)) func(*preferences) {
	return func(config *preferences) {
		change(&config.Styles[kind])
		if channelFor(kind) == sub.Radio && !config.SeparatePrograms {
			config.Styles[sub.Radio], config.Styles[sub.Podcast] = config.Styles[kind], config.Styles[kind]
		}
	}
}

func (studio *studio) toggleProgramSync() {
	studio.history.Break()
	studio.edit(func(config *preferences) {
		config.SeparatePrograms = !config.SeparatePrograms
		if !config.SeparatePrograms {
			style := config.Styles[studio.kind.GetUntracked()]
			config.Styles[sub.Radio], config.Styles[sub.Podcast] = style, style
		}
	})
}

func (studio *studio) restore(action func() bool) {
	if studio.dragging || !action() {
		return
	}
	next := studio.history.GetUntracked()
	current := studio.config.GetUntracked()
	studio.edit(func(config *preferences) { config.subtitleSettings = next })
	for kind, style := range current.Styles {
		if style != next.Styles[kind] {
			selected := sub.Kind(kind)
			if channelFor(selected) == sub.Radio && !next.SeparatePrograms {
				selected = studio.program.GetUntracked()
			}
			studio.selectChannel(selected)
			return
		}
	}
	studio.selectChannel(studio.program.GetUntracked())
}

func (studio *studio) pickScene() {
	studio.scope.PickFiles(core.PickFilesOptions{Title: "选择游戏截图", Types: []string{".png", ".jpg", ".jpeg", ".webp"}}, func(files []core.File, err error) {
		if err != nil {
			studio.warning.Set("无法打开图片，请重新选择。")
			return
		}
		if len(files) == 0 {
			return
		}
		path := &url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(files[0].Path)}
		studio.loadScene(path.String())
	})
}

func (studio *studio) loadScene(uri string) {
	studio.sceneRequest++
	request := studio.sceneRequest
	path, err := url.Parse(uri)
	if err != nil || path.Scheme != "file" {
		studio.warning.Set("请拖入本机截图。")
		return
	}
	switch strings.ToLower(filepath.Ext(path.Path)) {
	case ".png", ".jpg", ".jpeg", ".webp":
	default:
		studio.warning.Set("请选择 PNG、JPG 或 WebP 截图。")
		return
	}
	studio.scope.ImageSize(core.Src(uri), func(pixels core.Size, err error) {
		if request != studio.sceneRequest {
			return
		}
		if err != nil || pixels.Width <= 0 || pixels.Height <= 0 {
			studio.warning.Set("无法读取图片，请尝试其他截图。")
			return
		}
		studio.custom.Set(uri)
		studio.screenshot.Set(pixels)
		studio.warning.Set("")
		studio.scene.Set(2)
	})
}

func (studio *studio) background() core.ImageSource {
	switch studio.scene.Get() {
	case 1:
		return core.ImageSource{Data: coast}
	case 2:
		return core.Src(studio.custom.Get())
	default:
		return core.ImageSource{Data: drive}
	}
}

func (studio *studio) local(point core.Point) core.Point {
	frame, _ := studio.stageRef.Bounds()
	return core.Point{X: point.X - frame.Origin.X, Y: point.Y - frame.Origin.Y}
}

func (rect captionBox) contains(at core.Point) bool {
	return rect.width > 0 && float32(at.X) >= rect.left-14 && float32(at.X) <= rect.left+rect.width+14 &&
		float32(at.Y) >= rect.top-11 && float32(at.Y) <= rect.top+rect.height+11
}

func (rect captionBox) handle(at core.Point) core.Point {
	if rect.width > 0 {
		for _, across := range []float32{-1, 1} {
			for _, down := range []float32{-1, 1} {
				horizontal := rect.left + rect.width/2 + across*(rect.width/2+9)
				vertical := rect.top + rect.height/2 + down*(rect.height/2+6)
				if math.Hypot(float64(float32(at.X)-horizontal), float64(float32(at.Y)-vertical)) <= 6 {
					return core.Point{X: core.Points(across), Y: core.Points(down)}
				}
			}
		}
	}
	return core.Point{}
}

func (studio *studio) mouseMove(event core.MouseEvent) {
	if studio.dragging || studio.focus.GetUntracked() {
		return
	}
	at := studio.local(event.PagePosition)
	kind := studio.hit(at)
	studio.hover.Set(kind)
	cursor := core.CursorDefault
	if kind < sub.Count {
		cursor = core.CursorGrab
		if kind == studio.kind.GetUntracked() && !studio.running.GetUntracked() {
			if studio.frames[kind].handle(at).X != 0 {
				cursor = core.CursorMove
			}
		}
	}
	studio.cursor.Set(cursor)
}

func (studio *studio) hit(at core.Point) sub.Kind {
	current := studio.kind.GetUntracked()
	if studio.frames[current].contains(at) {
		return current
	}
	for kind := sub.Count - 1; kind >= 0; kind-- {
		if studio.frames[kind].contains(at) {
			return kind
		}
	}
	return sub.Count
}

func (rect captionBox) outline(draw *core.Drawing, color core.Color, selected bool) {
	left, top := rect.left-9, rect.top-6
	width, height := rect.width+18, rect.height+12
	draw.SetLineWidth(3).SetStrokeColor(ink.Faded(.35)).BeginPath().RoundRect(left, top, width, height, 5).Stroke()
	draw.SetStrokeColor(color).SetLineWidth(1.5).BeginPath().RoundRect(left, top, width, height, 5).Stroke()
	if selected {
		for _, across := range []float32{left, left + width} {
			for _, down := range []float32{top, top + height} {
				draw.SetFillColor(white).BeginPath().Ellipse(across, down, 3, 3).Fill().Stroke()
			}
		}
	}
}

func (studio *studio) draw(draw *core.Drawing, bounds core.Size) {
	studio.stageSize = bounds
	width, height := float32(bounds.Width), float32(bounds.Height)
	if width == 0 || height == 0 {
		return
	}
	focus := studio.focus.Get()
	if studio.grid.Get() && !focus {
		draw.Save().SetStrokeColor(white.Faded(.45)).SetLineWidth(1).SetLineDash(4, 4)
		draw.StrokeRect(width*.05, height*.05, width*.9, height*.9)
		for _, part := range []float32{1.0 / 3, .5, 2.0 / 3} {
			draw.BeginPath().MoveTo(width*part, 0).LineTo(width*part, height).MoveTo(0, height*part).LineTo(width, height*part).Stroke()
		}
		draw.Restore()
	}
	selected := studio.kind.Get()
	styles := studio.config.Get().Styles
	styles[selected] = studio.style()
	if draft := studio.draft.Get(); draft.Size != 0 && studio.corner.X == 0 {
		draw.Save().SetFillColor(white.Faded(.85))
		draw.FillRect(width*float32(draft.Left)/100, 0, 1, height).FillRect(0, height*float32(draft.Top)/100, width, 1)
		draw.Restore()
	}
	scale := min(width/1600, height/900)
	if studio.game != nil {
		scale = 1
	}
	logical := core.Size{Width: core.Points(width / scale), Height: core.Points(height / scale)}
	cards := studio.cards(styles)
	elapsed := studio.elapsed.Get()
	if !studio.running.Get() {
		elapsed = -time.Second
	}
	motion := studio.dispatch.frame(cards[sub.Police], elapsed)
	if studio.game != nil && focus {
		motion = studio.game.transition.Get()
	}
	studio.frames = [sub.Count]captionBox{}
	paint := func(kind sub.Kind) {
		style := styles[kind]
		if !style.Enabled || cards[kind].Opacity <= 0 {
			return
		}
		draw.Save().Scale(scale, scale)
		rect := paintCaption(draw, logical, kind, style, cards[kind], 0, motion)
		draw.Restore()
		studio.frames[kind] = captionBox{rect.left * scale, rect.top * scale, rect.width * scale, rect.height * scale}
	}
	for kind := range sub.Count {
		if kind != selected || focus {
			paint(kind)
		}
	}
	if !focus {
		paint(selected)
		if hovered := studio.hover.Get(); hovered < sub.Count && hovered != selected && studio.frames[hovered].width > 0 {
			studio.frames[hovered].outline(draw, white, false)
		}
		if studio.frames[selected].width > 0 && !studio.running.Get() {
			studio.frames[selected].outline(draw, channelColor(channelFor(selected)), true)
		}
	}
}

func clampPosition(kind sub.Kind, left, top int) (int, int) {
	minimum, maximum := 12, 88
	if kind == sub.Music {
		maximum = 82
	} else if kind == sub.Police {
		minimum = 16
	}
	return min(maximum, max(minimum, left)), min(94, max(6, top))
}

func snap(origin int, delta, dimension core.Points) int {
	change := int(math.Round(float64(delta/dimension) * 100))
	if change == 0 {
		return origin
	}
	position := origin + change
	for _, target := range []int{10, 50, 90} {
		if position >= target-1 && position <= target+1 {
			return target
		}
	}
	return position
}

func (studio *studio) pan(event core.PanEvent) {
	if event.Phase == core.GestureBegan {
		at := studio.local(core.Point{X: event.PagePosition.X - event.Translation.X, Y: event.PagePosition.Y - event.Translation.Y})
		kind := studio.hit(at)
		if kind == sub.Count || studio.focus.GetUntracked() {
			return
		}
		studio.corner = core.Point{}
		if kind == studio.kind.GetUntracked() && !studio.running.GetUntracked() {
			studio.corner = studio.frames[kind].handle(at)
		}
		studio.selectChannel(kind)
		studio.origin = studio.style()
		studio.dragging = true
	}
	if !studio.dragging {
		return
	}
	if event.Phase == core.GestureCancelled {
		studio.dragging = false
		studio.draft.Set(sub.Style{})
		return
	}
	next := studio.origin
	if studio.corner.X != 0 {
		distance := event.Translation.X*studio.corner.X + event.Translation.Y*studio.corner.Y
		next.Size = min(48, max(14, next.Size+int(math.Round(float64(distance/4)))))
	} else {
		left := snap(next.Left, event.Translation.X, studio.stageSize.Width)
		top := snap(next.Top, event.Translation.Y, studio.stageSize.Height)
		next.Left, next.Top = clampPosition(studio.kind.GetUntracked(), left, top)
	}
	if event.Phase == core.GestureEnded {
		studio.dragging = false
		studio.editStyle(func(style *sub.Style) { style.Left, style.Top, style.Size = next.Left, next.Top, next.Size })
		studio.draft.Set(sub.Style{})
	} else {
		studio.draft.Set(next)
	}
}

func (studio *studio) captionLabels() string {
	var labels []string
	styles := studio.config.Get().Styles
	for kind, card := range studio.cards(styles) {
		if styles[kind].Enabled && card.Opacity > 0 {
			labels = append(labels, captionLabel(sub.Kind(kind), styles[kind], card))
		}
	}
	return strings.Join(labels, "\n")
}

func (studio *studio) stage() core.Node {
	image := scenery()
	image.Source = core.ImageSource{}
	image.SourceFunc = studio.background
	image.OnError = func(error) {
		if studio.scene.GetUntracked() == 2 {
			studio.scene.Set(0)
			studio.warning.Set("图片无法显示，请尝试其他截图。")
		}
	}
	layer := core.Canvas{Style: core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100)},
		Draw: studio.draw, LabelFunc: studio.captionLabels}
	return core.View{TestID: "preview", Ref: &studio.stageRef, StyleFunc: func() core.Style {
		size := studio.dimensions()
		style := core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height), CornerRadius: 16, AlignSelf: core.AlignCenter,
			Overflow: core.Hidden, Background: ink, Shadows: shadow(20, 7, studio.shadow)}
		if studio.hover.Get() != sub.Count && !studio.focus.Get() {
			style.Cursor = studio.cursor.Get()
		}
		if studio.draft.Get().Size != 0 && studio.corner.X == 0 {
			style.Cursor = core.CursorGrabbing
		}
		return style
	}, Children: []core.Node{image, layer, when(studio.dragOver.Get, func() core.Node {
		return core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{
			Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100), AlignItems: core.AlignCenter,
			JustifyContent: core.JustifyCenter, Background: ink.Faded(.68), BorderWidth: 2, BorderColor: studio.fill, CornerRadius: 16,
		}, Children: []core.Node{strong("松开以使用这张截图", 17, white)}}
	})},
		OnFileDragEnter: func() { studio.dragOver.Set(true) },
		OnFileDragLeave: func() { studio.dragOver.Set(false) },
		OnFileDrop: func(uris []string) {
			studio.dragOver.Set(false)
			if len(uris) > 0 {
				studio.loadScene(uris[0])
			}
		},
		OnMouseMove:  studio.mouseMove,
		OnMouseLeave: func(core.MouseEvent) { studio.hover.Set(sub.Count) },
		OnPan:        studio.pan, OnPress: func(event core.PressEvent) {
			if studio.focus.GetUntracked() {
				studio.focus.Set(false)
			} else if kind := studio.hit(studio.local(event.PagePosition)); kind < sub.Count {
				studio.selectChannel(kind)
			}
		}}
}
