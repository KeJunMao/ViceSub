package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"vicesub/internal/update"
)

type updatePreferences struct {
	Automatic bool
	Checked   time.Time
	Skipped   string
	Available update.Release
}

const checkFailed = "检查失败，请稍后重试"

type appUpdates struct {
	version  string
	state    *core.Signal[updatePreferences]
	checking *core.Signal[bool]
	message  *core.Signal[string]
	latest   func(context.Context) (update.Release, error)
	cancel   context.CancelFunc
}

func (app *application) initUpdates(info core.AppInfo) {
	cx := app.cx
	prefs := updatePreferences{Automatic: true}
	if raw, ok := cx.Storage().GetItem("updates"); ok {
		if json.Unmarshal([]byte(raw), &prefs) != nil {
			prefs = updatePreferences{Automatic: true}
		}
	}
	if !prefs.Available.NewerThan(info.Version) || prefs.Available.Version == prefs.Skipped {
		prefs.Available = update.Release{}
	}
	updates := &appUpdates{
		version: info.Version, state: core.NewSignal(cx, prefs), checking: core.NewSignal(cx, false),
		message: core.NewSignal(cx, ""), latest: update.Latest,
	}
	app.updates = updates
	if info.Development || info.Version == "" || updater.CapabilityOf(cx).Managed != updater.ManagedSelf {
		updates.latest = nil
		return
	}
	if updater.Status(cx).AutomaticChecks {
		updater.SetAutomaticChecks(cx, false)
	}
	cx.Cleanup(func() {
		if updates.cancel != nil {
			updates.cancel()
		}
	})
	ready := core.NewMemo(cx, func() bool {
		return app.config.Get().Onboarded && app.page.Get() < welcome && app.page.Get() != updateDetails
	})
	cx.Effect(func() {
		state := updates.state.Get()
		if !state.Automatic || !ready.Get() || updates.checking.Get() {
			return
		}
		age := max(0, cx.Now().Sub(state.Checked))
		delay := max(10*time.Second, 24*time.Hour-age)
		cx.AfterFunc(delay, func() { app.checkUpdate(nil) })
	})
	cx.OnQuitRequest(app.prepareQuit)
}

func (app *application) saveUpdates(state updatePreferences) {
	app.updates.state.Set(state)
	data, err := json.Marshal(state)
	if err == nil {
		err = app.cx.Storage().SetItem("updates", string(data))
	}
	if err != nil {
		app.updates.message.Set("未能保存更新设置")
	}
}

func (app *application) checkUpdate(origin *core.Scope) {
	updates := app.updates
	if updates.latest == nil || updates.checking.GetUntracked() {
		return
	}
	updates.checking.Set(true)
	updates.message.Set("")
	ctx, cancel := context.WithCancel(context.Background())
	updates.cancel = cancel
	latest := updates.latest
	go func() {
		defer cancel()
		release, err := latest(ctx)
		app.cx.Post(func() {
			updates.cancel = nil
			state := updates.state.GetUntracked()
			state.Checked = app.cx.Now()
			switch {
			case err != nil:
				if origin != nil {
					updates.message.Set(checkFailed)
				}
			case !release.NewerThan(updates.version):
				state.Available = update.Release{}
				updates.message.Set("已是最新版本")
			case origin != nil || state.Skipped != release.Version:
				state.Available = release
				if origin != nil && !origin.Disposed() && app.page.GetUntracked() == options {
					app.page.Set(updateDetails)
				}
			default:
				state.Available = update.Release{}
			}
			app.saveUpdates(state)
			updates.checking.Set(false)
		})
	}()
}

func (app *application) dismissUpdate(skip bool) {
	state := app.updates.state.GetUntracked()
	if skip {
		state.Skipped = state.Available.Version
		app.updates.message.Set("已跳过 " + state.Skipped)
	} else {
		state.Checked = app.cx.Now()
		state.Skipped = ""
		app.updates.message.Set("24 小时后再次检查")
	}
	state.Available = update.Release{}
	app.saveUpdates(state)
	app.page.Set(options)
}

