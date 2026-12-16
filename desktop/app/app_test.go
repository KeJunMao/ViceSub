package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"vicesub/internal/live"
	"vicesub/internal/setup"
	"vicesub/internal/sub"
	"vicesub/internal/win"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(main *testing.M) { nsgotest.Main(main) }

func resourceScreen(cx *core.Scope, detect bool, latest func(context.Context) (setup.Release, error)) core.Node {
	app := newApplication(cx, detect)
	app.latest = latest
	return app.layout()
}

func TestLyricsPosition(t *testing.T) {
	left, span, align := captionPosition(sub.Music, sub.Defaults()[sub.Music], 1920)
	if align != core.TextAlignRight || left-span < 1920*.65 || left > 1920*.98 {
		t.Fatal(left, span, align)
	}
}

func capture(app *nsgotest.App, name string) {
	if os.Getenv("VICESUB_SHOTS") != "" && nsgotest.Target() != "" {
		app.Advance(450 * time.Millisecond)
		app.Screenshot(name)
	}
}

func TestFirstRun(t *testing.T) {
	var queries atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return resourceScreen(cx, true, func(context.Context) (setup.Release, error) {
			queries.Add(1)
			return setup.Release{Version: "2099.1.2"}, nil
		})
	}, nsgotest.Size(1060, 760))
	app.WaitFor("text:欢迎使用 ViceSub", 5*time.Second)
	capture(app, "welcome")
	app.Press("role:button 开始设置")
	app.Press("role:button /^双语$/")
	app.Find("label:/You're tuned in/")
	capture(app, "language")
	if queries.Load() != 0 {
		t.Fatal("setup checked for updates before choosing a language")
	}
	app.Press("role:button 继续")
	app.WaitFor("role:button 导入 ZIP", 5*time.Second)
	app.Find("text:准备字幕资源")
	capture(app, "prepare")
	app.Resize(850, 620)
	capture(app, "small-prepare")
	app.Press("role:button 上一步")
	app.Press("role:button 繁中双语")
	app.Find("label:/收聽/")
	app.Press("role:button 上一步")
	app.Press("role:button 开始设置")
	app.Find("label:/收聽/")
	app.Press("role:button 继续")
	app.WaitFor("role:button 导入 ZIP", 5*time.Second)
	app.Press("role:button 上一步")
	app.Find("label:/收聽/")
	app.Press("role:button 稍后设置")
	app.Find("role:button 准备字幕资源")
	if app.Exists("role:button 继续使用桌面版") {
		t.Fatal("new installation showed the upgrade banner")
	}
	raw, _ := app.Storage().GetItem("studio")
	var config preferences
	if err := json.Unmarshal([]byte(raw), &config); err != nil || !config.Onboarded ||
		config.Styles[sub.Radio].Language != "繁双语" || config.Styles[sub.NPC].Language != "双语" {
		t.Fatal("setup preferences", err, config)
	}
	capture(app, "small-home")
	app.Press("role:button 设置")
	app.Press("role:button 新手引导")
	capture(app, "small-welcome")
	app.Press("role:button 返回画布")
}

func TestNativeIntroduction(t *testing.T) {
	start := func(storage map[string]string) *nsgotest.App {
		return nsgotest.Start(t, Root, nsgotest.Size(850, 620), nsgotest.Storage(storage))
	}
	const previous = `{"Onboarded":true,"Process":"vicesub-fixture.exe"}`
	app := start(map[string]string{"studio": previous})
	app.Find("text:ViceSub Native 现已推出")
	banner := app.Find("role:button 了解原生版").Bounds()
	canvas := app.Find("id:canvas-panel").Bounds()
	if banner.Origin.Y+banner.Size.Height > canvas.Origin.Y || canvas.Origin.Y+canvas.Size.Height > 620 {
		t.Fatalf("banner and canvas do not fit: %+v %+v", banner, canvas)
	}
	app.Press("role:button 继续使用桌面版")
	app.WaitForGone("text:ViceSub Native 现已推出", time.Second)
	seen, ok := app.Storage().GetItem("nativeIntro")
	if !ok || len(app.OpenedURLs) != 0 {
		t.Fatal("did not record the introduction or opened an unsolicited link")
	}
	restarted := start(map[string]string{"studio": previous, "nativeIntro": seen})
	if restarted.Exists("role:button 继续使用桌面版") {
		t.Fatal("repeated the introduction")
	}
	restarted.Press("role:button 设置")
	restarted.Press("role:button 了解原生版")
	if len(restarted.OpenedURLs) != 1 || restarted.OpenedURLs[0] != "https://github.com/KeJunMao/ViceSub/tree/main/native" {
		t.Fatal(restarted.OpenedURLs)
	}
}

