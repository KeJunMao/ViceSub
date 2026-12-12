package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"vicesub/internal/update"
)

func TestAppUpdatePresentation(t *testing.T) {
	var editor *application
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editor = newApplication(cx, false)
		editor.initUpdates(core.AppInfo{Version: "0.2.9"})
		editor.updates.state.Set(updatePreferences{Automatic: true, Available: update.Release{
			Version: "0.2.10", Bytes: 20 << 20,
			Notes: "• 新增闪退提醒、诊断摘要和反馈入口\n• 优化游戏重连，减少字幕显示延迟\n• 修复窗口缩放时字幕位置偏移的问题",
		}})
		return editor.layout()
	}, nsgotest.Size(850, 620), nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterSelf, NativePreferences: true}))
	app.Press("role:button 设置")
	capture(app, "settings-update")
	app.Press("role:button 查看更新")
	app.Find("text:/20.0 MiB/")
	capture(app, "update-details")
	app.Key("end")
	app.Advance(100 * time.Millisecond)
	if offset := app.Find("id:release-notes").Offset.Y; offset > 1 {
		t.Fatalf("short release notes scroll by %.2f points", offset)
	}
	app.Press("role:button 关闭")
	app.Press("role:switch 深色模式")
	app.Post(func() {
		state := editor.updates.state.GetUntracked()
		state.Available.Notes = strings.Repeat(state.Available.Notes+"\n", 8)
		editor.updates.state.Set(state)
	})
	app.Advance(time.Millisecond)
	capture(app, "settings-light")
	app.Press("role:button 查看更新")
	capture(app, "update-long")
	button := app.Find("role:button 立即更新").Bounds()
	if button.Origin.Y+button.Size.Height > 620 {
		t.Fatalf("action outside the window: %+v", button)
	}
	app.Scroll("id:release-notes", 210)
	app.Key("home")
	app.Advance(100 * time.Millisecond)
	app.Key("pagedown")
	app.WaitUntil(time.Second, func() bool { return app.Find("id:release-notes").Offset.Y > 0 })
	if current := app.Find("role:button 立即更新").Bounds(); current != button {
		t.Fatalf("action moved while scrolling: %+v -> %+v", button, current)
	}
	app.Key("escape")
	app.WaitFor("role:button 查看更新", time.Second)
	app.Key("escape")
	app.WaitForGone("text:应用更新", time.Second)
}

func TestUnsupportedUpdateSpacing(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return screen(cx, false)
	}, nsgotest.Size(850, 620), nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterUnavailable}))
	app.Press("role:button 设置")
	for _, name := range []string{"unsupported-dark", "unsupported-light"} {
		capture(app, name)
		card := app.Find("id:update-unavailable").Bounds()
		heading := app.Find("text:应用更新").Bounds()
		version := app.Find("text:/此版本不支持应用内更新/").Bounds()
		resource := app.Find("text:字幕资源").Bounds()
		status := app.Find("text:检查中").Bounds()
		top := heading.Origin.Y - card.Origin.Y
		bottom := card.Origin.Y + card.Size.Height - version.Origin.Y - version.Size.Height
		if math.Abs(float64(top-bottom)) > 1 {
			t.Fatalf("asymmetric update padding: top %.2f bottom %.2f", top, bottom)
		}
		if heading.Origin.X != resource.Origin.X || version.Origin.X != status.Origin.X ||
			math.Abs(float64((version.Origin.Y-heading.Origin.Y)-(status.Origin.Y-resource.Origin.Y))) > 1 {
			t.Fatalf("misaligned update details: %+v %+v, resource: %+v %+v", heading, version, resource, status)
		}
		if app.Exists("role:switch 自动检查更新") || app.Exists("role:button 检查更新") {
			t.Fatal("unsupported build offered update controls")
		}
		app.Press("role:switch 深色模式")
	}
}