func (app *application) prepareQuit(request *core.QuitRequest) {
	if request.Forced() {
		return
	}
	if app.task.GetUntracked() == installResources {
		request.Cancel()
		app.notice.Set("请等待字幕资源安装完成或先取消安装")
		return
	}
	if app.savePending || app.saveError.GetUntracked() != "" {
		app.save()
		if app.saveError.GetUntracked() != "" {
			request.Cancel()
			return
		}
	}
	if app.stop != nil {
		app.stop()
		stopped, answer := app.stopped, request.Defer()
		go func() {
			<-stopped
			answer(true)
		}()
	}
}

func (app *application) hasUpdate() bool {
	state := app.updates.state.Get()
	return app.updates.latest != nil && state.Available.Version != "" && state.Available.Version != state.Skipped
}

func (view view) updateCard(cx *core.Scope) core.Node {
	updates := view.updates
	version := "ViceSub " + updates.version
	if updates.version == "" {
		version = "ViceSub 开发版"
	}
	status := func() string {
		switch {
		case updates.message.Get() != "":
			return version + "  ·  " + updates.message.Get()
		case updates.latest == nil:
			return version + "  ·  此版本不支持应用内更新"
		case view.hasUpdate():
			return version + "  →  " + updates.state.Get().Available.Version
		}
		return version
	}
	symbol := lucide.CircleArrowDown()
	if updates.latest == nil {
		card := view.settingGroup(view.settingRow(symbol, "应用更新", status, nil), nil)
		card.TestID = "update-unavailable"
		return card
	}
	label := func() string {
		switch {
		case updates.checking.Get():
			return "正在检查…"
		case view.hasUpdate():
			return "查看更新"
		case updates.message.Get() == checkFailed:
			return "重试"
		}
		return "检查更新"
	}
	caption := strong("", 13, view.accent)
	caption.ContentFunc = label
	action := view.button("", func() {
		if view.hasUpdate() {
			view.page.Set(updateDetails)
		} else {
			view.checkUpdate(cx)
		}
	}, when(updates.checking.Get, func() core.Node {
		return ui.Spinner{Variant: ui.SpinnerSpokes, Size: 15, Label: "正在检查更新"}
	}), caption)
	action.LabelFunc, action.Disabled, action.Busy = label, updates.checking.Get, updates.checking.Get
	action.Style.Background, action.Style.Padding = view.active, core.Symmetric(9, 14)
	action.Style.MinWidth = core.Pt(90)
	action.Style.Hover = &core.Style{Background: view.fill.Faded(.18)}
	action.Style.Disabled = &core.Style{Background: view.inset}
	refresh := when(func() bool { return view.hasUpdate() && !updates.checking.Get() }, func() core.Node {
		check := view.tool("检查更新", lucide.RefreshCw(), func() { view.checkUpdate(cx) })
		check.Children = []core.Node{icon(lucide.RefreshCw(), 15, view.muted)}
		return check
	})
	controls := row(refresh, action)
	controls.Style.Gap = 6
	return view.settingGroup(view.settingRow(symbol, "应用更新", status, controls),
		view.settingRow(lucide.ClockArrowUp(), "自动检查更新", nil,
			ui.Switch{Label: "自动检查更新", Checked: func() bool { return updates.state.Get().Automatic },
				OnChange: func(on bool) {
					state := updates.state.GetUntracked()
					state.Automatic = on
					updates.message.Set("")
					view.saveUpdates(state)
				}}))
}

func (view view) updateHeader(closeButton base.Button) core.View {
	release := view.updates.state.GetUntracked().Available
	closeButton.Hint = "返回设置"
	return row(mark(52), flexible(view.title("ViceSub "+release.Version, 21),
		text("当前版本 "+view.updates.version+"  ·  "+size(release.Bytes), 13, view.muted)), closeButton)
}