func TestOfflineLaunch(t *testing.T) {
	dir := os.Getenv("VICESUB_TEST_DB")
	if dir == "" {
		t.Skip("set VICESUB_TEST_DB to a local database")
	}
	config := preferences{Directory: dir, Process: "vicesub-fixture.exe", subtitleSettings: subtitleSettings{Styles: sub.Defaults()}, Onboarded: true, Night: true}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var queries atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return resourceScreen(cx, true, func(context.Context) (setup.Release, error) {
			queries.Add(1)
			return setup.Release{Version: "2099.1.1"}, nil
		})
	}, nsgotest.Size(1220, 760), nsgotest.Storage(map[string]string{"studio": string(raw)}))
	app.WaitFor("text:等待游戏启动", 12*time.Second)
	capture(app, "home")
	app.Press("role:button 设置")
	app.Find("text:4 / 4 资源就绪")
	app.Press("role:button 新手引导")
	app.Press("role:button 开始设置")
	app.Press("role:button 继续")
	app.Find("text:一切就绪")
	capture(app, "ready")
	app.Press("role:button 打开字幕画布")
	app.Find("label:/Follow the lights home/")
	app.Press("role:button 设置")
	app.Press("role:switch 深色模式")
	app.Press("role:button 关闭")
	capture(app, "light")
	if queries.Load() != 0 {
		t.Fatal("offline startup queried releases")
	}
	if os.Getenv("VICESUB_SHOTS") != "" && nsgotest.Target() != "" {
		app.Press("role:button 双语歌词")
		capture(app, "lyrics")
	}
	app.Press("role:button 资源库")
	app.Press("role:button 检查更新")
	app.WaitFor("text:最新发布 · 2099.1.1", 5*time.Second)
	app.Find("role:button 安装更新")
	capture(app, "update")
	app.Press("role:button 暂不更新")
	app.WaitFor("text:资源就绪，可离线使用", 5*time.Second)
	app.Press("role:button 关闭")
	app.Press("role:button 暂停识别")
	app.WaitFor("text:已暂停识别", 2*time.Second)
}

func TestResourceCheck(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless resource check")
	}
	var queries atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return resourceScreen(cx, false, func(context.Context) (setup.Release, error) {
			if queries.Add(1) == 1 {
				return setup.Release{}, errors.New("offline")
			}
			return setup.Release{Version: "2099.1.2"}, nil
		})
	}, nsgotest.Size(850, 620))
	app.Press("role:button 资源库")
	app.Press("role:button 检查更新")
	app.WaitFor("text:查询更新失败", 5*time.Second)
	app.Find("role:button 导入 ZIP")
	app.Press("role:button 检查更新")
	app.WaitFor("text:最新发布 · 2099.1.2", 5*time.Second)
	app.Find("role:button 下载并安装")
	app.Find("text:预计需要")
}

func TestOverlay(t *testing.T) {
	var state *core.Signal[live.Status]
	var config *core.Signal[preferences]
	app := nsgotest.StartApp(t, func(root *core.Scope) {
		root.SetMainView(func(cx *core.Scope) core.Node {
			state = core.NewSignal(cx, live.Status{})
			settings := preferences{subtitleSettings: subtitleSettings{Styles: sub.Defaults()}}
			config = core.NewSignal(cx, settings)
			model := application{cx: cx, config: config, status: state, paused: core.NewSignal(cx, false)}
			model.overlay()
			return text("HUD", 16, ink)
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}))
	app.Post(func() {
		start := time.Now().Add(-5 * time.Second)
		voice := func(content string) sub.Play {
			return sub.Play{Track: &sub.Track{Duration: 30, Cues: []sub.Cue{{Start: 0, End: 30, Chinese: content}}}, Start: start}
		}
		lyrics := &sub.Track{Duration: 40, Cues: []sub.Cue{
			{Start: 0, End: 3, Chinese: "海风渐起", Source: "Sea breeze rising"},
			{Start: 3, End: 30, Chinese: "循着灯光回家", Source: "Follow the lights home"},
			{Start: 30, End: 40, Chinese: "黎明之前", Source: "Before the dawn"},
		}}
		var dispatch sub.DispatchQueue
		for index, line := range []string{"附近有巡逻车吗？", "调度中心，收到。", "我们正在前往市中心的路上。"} {
			report := voice(line)
			report.Track.Role = demoDispatch[index].Role
			arrival := time.Now().Add(time.Duration(index-2) * 450 * time.Millisecond)
			report.Start = arrival.Add(-2 * time.Second)
			report.Track.Cues[0].End = 1.8
			dispatch.Update(report, arrival, sub.Defaults()[sub.Police])
		}
		state.Set(live.Status{Area: win.Area{Left: 120, Top: 90, Width: 1440, Height: 810}, Dispatch: dispatch, Plays: sub.Plays{
			sub.Radio: voice("你正在收听罪城电台。"), sub.NPC: voice("嘿，你也要去市中心吗？"),
			sub.Music: {Track: lyrics, Start: start},
		}})
	})
	app.Advance(100 * time.Millisecond)
	panel := app.Surface("id:hud")
	panel.Find("label:你正在收听罪城电台。")
	panel.Find("label:/Follow the lights home/")
	panel.Find("label:/嘿，你也要去市中心吗/")
	panel.Find("label:/调度中心：附近有巡逻车吗/")
	panel.Find("label:/警员：调度中心，收到/")
	panel.Find("label:/空中调度：我们正在前往市中心/")
	showRole := func(show bool) {
		app.Post(func() {
			settings := config.GetUntracked()
			settings.Styles[sub.Police].ShowRole = show
			config.Set(settings)
		})
		app.Advance(100 * time.Millisecond)
	}
	showRole(false)
	panel.Find("label:/我们正在前往市中心/")
	if panel.Exists("label:/调度中心：|警员：|空中调度：/") {
		t.Fatal("hidden roles remained on existing reports")
	}
	showRole(true)
	panel.Find("label:/空中调度：我们正在前往市中心/")
	if !panel.Config().NoActivate || !panel.Config().Transparent || panel.Config().PointerEvents != core.WindowPointerNone {
		t.Fatal(panel.Config())
	}
	var playing live.Status
	beforeGap := len(panel.Window())
	app.Post(func() {
		playing = state.GetUntracked()
		state.Set(live.Status{Area: playing.Area})
	})
	app.Advance(100 * time.Millisecond)
	if panel.Exists("label:/Follow the lights home/") {
		t.Fatal("caption remained during silence")
	}
	if nsgotest.Target() != "" && !panel.WindowState().Visible {
		t.Fatal("HUD hidden during silence")
	}
	app.Post(func() { state.Set(playing) })
	app.Advance(100 * time.Millisecond)
	panel.Find("label:/Follow the lights home/")
	if commands := panel.Window()[beforeGap:]; len(commands) != 0 {
		t.Fatalf("caption gap changed the HUD window: %+v", commands)
	}
	if nsgotest.Target() == "" {
		return
	}
	if os.Getenv("VICESUB_SHOTS") != "" {
		panel.Screenshot("overlay")
		app.Post(func() {
			status := state.GetUntracked()
			status.Plays[sub.Music] = sub.Play{Start: time.Now().Add(-12 * time.Second), Track: &sub.Track{Duration: 60, Cues: []sub.Cue{
				{Start: 1, End: 4, Chinese: "海风渐起", Source: "Sea breeze rising"},
				{Start: 28, End: 30, Chinese: "循着灯光回家", Source: "Follow the lights home"},
			}}}
			state.Set(status)
		})
		app.Advance(100 * time.Millisecond)
		panel.Find("label:/Sea breeze rising/")
		panel.Screenshot("interlude")
	}
	current := panel.WindowState()
	t.Logf("panel %+v", current)
	if !current.Visible || current.Focused || current.Frame.X > 125 {
		t.Fatal(current)
	}
	app.Post(func() { state.Set(live.Status{}) })
	app.Advance(100 * time.Millisecond)
	if panel.WindowState().Visible {
		t.Fatal("game exit left HUD visible")
	}
}

func TestEditorLayout(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model := newApplication(cx, false)
		game := &gameEditor{instant: time.Now(), finish: func(bool) {}, transition: core.NewSignal(cx, dispatchFrame{})}
		return box(core.Style{FlexGrow: 1}, scenery(), game.content(cx, model))
	}, nsgotest.Size(1000, 640))
	app.Find("role:adjustable 透明度")
	for _, labels := range [][]string{{"电台", "播客", "双语歌词", "路人对白", "警用电台"}, {"实时预览", "取消", "完成"}} {
		size := app.Find("role:button /^" + labels[0] + "$/").Bounds().Size
		for _, label := range labels[1:] {
			got := app.Find("role:button /^" + label + "$/").Bounds().Size
			if delta := got.Width - size.Width; delta < -1 || delta > 1 || got.Height != size.Height {
				t.Fatalf("%s size %v, want %v", label, got, size)
			}
		}
	}
	capture(app, "game-editor")
}