func TestAppUpdateSlowResponse(t *testing.T) {
	var editor *application
	respond := make(chan struct{})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editor = newApplication(cx, false)
		editor.initUpdates(core.AppInfo{Version: "0.2.9"})
		editor.updates.latest = func(ctx context.Context) (update.Release, error) {
			select {
			case <-ctx.Done():
				return update.Release{}, ctx.Err()
			case <-respond:
				return update.Release{Version: "0.2.10", Bytes: 20 << 20}, nil
			}
		}
		return editor.layout()
	}, nsgotest.Size(1220, 760), nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterSelf, NativePreferences: true}))
	app.Press("role:button 设置")
	app.Press("role:switch 自动检查更新")
	app.Press("role:button 检查更新")
	if !app.Find("role:button 正在检查…").Props.Disabled {
		t.Fatal("check button enabled during request")
	}
	capture(app, "checking-update")
	app.Press("role:button 关闭")
	app.Press("role:button 设置")
	close(respond)
	app.WaitFor("role:button 查看更新", time.Second)
	app.Press("role:button 查看更新")
	app.Find("text:此版本未提供更新说明。")
	app.Find("role:button 稍后再说")
	app.Post(func() { editor.task.Set(installResources) })
	app.WaitFor("text:/字幕资源正在安装/", time.Second)
	if !app.Find("role:button 立即更新").Props.Disabled {
		t.Fatal("install enabled during resource installation")
	}
	capture(app, "update-blocked")
	app.Press("role:button 稍后再说")
	app.Find("role:button 查看更新")
}

func updateScreen(t *testing.T, storage map[string]string, latest func(context.Context) (update.Release, error), options ...nsgotest.Option) (*nsgotest.App, *application) {
	t.Helper()
	if nsgotest.Target() != "" {
		t.Skip("uses a simulated Windows updater")
	}
	var editor *application
	options = append(options, nsgotest.Size(850, 620), nsgotest.Storage(storage),
		nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterSelf, NativePreferences: true}))
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editor = newApplication(cx, false)
		editor.initUpdates(core.AppInfo{Version: "0.2.9"})
		editor.updates.latest = latest
		return editor.layout()
	}, options...)
	app.Update = func(background bool) core.UpdateCheck { return core.UpdateCheck{Shown: true} }
	return app, editor
}

func TestAppUpdateFlow(t *testing.T) {
	var calls atomic.Int32
	app, editor := updateScreen(t, map[string]string{"studio": `{"Onboarded":true,"Process":"game.exe"}`},
		func(context.Context) (update.Release, error) {
			calls.Add(1)
			return update.Release{Version: "0.2.10", Bytes: 12 << 20, Notes: "修复了字幕显示问题"}, nil
		})
	app.Advance(8 * time.Second)
	if calls.Load() != 0 {
		t.Fatal("did not delay startup check")
	}
	app.Advance(3 * time.Second)
	app.WaitFor("id:update-dot", time.Second)
	if len(app.UpdateChecks) != 0 || app.Exists("text:发现新版本") {
		t.Fatal("automatic check opened a prompt")
	}
	app.Press("role:button 设置")
	app.Find("text:/0.2.9.*0.2.10/")
	app.Press("role:button 查看更新")
	app.Find("text:修复了字幕显示问题")
	app.Find("text:/12.0 MiB/")
	app.Press("role:button 跳过此版本")
	app.Find("text:/已跳过 0.2.10/")
	app.WaitForGone("id:update-dot", time.Second)
	app.Advance(24*time.Hour + time.Second)
	app.WaitUntil(time.Second, func() bool { return calls.Load() == 2 && !editor.updates.checking.GetUntracked() })
	if app.Exists("role:button 查看更新") {
		t.Fatal("automatically offered skipped release")
	}
	app.Press("role:button 检查更新")
	app.WaitFor("text:ViceSub 0.2.10", time.Second)
	app.Post(func() { editor.task.Set(installResources) })
	app.WaitFor("text:/字幕资源正在安装/", time.Second)
	app.RequestQuit(false)
	if app.Quits != 0 || len(app.UpdateChecks) != 0 {
		t.Fatal("allowed quit or update while installing resources")
	}
	app.Post(func() { editor.task.Set(idle) })
	app.WaitForGone("text:/字幕资源正在安装/", time.Second)
	app.Press("role:button 立即更新")
	if len(app.UpdateChecks) != 1 || app.UpdateChecks[0] {
		t.Fatal("missing native update handoff", app.UpdateChecks)
	}
	app.Press("role:button 稍后提醒")
	app.Find("text:/24 小时后再次检查/")
	app.Advance(23 * time.Hour)
	if app.Exists("id:update-dot") || calls.Load() != 3 {
		t.Fatal("reminder returned too early")
	}
	app.Advance(time.Hour + time.Second)
	app.WaitFor("role:button 查看更新", time.Second)
	if editor.config.GetUntracked().Process != "game.exe" {
		t.Fatal("update changed game settings")
	}
}

