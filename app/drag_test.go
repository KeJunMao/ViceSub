package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"vicesub/internal/sub"
)

func TestCaptionHandleCursor(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless cursor inspection")
	}
	var editor *studio
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editor = &studio{
			view:  view{application: newApplication(cx, false)},
			focus: core.NewSignal(cx, false), running: core.NewSignal(cx, false),
			hover: core.NewSignal(cx, sub.Count), cursor: core.NewSignal(cx, core.CursorDefault),
		}
		editor.frames[sub.Music] = captionBox{left: 40, top: 40, width: 100, height: 30}
		return core.View{Ref: &editor.stageRef, TestID: "stage", OnMouseMove: editor.mouseMove,
			StyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(200), Height: core.Pt(120), Cursor: editor.cursor.Get()}
			}}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}))
	for _, left := range []core.Points{31, 149} {
		for _, top := range []core.Points{34, 76} {
			app.HoverAt("id:stage", core.Point{X: left, Y: top})
			if cursor := app.Find("id:stage").Style.Cursor; cursor != core.CursorMove {
				t.Fatalf("corner (%v, %v) cursor %v", left, top, cursor)
			}
		}
	}
}

func TestSubtitleTransparency(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless storage inspection")
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) },
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}), nsgotest.Size(850, 620))
	app.Focus("role:adjustable 透明度")
	app.Key("right")
	app.Find("text:1%")
	raw, _ := app.Storage().GetItem("studio")
	var config preferences
	if err := json.Unmarshal([]byte(raw), &config); err != nil || config.Styles[sub.Music].Transparency != 1 || config.Styles[sub.Police].Transparency != 0 {
		t.Fatal("unexpected saved transparency", config.Styles, err)
	}
	app.Press("role:button 恢复默认")
	app.Find("text:/^0%$/")
	app.Press("role:button 撤销")
	app.Find("text:1%")
}

func TestSliderSave(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless storage inspection")
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) },
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}), nsgotest.Size(1220, 760))
	initial := sub.Defaults()[sub.Music].Size
	checkSaved := func(want int) {
		t.Helper()
		raw, _ := app.Storage().GetItem("studio")
		var config preferences
		if err := json.Unmarshal([]byte(raw), &config); err != nil || config.Styles[sub.Music].Size != want {
			t.Fatalf("saved size %d, want %d, err %v", config.Styles[sub.Music].Size, want, err)
		}
	}
	app.Focus("role:adjustable 字号")
	app.Key("right")
	app.Key("right")
	app.Advance(150 * time.Millisecond)
	app.Key("right")
	app.Advance(100 * time.Millisecond)
	checkSaved(initial + 1)
	app.Advance(110 * time.Millisecond)
	checkSaved(initial + 3)
	app.Advance(time.Second)
	app.Key("right")
	app.Key("right")
	app.Press("role:button 撤销")
	checkSaved(initial + 3)
	app.Advance(time.Second)
	checkSaved(initial + 3)
}

func TestSliderSaveOnClose(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless storage inspection")
	}
	var visible *core.Signal[bool]
	var editor *application
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		visible = core.NewSignal(cx, true)
		return core.Show{When: visible.Get, Then: func(scope *core.Scope) core.Node {
			editor = newApplication(scope, false)
			return core.View{TestID: "editor", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}}
		}}
	})
	app.Find("id:editor")
	app.Post(func() {
		for _, size := range []int{21, 22} {
			editor.editSlider(styleChange(sub.Music, func(style *sub.Style) { style.Size = size }))
		}
		visible.Set(false)
	})
	app.Advance(time.Millisecond)
	if app.Exists("id:editor") {
		t.Fatal("editor still mounted")
	}
	raw, _ := app.Storage().GetItem("studio")
	var config preferences
	if err := json.Unmarshal([]byte(raw), &config); err != nil || config.Styles[sub.Music].Size != 22 {
		t.Fatalf("last slider change lost on close: %v", err)
	}
}