func TestGameEditor(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulated game window")
	}
	var model *application
	app := nsgotest.StartApp(t, func(root *core.Scope) {
		root.SetMainView(func(cx *core.Scope) core.Node {
			model = newApplication(cx, false)
			return model.layout()
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}), nsgotest.Size(1220, 760))
	status := live.Status{PID: 42, Area: win.Area{Width: 1440, Height: 810}}
	if app.Exists("role:button 游戏内编辑") {
		t.Fatal("editor available before connection")
	}
	rail := app.Find("role:button 双语歌词").Bounds()
	status.Plays[sub.Radio] = sub.Play{Start: time.Now().Add(-time.Second), Track: &sub.Track{Duration: 30,
		Cues: []sub.Cue{{End: 30, Chinese: "定格的节目", Source: "On air"}}}}
	app.Post(func() { model.status.Set(status) })
	app.Advance(100 * time.Millisecond)
	if app.Find("role:button 双语歌词").Bounds() != rail {
		t.Fatal("connection shifted channel buttons")
	}
	surfaces := len(app.Surfaces())
	initial := model.config.GetUntracked()
	open := func() *nsgotest.Surface {
		app.Press("role:button 游戏内编辑")
		app.Advance(50 * time.Millisecond)
		return app.Surface("id:game-editor")
	}
	panel := open()
	app.Find("role:button 退出编辑")
	minimized := false
	for _, request := range app.Window {
		if request.Action == nsgotest.WindowMinimize {
			minimized = true
		}
	}
	if !minimized {
		t.Fatal("opening editor from the canvas did not minimize the main window")
	}
	panel.Find("text:/定格/")
	canvas := panel.Find("id:game-stage")
	if !panel.Config().Transparent || canvas.Style.Background != 0 {
		t.Fatal("editor must leave the game visible behind subtitles")
	}
	stage := canvas.Bounds().Size
	tools := panel.Find("id:game-tools").Bounds()
	dx, dy := tools.Origin.X*2+tools.Size.Width-stage.Width, tools.Origin.Y*2+tools.Size.Height-stage.Height
	if dx < -1 || dx > 1 || dy < -1 || dy > 1 {
		t.Fatalf("toolbar not centered: %+v in %+v", tools, stage)
	}
	panel.Drag("id:game-tools-grip", core.Point{X: 100, Y: -80})
	moved := panel.Find("id:game-tools").Bounds()
	if moved.Origin.X != tools.Origin.X+100 || moved.Origin.Y != tools.Origin.Y-80 {
		t.Fatalf("toolbar did not follow grip: %+v -> %+v", tools, moved)
	}
	panel.Press("role:button 路人对白")
	panel.Key("f")
	panel.Key("f")
	if panel.Find("id:game-tools").Bounds() != moved {
		t.Fatal("toolbar moved after channel change or preview")
	}
	panel.Drag("id:game-tools-grip", core.Point{X: stage.Width, Y: stage.Height})
	edge := panel.Find("id:game-tools").Bounds()
	if edge.Origin.X+edge.Size.Width != stage.Width || edge.Origin.Y+edge.Size.Height != stage.Height {
		t.Fatalf("toolbar did not stop at window edge: %+v in %+v", edge, stage)
	}
	panel.Press("role:button 面板居中")
	if panel.Find("id:game-tools").Bounds() != tools {
		t.Fatal("toolbar did not return to center")
	}
	panel.Key("1")
	panel.DragAt("id:game-stage", core.Point{X: stage.Width / 2, Y: stage.Height / 10}, core.Point{Y: stage.Height / 2})
	panel.Find("text:/纵向 60%/")
	if panel.Find("id:game-tools").Bounds() != tools {
		t.Fatal("dragging a subtitle shifted the toolbar")
	}
	panel.Press("role:button 放大字号")
	panel.Press("role:button #FFD580")
	panel.Press("role:button 切换字幕语言")
	panel.Find("label:/On air/")
	panel.Press("role:button 撤销")
	if panel.Exists("label:/On air/") {
		t.Fatal("draft undo did not restore the original language")
	}
	panel.Press("role:button 重做")
	panel.Key("down")
	panel.Key("f")
	app.Advance(50 * time.Millisecond)
	panel.Find("label:/On air/")
	if panel.Exists("label:/海风渐起/") {
		t.Fatal("live preview included sample subtitles")
	}
	if panel.Exists("id:game-tools") || model.config.GetUntracked() != initial {
		t.Fatal("preview leaked controls or saved the draft")
	}
	panel.Key("escape")
	panel.Press("role:button 取消")
	if model.config.GetUntracked() != initial || model.history.CanUndo() {
		t.Fatal("cancel changed saved preferences or history")
	}
	panel = open()
	panel.Focus("role:adjustable 透明度")
	panel.Key("right")
	panel.Key("right")
	panel.Find("text:/^2%$/")
	panel.Press("role:button 撤销")
	panel.Find("text:/^0%$/")
	panel.Focus("role:adjustable 透明度")
	panel.Key("right")
	panel.Find("text:/^1%$/")
	panel.Press("role:button 放大字号")
	panel.Press("role:button #FFD580")
	panel.Key("down")
	panel.Press("role:button 完成")
	got := model.config.GetUntracked().Styles
	want := initial.Styles[sub.Radio]
	want.Size++
	want.Transparency++
	want.Top++
	want.Color = "#FFD580"
	if got[sub.Radio] != want || got[sub.Podcast] != want {
		t.Fatalf("unexpected styles %+v, want %+v", got, want)
	}
	raw, _ := app.Storage().GetItem("studio")
	var saved preferences
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.Styles != got {
		t.Fatalf("saved game styles differ from preview: %v", err)
	}
	app.Press("role:button 撤销")
	if model.config.GetUntracked() != initial {
		t.Fatal("session did not undo as one edit")
	}
	panel = open()
	panel.Press("role:button 放大字号")
	app.Post(func() { model.status.Set(live.Status{}) })
	app.Advance(100 * time.Millisecond)
	if model.config.GetUntracked() != initial {
		t.Fatal("disconnect committed draft")
	}
	if len(app.Surfaces()) != surfaces {
		t.Fatal("disconnect left editor window open")
	}
}