func TestAppUpdateSettings(t *testing.T) {
	var calls atomic.Int32
	app, editor := updateScreen(t, nil, func(context.Context) (update.Release, error) {
		if calls.Add(1) <= 2 {
			return update.Release{}, errors.New("offline")
		}
		return update.Release{Version: "0.2.9"}, nil
	})
	app.Advance(time.Minute)
	if calls.Load() != 0 {
		t.Fatal("checked before onboarding")
	}
	app.Post(editor.finishSetup)
	app.Advance(12 * time.Second)
	app.WaitUntil(time.Second, func() bool { return calls.Load() == 1 && !editor.updates.checking.GetUntracked() })
	app.Press("role:button 设置")
	if app.Exists("text:/检查失败/") {
		t.Fatal("background failure visible")
	}
	app.Press("role:switch 自动检查更新")
	app.Advance(25 * time.Hour)
	if calls.Load() != 1 {
		t.Fatal("checked with automatic updates disabled")
	}
	app.Press("role:button 检查更新")
	app.WaitFor("text:/检查失败/", time.Second)
	app.Press("role:button 重试")
	app.WaitFor("text:/已是最新版本/", time.Second)
	raw, _ := app.Storage().GetItem("updates")
	var state updatePreferences
	if err := json.Unmarshal([]byte(raw), &state); err != nil || state.Automatic || state.Checked.IsZero() {
		t.Fatal("update preference not persisted", raw, err)
	}
}

func TestAppUpdateRestart(t *testing.T) {
	var calls atomic.Int32
	storage := map[string]string{
		"studio":  `{"Onboarded":true}`,
		"updates": `{"Automatic":true,"Skipped":"0.2.10","Available":{"Version":"0.2.10"}}`,
	}
	app, editor := updateScreen(t, storage, func(context.Context) (update.Release, error) {
		calls.Add(1)
		return update.Release{Version: "0.2.11"}, nil
	})
	if app.Exists("id:update-dot") {
		t.Fatal("restored skipped release")
	}
	app.Advance(12 * time.Second)
	app.WaitFor("id:update-dot", time.Second)
	raw, _ := app.Storage().GetItem("updates")
	storage["updates"] = raw
	for _, offset := range []time.Duration{-time.Minute, time.Hour} {
		clock := core.NewManualClock(app.Clock.Now().Add(offset))
		restarted, _ := updateScreen(t, storage, editor.updates.latest, nsgotest.Clock(clock))
		restarted.Find("id:update-dot")
		restarted.Advance(time.Hour)
		if calls.Load() != 1 {
			t.Fatal("repeated automatic check after restart", offset)
		}
	}
}

func TestAppUpdateQuitWaitsForRecognition(t *testing.T) {
	app, editor := updateScreen(t, nil, update.Latest)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	app.Post(func() {
		editor.stop, editor.stopped = cancel, stopped
		editor.editSlider(func(config *preferences) { config.Process = "first.exe" })
		editor.editSlider(func(config *preferences) { config.Process = "second.exe" })
	})
	app.Advance(time.Millisecond)
	app.RequestQuit(false)
	if ctx.Err() == nil || app.Quits != 0 {
		t.Fatal("did not stop recognition before quitting")
	}
	raw, _ := app.Storage().GetItem("studio")
	var saved preferences
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.Process != "second.exe" {
		t.Fatal("pending settings not flushed", err)
	}
	close(stopped)
	app.WaitUntil(time.Second, func() bool { return app.Quits == 1 })
}
