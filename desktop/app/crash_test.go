package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCrashFeedback(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("uses isolated test logs and clipboard")
	}
	var editor *application
	var path string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editor = newApplication(cx, false)
		path = filepath.Join(cx.LogsDir(), "crashes", "report-test.log")
		return editor.layout()
	}, nsgotest.Size(850, 620))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const report = `{"platform":"windows","version":"0.1.3","kind":"go"}
{"platform":"windows","version":"0.2.0","kind":"go"}
panic: runtime error: index out of range [18] with length 17 [recovered, repanicked]
github.com/nsgo-dev/nsgo/internal/platform/windows.systemCursor(0xdeadbeef)
	C:/Users/PrivateName/go/pointer.go:451 +0x10e
github.com/nsgo-dev/nsgo/internal/platform/windows.(*window).viewCursor(0xdeadbeef)
	C:\Users\PrivateName\go\pointer.go:375 +0x1e5
`
	if err := os.WriteFile(path, []byte(report), 0600); err != nil {
		t.Fatal(err)
	}
	app.Post(editor.loadCrash)
	app.WaitFor("role:button 查看闪退报告", 3*time.Second)
	app.Press("role:button 查看闪退报告")
	app.Press("role:button 复制诊断摘要")
	var copied string
	app.Post(func() { editor.cx.ReadClipboard(func(value string) { copied = value }) })
	app.Advance(time.Millisecond)
	for _, want := range []string{"ViceSub 0.2.0", "index out of range [18] with length 17", "systemCursor  pointer.go:451", "viewCursor  pointer.go:375"} {
		if !strings.Contains(copied, want) {
			t.Fatalf("missing %q in %q", want, copied)
		}
	}
	if strings.Contains(copied, "PrivateName") || strings.Contains(copied, "deadbeef") {
		t.Fatal("clipboard contains private paths or arguments")
	}
	app.Press("role:button 关闭")
	app.WaitForGone("role:button 查看闪退报告", time.Second)
	if seen, _ := app.Storage().GetItem("seenCrash"); seen == "" {
		t.Fatal("missing persisted read marker")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != report {
		t.Fatal("original log changed", err)
	}
	app.Press("role:button 设置")
	app.Press("role:button 闪退与反馈")
	app.Find("role:button 复制诊断摘要")
}

func TestFeedbackWithoutCrash(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editor := newApplication(cx, false)
		editor.loadCrash()
		return editor.layout()
	}, nsgotest.Size(850, 620))
	app.Press("role:button 设置")
	app.Press("role:button 闪退与反馈")
	app.WaitFor("text:/未找到闪退记录/", 3*time.Second)
	app.Find("role:button 前往 GitHub 反馈")
	if app.Exists("role:button 查看闪退报告") {
		t.Fatal("unexpected crash notification")
	}
}