func TestInterface(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) }, nsgotest.Size(1020, 755))
	capture(app, "dashboard")
	app.Press("role:button 暂停识别")
	app.Find("text:已暂停识别")
	app.Press("role:button 继续识别")
	app.Press("id:channel-2")
	if app.Exists("label:/Follow the lights home/") {
		t.Fatal("disabled channel stayed on canvas")
	}
	app.Press("id:channel-2")
	app.Press("role:button 双语歌词")
	app.Press("role:button 原文")
	app.Find("label:/Follow the lights home/")
	app.Press("role:button 恢复默认")
	capture(app, "styles")
	app.Press("role:button 警用电台")
	app.Find("label:/调度中心：附近有巡逻车吗/")
	app.Press("role:button 原文")
	app.Find("label:/Dispatch: Any units nearby/")
	app.Press("role:button /^双语$/")
	app.Find("label:/调度中心：附近有巡逻车吗/")
	app.Find("label:/Any units nearby/")
	app.Find("text:0 秒")
	capture(app, "dispatch")
	app.Press("role:button 资源库")
	app.Type("id:source", "https://example.test/db")
	app.Key("enter")
	app.Find("text:https://example.test/db")
	capture(app, "setup")
	app.Press("role:button 关闭")
	app.Press("role:button 正在准备")
	app.Find("id:process-list")
	capture(app, "connection-list")
	app.Type("id:process", "test-player")
	app.Find("text:没有匹配的进程")
	capture(app, "connection")
	app.Press("role:button 使用此进程")
	app.Press("role:button 正在准备")
	app.Find("text:test-player.exe")
	app.Press("role:button 使用默认进程")
	app.Press("role:button 正在准备")
	if got := app.Find("id:connection-target").Text; got != defaultProcess {
		t.Fatal(got)
	}
	for _, name := range []string{"larp.exe", "victory.exe", "darner.exe", "xsemu.exe", "vodka.exe"} {
		app.Press("role:button 自动连接 " + name)
		app.Press("role:button 正在准备")
		if got := app.Find("id:connection-target").Text; got != name {
			t.Fatalf("selected %s, got %s", name, got)
		}
	}
}