func (view view) releaseNotes(cx *core.Scope, notes string) core.Node {
	lines := strings.SplitN(strings.TrimSpace(notes), "\n", 64)
	var entries []core.Node
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		entry := text(strings.TrimPrefix(line, "• "), 14, view.ink)
		entry.Style.LineHeightMultiple = 1.55
		if strings.HasPrefix(line, "• ") {
			dot := box(core.Style{Width: core.Pt(5), Height: core.Pt(5), CornerRadius: 3,
				Background: view.accent, Margin: core.Edges{Top: 9}})
			entries = append(entries, box(core.Style{Direction: core.Row, Gap: 10}, dot, flexible(entry)))
		} else {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		entries = append(entries, text("此版本未提供更新说明。", 14, view.muted))
	}
	bar := ui.ScrollbarTheme(cx)
	bar.Mode = base.ScrollbarAlways
	bar.Vertical.Style.Top, bar.Vertical.Style.Bottom = core.Pt(9), core.Pt(9)
	scroll := &core.Ref{}
	cx.OnKey("pagedown", func() { scroll.ScrollBy(core.Point{Y: 200}) })
	cx.OnKey("pageup", func() { scroll.ScrollBy(core.Point{Y: -200}) })
	cx.OnKey("home", func() { scroll.ScrollTo(core.Point{}, false) })
	cx.OnKey("end", func() { scroll.ScrollToEnd(false) })
	return box(core.Style{FlexShrink: core.Shrink(1), MaxHeight: core.Pt(238), Background: view.panel,
		CornerRadius: 14, BorderWidth: 1, BorderColor: view.line, Overflow: core.Hidden},
		core.Scroll{TestID: "release-notes", Label: "更新内容", Ref: scroll, Bar: bar,
			Children: []core.Node{box(core.Style{Gap: 10, Padding: core.All(16)}, entries...)}})
}

func (view view) updateInfo(cx *core.Scope) core.Node {
	release := view.updates.state.GetUntracked().Available
	installing := func() bool { return view.task.Get() == installResources }
	failure := core.NewSignal(cx, "")
	install := view.primary("立即更新", func() {
		if view.task.GetUntracked() == installResources {
			return
		}
		if updater.CapabilityOf(cx).Managed != updater.ManagedSelf {
			failure.Set("更新组件不可用，请从设置中的 GitHub 下载。")
			return
		}
		view.save()
		if view.saveError.GetUntracked() != "" {
			failure.Set("设置保存失败，请重试。")
			return
		}
		failure.Set("")
		updater.Check(view.cx)
	})
	install.Disabled = installing
	install.Style.Gradients = nil
	install.Style.Background = core.RGB(0xcb2058)
	skip := view.button("跳过此版本", func() { view.dismissUpdate(true) }, strong("跳过此版本", 13, view.muted))
	skip.Style.Background, skip.Style.Padding = 0, core.Symmetric(10, 6)
	skip.Style.Hover = &core.Style{Background: view.inset}
	skip.Hint = "不再自动提醒此版本，仍可手动检查"
	later := view.action("稍后再说", nil, view.goTo(options))
	if view.updates.state.GetUntracked().Automatic {
		later = view.action("稍后提醒", nil, func() { view.dismissUpdate(false) })
		later.Hint = "24 小时后再次检查"
	}
	notice := dynamic(func() string {
		if installing() {
			return "字幕资源正在安装，完成后即可更新应用。"
		}
		if failure.Get() != "" {
			return failure.Get()
		}
		return "在下一步确认下载并重启。字幕资源和个人设置会保留。"
	}, 13, view.muted)
	notice.Role = core.RoleStatus
	notice.StyleFunc = func() core.Style {
		if installing() || failure.Get() != "" {
			return core.Style{Color: view.warning}
		}
		return core.Style{}
	}
	return box(core.Style{Gap: 14, FlexShrink: core.Shrink(1)},
		view.title("更新内容", 15), view.releaseNotes(cx, release.Notes), notice,
		row(skip, gap(), later, install))
}

func (view view) openReleases() {
	view.cx.OpenURL(update.Repository+"/releases/latest", func(opened bool) {
		if !opened {
			view.updates.message.Set("无法打开浏览器，请访问 GitHub 的 KeJunMao/ViceSub 仓库")
		}
	})
}

func (view view) openNative() {
	view.cx.OpenURL(update.Repository+"/tree/main/native", func(opened bool) {
		if !opened {
			view.updates.message.Set("无法打开浏览器，请访问 GitHub 的 KeJunMao/ViceSub 原生版目录")
			view.page.Set(options)
		} else {
			view.nativeIntro.Set(false)
		}
	})
}
