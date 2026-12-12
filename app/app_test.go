package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"vicesub/internal/live"
	"vicesub/internal/setup"
	"vicesub/internal/sub"
	"vicesub/internal/win"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(main *testing.M) { nsgotest.Main(main) }

func TestLayoutUpgrade(t *testing.T) {
	config := preferences{Styles: sub.Defaults()}
	lyrics := &config.Styles[sub.Music]
	lyrics.Left, lyrics.Top, lyrics.Color, lyrics.Offset = 50, 70, "#73F2D0", 175
	config.Styles[sub.Police].Left, config.Styles[sub.Police].Color = 22, "#9BBEFF"
	config.upgradeLayout()
	if lyrics.Left != 82 || lyrics.Top != 50 || lyrics.Color != "#FFFFFF" || lyrics.Offset != 175 ||
		config.Styles[sub.Police].Left != 22 || config.Styles[sub.Police].Color != "#9BBEFF" {
		t.Fatal(config.Styles)
	}
	left, span, align := captionPosition(sub.Music, *lyrics, 1920)
	if align != core.TextAlignRight || left-span < 1920*.65 || left > 1920*.98 {
		t.Fatal(left, span, align)
	}
	lyrics.Left, lyrics.Top = 50, 70
	config.upgradeLayout()
	if lyrics.Left != 50 || lyrics.Top != 70 {
		t.Fatal("overwrote custom position")
	}
}

func TestOfflineLaunch(t *testing.T) {
	dir := os.Getenv("VICESUB_TEST_DB")
	if dir == "" {
		t.Skip("set VICESUB_TEST_DB to a local database")
	}
	config := preferences{Directory: dir, Process: "vicesub-fixture.exe", Styles: sub.Defaults()}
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
	}, nsgotest.Size(1020, 755), nsgotest.Storage(map[string]string{"preferences": string(raw)}))
	app.WaitFor("text:等待 vicesub-fixture.exe 启动", 12*time.Second)
	app.Find("text:4 / 4 资源就绪")
	if queries.Load() != 0 {
		t.Fatal("offline startup queried releases")
	}
	if os.Getenv("VICESUB_SHOTS") != "" && nsgotest.Target() != "" {
		app.Press("role:button 字幕样式")
		app.Press("role:button 双语歌词")
		app.Screenshot("lyrics")
	}
	app.Press("role:button 资源管理")
	app.Press("role:button 检查更新")
	app.WaitFor("text:最新发布 · 2099.1.1", 5*time.Second)
	app.Find("role:button 安装更新")
	app.Find("text:4 / 4 资源就绪")
	if os.Getenv("VICESUB_SHOTS") != "" && nsgotest.Target() != "" {
		app.Screenshot("update")
	}
	app.Press("role:button 暂不更新")
	app.WaitFor("text:资源就绪，可离线使用", 5*time.Second)
	app.Press("role:button 返回控制台")
	app.Press("role:button 暂停识别")
	app.WaitFor("text:已暂停采集", 2*time.Second)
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
	app.Press("role:button 资源管理")
	app.Press("role:button 检查更新")
	app.WaitFor("text:查询更新失败", 5*time.Second)
	app.Find("role:button 导入 ZIP")
	app.Press("role:button 检查更新")
	app.WaitFor("text:最新发布 · 2099.1.2", 5*time.Second)
	app.Find("role:button 一键安装")
	app.Find("text:预计需要")
}

func TestOverlay(t *testing.T) {
	var state *core.Signal[live.Status]
	app := nsgotest.StartApp(t, func(root *core.Scope) {
		root.SetMainView(func(cx *core.Scope) core.Node {
			state = core.NewSignal(cx, live.Status{})
			model := application{cx: cx, config: core.NewSignal(cx, preferences{Styles: sub.Defaults()}), status: state, paused: core.NewSignal(cx, false)}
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
		var dispatch sub.DispatchLog
		for index, line := range []string{"附近有巡逻车吗？", "调度中心，收到。", "我们正在前往市中心的路上。"} {
			report := voice(line)
			arrival := time.Now().Add(time.Duration((index-2)*8-1) * time.Second)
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
	panel.Find("label:/附近有巡逻车吗/")
	panel.Find("label:/调度中心，收到/")
	panel.Find("label:/我们正在前往市中心/")
	if !panel.Config().NoActivate || !panel.Config().Transparent || panel.Config().PointerEvents != core.WindowPointerNone {
		t.Fatal(panel.Config())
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

func TestInterface(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) }, nsgotest.Size(1020, 755))
	capture := func(name string) {
		if os.Getenv("VICESUB_SHOTS") != "" {
			app.Screenshot(name)
		}
	}
	capture("dashboard")
	app.Press("role:button 暂停识别")
	app.Find("text:已暂停采集")
	app.Press("role:button 继续识别")
	app.Press("id:channel-2")
	app.Press("role:button 字幕样式")
	app.Press("role:button 双语歌词")
	app.Press("role:button 原文")
	app.Find("label:Follow the lights home")
	app.Press("role:button 恢复当前默认")
	capture("styles")
	app.Press("role:button 警用电台")
	app.Press("role:button /^双语$/")
	app.Find("label:/Dispatch, copy that/")
	app.Find("text:10 秒")
	capture("dispatch")
	app.Press("role:button 资源管理")
	app.Press("role:button 自定义镜像")
	app.Type("id:custom", "https://example.test/db")
	capture("setup")
	app.Press("role:button 游戏进程")
	app.Type("id:process", "test-player")
	app.Press("role:button 使用此名称")
	app.Press("role:button 游戏进程")
	app.Find("text:自动连接  ·  test-player.exe")
}

func TestDispatchSettings(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless preferences test")
	}
	saved := `{"LayoutVersion":1,"Styles":[{},{},{},{},{"Size":25}]}`
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen(cx, false) },
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop}),
		nsgotest.Size(1020, 755), nsgotest.Storage(map[string]string{"preferences": saved}))
	app.Press("role:button 字幕样式")
	app.Press("role:button 警用电台")
	app.Find("text:25 pt")
	app.Find("text:10 秒")
	app.Focus("role:adjustable 额外停留")
	app.Key("right")
	app.Find("text:11 秒")
	raw, _ := app.Storage().GetItem("preferences")
	var config preferences
	if err := json.Unmarshal([]byte(raw), &config); err != nil || config.Styles[sub.Police].ExtraSeconds != 11 || config.Styles[sub.Radio].ExtraSeconds != 0 {
		t.Fatal("police retention setting not saved independently", err, config.Styles)
	}
	app.Press("role:button 恢复当前默认")
	app.Find("text:10 秒")
}