func TestCanvas(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) }, nsgotest.Size(1220, 760))
	capture(app, "workspace")
	canvas := app.Find("id:canvas-panel").Bounds()
	inspector := app.Find("id:inspector-panel").Bounds()
	if canvas.Origin.Y != inspector.Origin.Y || canvas.Size.Height != inspector.Size.Height {
		t.Fatal("misaligned panels", canvas, inspector)
	}
	stage := app.Find("id:preview").Bounds().Size
	if delta := stage.Width*9 - stage.Height*16; delta < -12 || delta > 12 {
		t.Fatal("wrong aspect ratio", stage)
	}
	for _, kind := range channels {
		first, _, _ := strings.Cut(sample(kind, sub.Defaults()[kind].Language).Lines[1], "\n")
		app.Find("label:/" + first + "/")
	}
	if app.Exists("label:/欢迎回到我们的节目/") {
		t.Fatal("radio and podcast should never appear together")
	}
	app.PressAt("id:preview", core.Point{X: stage.Width / 2, Y: stage.Height / 10})
	app.Find("id:channel-0")
	app.Press("role:button /^播客$/")
	app.Find("id:channel-1")
	app.Find("label:/欢迎回到我们的节目/")
	if app.Exists("label:/收听罪城电台/") {
		t.Fatal("podcast did not replace the radio preview")
	}
	app.Press("role:button /^电台$/")
	app.WaitFor("label:/收听罪城电台/", time.Second)
	stage = app.Find("id:preview").Bounds().Size
	app.DragAt("id:preview", core.Point{X: stage.Width / 2, Y: stage.Height / 10},
		core.Point{X: 18, Y: 12}, core.Point{X: stage.Width / 10, Y: stage.Height / 10})
	app.Find("id:channel-0")
	app.WaitFor("text:60%", time.Second)
	app.Find("text:20%")
	app.Press("role:button /^播客$/")
	app.Find("text:60%")
	app.Find("text:20%")
	app.Press("role:button /^电台$/")
	app.Press("role:button 撤销")
	app.Find("text:50%")
	app.Press("role:button 重做")
	app.Find("text:60%")
	if nsgotest.Target() == "windows" {
		fontSize := core.Points(sub.Defaults()[sub.Radio].Size) * stage.Width / 1600
		characters := len([]rune(sample(sub.Radio, "简中").Lines[1]))
		corner := core.Point{X: stage.Width*.6 + fontSize*core.Points(characters)/2 + 9, Y: stage.Height*.2 + fontSize*.62 + 6}
		app.HoverAt("id:preview", corner)
		app.HoverAt("id:preview", core.Point{X: stage.Width*1.2 - corner.X, Y: corner.Y})
		app.DragAt("id:preview", corner, core.Point{X: 12, Y: 12})
		app.WaitFor("text:32 pt", time.Second)
		app.Key("mod+z")
		app.Find("text:26 pt")
	}
	app.Press("role:button 左下")
	app.Find("text:18%")
	app.Key("right")
	app.Find("text:19%")
	app.Press("role:button 参考线")
	app.Press("role:button 落日海岸")
	capture(app, "guides")
	app.Press("role:button 纯净预览")
	if app.Find("id:preview").Bounds().Size.Width <= stage.Width {
		t.Fatal("clean preview should expand")
	}
	capture(app, "focus")
	app.Key("escape")
	app.Find("id:channel-0")
	app.Press("role:button 试播")
	app.Advance(3700 * time.Millisecond)
	app.Find("label:/调度中心：附近有巡逻车吗/")
	app.Find("label:/警员：调度中心，收到/")
	if app.Exists("label:/目标正沿海岸/") {
		t.Fatal("the demo displayed the third dispatch before its start")
	}
	app.Find("label:/夜幕降临/")
	app.Find("label:/Follow the lights home/")
	app.PressAt("id:preview", core.Point{X: stage.Width * .19, Y: stage.Height * .9})
	app.Find("role:button 继续试播")
	app.Advance(3 * time.Second)
	app.Find("label:/夜幕降临/")
	app.Press("role:button #FFD580")
	app.Find("text:#FFD580")
	app.Press("role:button 继续试播")
	app.Find("role:button 暂停试播")
	track := app.Find("id:seek").Bounds().Size
	app.PressAt("id:seek", core.Point{X: track.Width * .67, Y: track.Height / 2})
	app.Find("role:button 继续试播")
	app.Find("id:channel-1")
	app.Find("label:/欢迎回到我们的节目/")
	if app.Exists("label:/夜幕降临/") {
		t.Fatal("radio and podcast overlap during playback")
	}
	capture(app, "timeline")
	app.Press("role:button /^电台$/")
	app.Find("label:/夜幕降临/")
	app.Press("role:button 停止")
	app.Find("label:/收听罪城电台/")
	if nsgotest.Target() == "" {
		app.DropFiles("id:preview", "file:///C:/test.txt")
		app.Find("text:请选择 PNG、JPG 或 WebP 截图。")
		const image = "file:///C:/my%20screen.png"
		app.ImageSizes = map[string]core.Size{image: {Width: 2560, Height: 1080}}
		app.DropFiles("id:preview", image)
		app.WaitFor("text:截图比例", time.Second)
		size := app.Find("id:preview").Bounds().Size
		if delta := size.Width - size.Height*2560/1080; delta < -2 || delta > 2 {
			t.Fatal("expected the dropped aspect ratio", size)
		}
		app.Key("p")
		app.Advance(13 * time.Second)
		app.Find("role:button 试播")
	} else if nsgotest.Target() == "windows" {
		path := filepath.Join(t.TempDir(), "海岸 预览.png")
		if err := os.WriteFile(path, coast, 0600); err != nil {
			t.Fatal(err)
		}
		app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Path: path}} }
		app.Press("role:button 使用游戏截图")
		app.WaitFor("text:截图比例", 3*time.Second)
		size := app.Find("id:preview").Bounds().Size
		if delta := size.Width - 3*size.Height; delta < -3 || delta > 3 {
			t.Fatal("expected the captured aspect ratio", size)
		}
		app.Press("role:button 霓虹街景")
		size = app.Find("id:preview").Bounds().Size
		if delta := size.Width - size.Height*16/9; delta < -2 || delta > 2 {
			t.Fatal("expected restored scene aspect ratio", size)
		}
	}
}

