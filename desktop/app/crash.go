package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

type crashInfo struct {
	id, summary, message string
}

var (
	crashField = regexp.MustCompile(`^[a-zA-Z0-9._+-]{1,48}$`)
	crashCause = regexp.MustCompile(`(?m)^(?:panic: (?:runtime error: )?|fatal error: |Exception )` +
		`(index out of range \[-?\d+\] with length \d+|slice bounds out of range|invalid memory address or nil pointer dereference|concurrent map (?:writes|read and map write|iteration and map write)|out of memory|stack overflow|0x[0-9a-fA-F]{8})`)
	crashFrame = regexp.MustCompile(`(?m)^(?:[a-zA-Z0-9._/@-]+\.)?(?:\(\*?\w+\)\.)?(\w+(?:\.\w+)*)\([^\n]*\r?\n\t[^\n]*?([a-zA-Z0-9_-]+\.go:\d+)`)
)

func diagnosticField(value string) string {
	if !crashField.MatchString(value) {
		return "未知"
	}
	return value
}

func crashSummary(report core.CrashReport, trace string) string {
	var nested struct{ Version, Platform, Kind string }
	if line, _, ok := strings.Cut(trace, "\n"); ok && json.Unmarshal([]byte(line), &nested) == nil && nested.Kind != "" && nested.Platform != "" {
		report.Version, report.Platform, report.Kind = nested.Version, nested.Platform, nested.Kind
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "ViceSub %s · %s/%s · %s\n%s", diagnosticField(report.Version),
		diagnosticField(report.Platform), runtime.GOARCH, diagnosticField(report.Kind), report.Time.Local().Format("2006-01-02 15:04:05 -0700"))
	if match := crashCause.FindStringSubmatch(trace); match != nil {
		fmt.Fprintf(&summary, "\n%s", match[1])
	}
	for _, frame := range crashFrame.FindAllStringSubmatch(trace, 10) {
		fmt.Fprintf(&summary, "\n%s  %s", frame[1], frame[2])
	}
	return summary.String()
}

func latestCrash(cx *core.Scope) crashInfo {
	reports, err := cx.CrashReports()
	if err != nil {
		return crashInfo{message: "无法读取闪退记录，请检查日志目录权限。"}
	}
	if len(reports) == 0 {
		return crashInfo{message: "未找到闪退记录。强制结束进程或断电时可能没有日志。"}
	}
	report := reports[len(reports)-1]
	info := crashInfo{id: report.Time.UTC().Format(time.RFC3339Nano), summary: crashSummary(report, "")}
	file, err := report.Open()
	if err == nil {
		defer file.Close()
		var trace []byte
		trace, err = io.ReadAll(io.LimitReader(file, 64<<10))
		if err == nil {
			info.summary = crashSummary(report, string(trace))
		}
	}
	if err != nil {
		info.message = "无法读取详细日志，仅显示基本信息。"
	}
	return info
}

func (app *application) loadCrash() {
	app.crash.Set(crashInfo{message: "正在检查闪退记录…"})
	go func() {
		info := latestCrash(app.cx)
		app.cx.Post(func() { app.crash.Set(info) })
	}()
}

func (app *application) unreadCrash() bool {
	id := app.crash.Get().id
	return id != "" && id != app.seenCrash.Get()
}

func (view view) feedback(cx *core.Scope) core.Node {
	status := core.NewSignal(cx, "")
	cx.Effect(func() {
		if view.unreadCrash() {
			id := view.crash.Get().id
			view.seenCrash.Set(id)
			if err := cx.Storage().SetItem("seenCrash", id); err != nil {
				status.Set("已读状态未保存，下次启动可能再次提醒。")
			}
		}
	})
	copyReport := view.primary("复制诊断摘要", func() {
		cx.SetClipboard(view.crash.GetUntracked().summary)
		status.Set("摘要已复制。反馈时请粘贴摘要，并说明闪退前的操作。")
	})
	copyReport.Disabled = func() bool { return view.crash.Get().summary == "" }
	logs := view.link("定位日志目录", nil, func() {
		cx.RevealFile(filepath.Join(cx.LogsDir(), "crashes"), func(err error) {
			if err != nil {
				status.Set("无法定位日志目录。可在资源管理器中打开 %LOCALAPPDATA%\\dev.nsgo.vicesub\\Logs")
			}
		})
	})
	feedback := view.action("前往 GitHub 反馈", nil, func() {
		const template = "### 闪退前的操作\n\n\n### 出现频率和复现步骤\n\n\n### 诊断摘要\n\n请在检查内容后粘贴摘要。如无记录，请填写 ViceSub 版本和 Windows 版本。\n"
		cx.OpenURL("https://github.com/KeJunMao/ViceSub/issues/new?body="+url.QueryEscape(template), func(opened bool) {
			if !opened {
				status.Set("无法打开浏览器，请前往 GitHub 的 KeJunMao/ViceSub 仓库提交 Issue。")
			}
		})
	})
	return stack(12, view.title("最近一次闪退", 16),
		when(func() bool { return view.crash.Get().message != "" }, func() core.Node {
			return dynamic(func() string { return view.crash.Get().message }, 13, view.muted)
		}),
		when(func() bool { return view.crash.Get().summary != "" }, func() core.Node {
			return view.card(dynamic(func() string { return view.crash.Get().summary }, 13, view.ink))
		}),
		text("日志仅保存在本机。请先检查摘要，再粘贴到公开反馈中。原始日志可能包含个人路径。", 13, view.muted),
		row(copyReport, feedback, gap(), logs),
		dynamic(status.Get, 13, view.accent))
}