func TestProgramSettings(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) }, nsgotest.Size(850, 620))
	app.Key("1")
	app.Find("id:channel-0")
	app.Press("role:button #FFD580")
	app.Press("role:button /^播客$/")
	app.Find("text:#FFD580")
	capture(app, "programs")
	app.Press("role:button 同步")
	app.Press("role:button #73F2D0")
	app.Press("role:button /^电台$/")
	app.Find("text:#FFD580")
	app.Press("role:button 独立")
	app.Press("role:button /^播客$/")
	app.Find("text:#FFD580")
	app.Key("mod+z")
	app.Find("text:#73F2D0")
	app.Find("role:button 独立")
	app.Key("mod+y")
	app.Find("role:button 同步")
	app.Key("mod+z")
	app.Find("role:button 独立")
	app.Press("id:channel-1")
	app.Find("label:/收听罪城电台/")
	app.Key("4")
	app.Find("id:channel-4")
}

func TestCancelCanvasDrag(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless multi-input test")
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) }, nsgotest.Size(1220, 760))
	stage := app.Find("id:preview").Bounds().Size
	origin := core.Point{X: stage.Width * .5, Y: stage.Height * .91}
	drag := app.Touch("id:preview", origin)
	drag.Move(core.Point{X: stage.Width * .6, Y: origin.Y})
	app.Find("id:channel-3")
	app.Find("text:60%")
	app.Find("text:91%")
	app.Key("1")
	app.Key("p")
	app.Find("id:channel-3")
	app.Find("role:button 试播")
	app.Key("escape")
	drag.Lift()
	app.Find("text:50%")
	app.Find("text:91%")
	if _, saved := app.Storage().GetItem("studio"); saved {
		t.Fatal("cancelled drag saved changes")
	}
}

func TestProgramTimingOverlap(t *testing.T) {
	saved := `{"SeparatePrograms":true,"Styles":[{"Offset":2000},{"Offset":-2000},{},{},{}]}`
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) },
		nsgotest.Size(1220, 760), nsgotest.Storage(map[string]string{"studio": saved}))
	app.Key("1")
	app.Press("role:button 试播")
	app.Press("role:button /^播客$/")
	app.Find("label:/欢迎回到我们的节目/")
	app.Press("role:button /^电台$/")
	app.Find("label:/收听罪城电台/")
	if app.Exists("label:/欢迎回到我们的节目/") {
		t.Fatal("podcast masked selected radio at extreme offsets")
	}
}

func TestDispatchMotion(t *testing.T) {
	style := sub.Defaults()[sub.Police]
	style.ShowRole = false
	start := time.Unix(100, 0)
	var queue sub.DispatchQueue
	var motion dispatchMotion
	drawAt := func(elapsed time.Duration) map[string]float32 {
		card := queue.View(start.Add(elapsed), style)
		draw := core.NewDrawing(nil)
		paintCaption(draw, core.Size{Width: 1600, Height: 900}, sub.Police, style, card, 0, motion.frame(card, elapsed))
		positions := map[string]float32{}
		for _, op := range draw.Ops {
			if op.Kind == core.DrawFillText {
				positions[op.Text] = op.Y
			}
		}
		return positions
	}
	add := func(text string, elapsed time.Duration) {
		now := start.Add(elapsed)
		track := &sub.Track{Cues: []sub.Cue{{End: 1, Chinese: text}}}
		queue.Update(sub.Play{Track: track, Start: now}, now, style)
		drawAt(elapsed)
	}
	add("一", 0)
	enter := drawAt(110 * time.Millisecond)
	settled := drawAt(220 * time.Millisecond)
	if enter["一"] <= settled["一"] || settled["一"] == 0 {
		t.Fatal("new report did not slide into place", enter, settled)
	}
	add("二", time.Second)
	add("三", 2*time.Second)
	before := drawAt(2500 * time.Millisecond)
	add("四", 3*time.Second)
	exit := drawAt(3050 * time.Millisecond)
	middle := drawAt(3185 * time.Millisecond)
	after := drawAt(3300 * time.Millisecond)
	if len(exit) != 3 || exit["四"] != 0 || len(middle) != 3 || middle["一"] != 0 ||
		!(before["二"] > middle["二"] && middle["二"] > after["二"]) {
		t.Fatal("replacement jumped or exceeded three reports", before, exit, middle, after)
	}
	drawAt(5350 * time.Millisecond)
	shifting := drawAt(5460 * time.Millisecond)
	done := drawAt(5570 * time.Millisecond)
	if !(after["三"] > shifting["三"] && shifting["三"] > done["三"]) || done["三"] != settled["一"] {
		t.Fatal("expired row did not close smoothly", after, shifting, done)
	}
}

func TestCaptionTransparency(t *testing.T) {
	for kind := range sub.Count {
		style := sub.Defaults()[kind]
		card := sub.Card{Opacity: .5, Lines: [3]string{1: "字幕"}}
		if kind == sub.Police {
			card.Dispatch[0] = sub.DispatchMessage{Text: "字幕", Role: sub.Officer, Opacity: .5}
		}
		for transparency, want := range map[int]float32{0: .5, 50: .25, 100: 0} {
			style.Transparency = transparency
			draw := core.NewDrawing(nil)
			paintCaption(draw, core.Size{Width: 1600, Height: 900}, kind, style, card, 0, dispatchFrame{})
			var alpha, painted float32
			for _, op := range draw.Ops {
				switch op.Kind {
				case core.DrawAlpha:
					alpha = op.A
				case core.DrawFillText, core.DrawStrokeText:
					painted = alpha
					if alpha != want {
						t.Fatalf("channel %d transparency %d: alpha %v, want %v", kind, transparency, alpha, want)
					}
				}
			}
			if painted != want {
				t.Fatalf("channel %d transparency %d: missing caption", kind, transparency)
			}
		}
	}
}

func TestDispatchLabels(t *testing.T) {
	style := sub.Defaults()[sub.Police]
	colors := make(map[core.Color]bool)
	for _, role := range []sub.DispatchRole{sub.DispatchCenter, sub.AirDispatch, sub.Officer, sub.AirOfficer, sub.Tower, sub.HelicopterPA} {
		label := dispatchLabel(role, style)
		if !strings.HasSuffix(label.prefix, "：") || label.color == 0 || label.color == tint(style.Color) || colors[label.color] {
			t.Fatal("missing or duplicate role color", role, label)
		}
		colors[label.color] = true
	}
	style.Language, style.Color = "双语", "#C0FFEE"
	card := sub.Card{Lines: [3]string{1: "收到：明白。\nCopy."}, Role: sub.Officer, Opacity: 1}
	if got := captionLabel(sub.Police, style, card); got != "警员：收到：明白。\nCopy." {
		t.Fatal(got)
	}
	draw := core.NewDrawing(nil)
	paintCaption(draw, core.Size{Width: 1600, Height: 900}, sub.Police, style, card, 0, dispatchFrame{})
	var fill core.Color
	var runs []string
	for _, op := range draw.Ops {
		switch op.Kind {
		case core.DrawFillColor:
			fill = op.Color
		case core.DrawFillText:
			want := tint(style.Color)
			if op.Text == "警员：" {
				want = dispatchLabels[sub.Officer].color
			}
			if fill != want {
				t.Fatalf("%q color %x, want %x", op.Text, fill, want)
			}
			runs = append(runs, op.Text)
		}
	}
	if strings.Join(runs, "|") != "警员：|收到：明白。|Copy." {
		t.Fatal(runs)
	}
	style.Language = "原文"
	if dispatchLabel("unknown", style) != (roleLabel{}) || dispatchLabel(sub.Officer, style).prefix != "Officer: " {
		t.Fatal("unexpected English role label")
	}
	style.ShowRole = false
	if got := captionLabel(sub.Police, style, card); got != card.Lines[1] {
		t.Fatal(got)
	}
}

func TestDispatchSettings(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless preferences test")
	}
	saved := `{"Styles":[{},{},{},{},{"Size":25}]}`
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) },
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}),
		nsgotest.Size(1020, 755), nsgotest.Storage(map[string]string{"studio": saved}))
	for _, channel := range []string{"双语歌词", "路人对白", "电台与播客", "播客"} {
		app.Press("role:button /^" + channel + "$/")
		if app.Exists("role:switch 显示角色") {
			t.Fatal("role switch outside police channel", channel)
		}
	}
	app.Press("role:button 警用电台")
	app.Find("label:/调度中心：附近有巡逻车吗/")
	app.Press("role:switch 显示角色")
	app.Find("label:/附近有巡逻车吗/")
	if app.Exists("label:/调度中心：/") {
		t.Fatal("role still visible")
	}
	app.Press("role:button 撤销")
	app.Find("label:/调度中心：附近有巡逻车吗/")
	app.Press("role:button 重做")
	app.Find("text:25 pt")
	app.Find("text:0 秒")
	app.Focus("role:adjustable 末句额外停留")
	app.Key("right")
	app.Find("text:1 秒")
	raw, _ := app.Storage().GetItem("studio")
	var config preferences
	config.Styles = sub.Defaults()
	if err := json.Unmarshal([]byte(raw), &config); err != nil || config.Styles[sub.Police].ShowRole || config.Styles[sub.Police].ExtraSeconds != 1 || config.Styles[sub.Radio].ExtraSeconds != 0 {
		t.Fatal("police settings not saved independently", err, config.Styles)
	}
	app.Press("role:button 恢复默认")
	app.Find("text:0 秒")
	app.Find("label:/调度中心：附近有巡逻车吗/")
}

func TestOverlayExcludeFromCapture(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless capture exclusion test")
	}
	var model *application
	app := nsgotest.StartApp(t, func(root *core.Scope) {
		root.SetMainView(func(cx *core.Scope) core.Node {
			model = newApplication(cx, false)
			return model.layout()
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, CanExcludeFromCapture: true}), nsgotest.Size(1220, 760))
	if model.config.GetUntracked().ExcludeFromCapture {
		t.Fatal("capture exclusion should default to off")
	}
	app.Press("role:button 设置")
	app.Press("role:switch 防插帧/录屏捕获")
	app.Press("role:button 关闭")
	raw, _ := app.Storage().GetItem("studio")
	var saved preferences
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || !saved.ExcludeFromCapture {
		t.Fatalf("did not persist ExcludeFromCapture: %v %+v", err, saved)
	}
	area := win.Area{Left: 100, Top: 80, Width: 1440, Height: 810}
	app.Post(func() { model.status.Set(live.Status{PID: 42, Area: area}) })
	app.Advance(100 * time.Millisecond)
	if len(app.Surfaces()) != 1 {
		t.Fatalf("opened HUD panel during silence with ExcludeFromCapture enabled: %d surfaces", len(app.Surfaces()))
	}
	playing := live.Status{PID: 42, Area: area}
	playing.Plays[sub.Radio] = sub.Play{Start: time.Now().Add(-time.Second), Track: &sub.Track{Duration: 30, Cues: []sub.Cue{{End: 30, Chinese: "测试字幕"}}}}
	app.Post(func() { model.status.Set(playing) })
	app.Advance(100 * time.Millisecond)
	panel := app.Surface("id:hud")
	if !panel.Config().ExcludeFromCapture {
		t.Fatal("HUD panel did not enable ExcludeFromCapture")
	}
	beforeSilence := len(panel.Window())
	app.Post(func() { model.status.Set(live.Status{PID: 42, Area: area}) })
	app.Advance(100 * time.Millisecond)
	hidden := false
	for _, req := range panel.Window()[beforeSilence:] {
		if req.Action == nsgotest.WindowHide {
			hidden = true
		}
	}
	if !hidden {
		t.Fatalf("HUD panel did not hide during silence with ExcludeFromCapture enabled: %+v", panel.Window()[beforeSilence:])
	}
	beforeToggle := len(panel.Window())
	app.Post(func() {
		cfg := model.config.GetUntracked()
		cfg.ExcludeFromCapture = false
		model.config.Set(cfg)
	})
	app.Advance(100 * time.Millisecond)
	toggledOff, shownAgain := false, false
	for _, req := range panel.Window()[beforeToggle:] {
		if req.Action == nsgotest.WindowSetExcludedFromCapture && !req.On {
			toggledOff = true
		}
		if req.Action == nsgotest.WindowShow {
			shownAgain = true
		}
	}
	if !toggledOff || !shownAgain {
		t.Fatalf("disabling ExcludeFromCapture did not update affinity and restore visibility: %+v", panel.Window()[beforeToggle:])
	}
	app.Post(func() {
		cfg := model.config.GetUntracked()
		cfg.ExcludeFromCapture = true
		model.config.Set(cfg)
	})
	app.Advance(50 * time.Millisecond)
	app.Press("role:button 游戏内编辑")
	app.Advance(50 * time.Millisecond)
	editorPanel := app.Surface("id:game-editor")
	if !editorPanel.Config().ExcludeFromCapture {
		t.Fatal("game editor panel did not enable ExcludeFromCapture")
	}
}

func TestVisualCardsAndOverlayDelay(t *testing.T) {
	start := time.Unix(500, 0)
	styles := sub.Defaults()
	track := &sub.Track{Duration: 20, Cues: []sub.Cue{{Start: 0, End: 10, Chinese: "保持静止"}}}
	first := (sub.Plays{sub.Radio: {Track: track, Start: start}}).View(start.Add(2*time.Second), styles)
	jittered := (sub.Plays{sub.Radio: {Track: track, Start: start.Add(5 * time.Millisecond)}}).View(start.Add(2*time.Second), styles)
	if first == jittered {
		t.Fatal("expected internal play timestamp to differ")
	}
	if !sameVisualCards(first, jittered) {
		t.Fatal("visual card equality treated play start jitter as a repaint")
	}
	plays := sub.Plays{sub.Radio: {Track: track, Start: start}}
	delay, ok := nextOverlayDelay(start.Add(2*time.Second), plays, sub.DispatchQueue{}, styles, dispatchFrame{})
	if !ok || delay < 7*time.Second {
		t.Fatalf("static caption scheduled aggressive wakeup: (%v, %v)", delay, ok)
	}
	fadeDelay, ok := nextOverlayDelay(start.Add(9950*time.Millisecond), plays, sub.DispatchQueue{}, styles, dispatchFrame{})
	if !ok || fadeDelay != time.Second/40 {
		t.Fatalf("fade-out did not schedule 40 Hz: (%v, %v)", fadeDelay, ok)
	}
	animDelay, ok := nextOverlayDelay(start.Add(2*time.Second), plays, sub.DispatchQueue{}, styles, dispatchFrame{remaining: 0.5})
	if !ok || animDelay != time.Second/60 {
		t.Fatalf("dispatch motion did not schedule 60 Hz: (%v, %v)", animDelay, ok)
	}
}

func TestRolePrefixUTF8Wrap(t *testing.T) {
	part, rest, remaining := splitRolePrefix("空中", "空中调度：")
	if part != "空中" || rest != "" || remaining != "调度：" || !utf8.ValidString(part) || !utf8.ValidString(remaining) {
		t.Fatalf("unexpected first wrap split: %q %q %q", part, rest, remaining)
	}
	part, rest, remaining = splitRolePrefix("调度：已到达", remaining)
	if part != "调度：" || rest != "已到达" || remaining != "" {
		t.Fatalf("unexpected second wrap split: %q %q %q", part, rest, remaining)
	}
	part, rest, remaining = splitRolePrefix("Officer:", "Officer: ")
	if part != "Officer:" || rest != "" || remaining != "" {
		t.Fatalf("unexpected trimmed space split: %q %q %q", part, rest, remaining)
	}
	block := captionBlock{
		lines: []captionLine{
			{text: "空中", font: core.Font{Size: 20}, step: 24},
			{text: "调度：目标在海岸线", font: core.Font{Size: 20}, step: 24},
		},
		role: dispatchLabels[sub.AirDispatch],
	}
	draw := core.NewDrawing(nil)
	block.paint(draw, 0, 0, 1, tint("#FFFFFF"))
	var runs []string
	for _, op := range draw.Ops {
		if op.Kind == core.DrawFillText {
			if !utf8.ValidString(op.Text) {
				t.Fatalf("invalid UTF-8 run: %q", op.Text)
			}
			runs = append(runs, op.Text)
		}
	}
	if strings.Join(runs, "|") != "空中|调度：|目标在海岸线" {
		t.Fatalf("unexpected wrapped runs: %v", runs)
	}
}
