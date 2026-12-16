package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"vicesub/internal/live"
	"vicesub/internal/sub"
)

func TestRecapPanel(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless session test")
	}
	var model *application
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model = newApplication(cx, false)
		return model.layout()
	}, nsgotest.Size(850, 620))
	app.Press("role:button 试播")
	app.Advance(2 * time.Second)
	app.Press("role:button 停止")
	app.Press("role:button 概要")
	app.Find("text:识别到的字幕会显示在这里")
	var status live.Status
	app.Post(func() {
		now := time.Now()
		start := now.Add(-time.Second)
		status.PID = 101
		status.Plays[sub.Radio] = sub.Play{Track: &sub.Track{ID: 9, Title: "Wave FM", Cues: []sub.Cue{{End: 120, Chinese: "晚间新闻"}}}, Start: start}
		report := sub.Play{Track: &sub.Track{ID: 12, Role: sub.DispatchCenter, Cues: []sub.Cue{{End: 120, Chinese: "请各单位回应", Source: "All units respond"}}}, Start: start}
		status.Dispatch.Update(report, now, sub.Defaults()[sub.Police])
		model.receive(status)
	})
	app.Advance(100 * time.Millisecond)
	app.Find("text:本次游戏 · 2 条")
	app.Find("text:调度中心：请各单位回应")
	app.Find("text:晚间新闻")
	app.Press("role:button 筛选警用电台")
	app.Find("text:本页 1 条")
	if app.Exists("text:晚间新闻") {
		t.Fatal("channel filter retained a different channel")
	}
	app.Press("role:button 筛选路人对白")
	app.Find("text:这个频道还没有字幕")
	app.Press("role:button 筛选全部")
	app.Type("id:recap-search", "wave")
	app.Find("text:晚间新闻")
	app.Find("text:本页 1 条")
	app.Clear("id:recap-search")
	app.Type("id:recap-search", "调度中心")
	app.Find("text:调度中心：请各单位回应")
	app.Type("id:recap-search", "xyz")
	app.Find("text:没有匹配的字幕")
	app.Clear("id:recap-search")
	app.Press("role:button 关闭")
	app.Press("role:button 暂停识别")
	app.Post(func() { model.receive(live.Status{PID: 101}) })
	app.Press("role:button 概要")
	app.Find("text:本次游戏 · 2 条")
	app.Post(func() {
		config := model.config.GetUntracked()
		config.Styles[sub.Police].ShowRole = false
		config.Styles[sub.Police].Language = "原文"
		model.config.Set(config)
	})
	app.Advance(50 * time.Millisecond)
	app.Find("text:All units respond")
	if app.Exists("text:/调度中心：|Dispatch:/") {
		t.Fatal("hidden role remained in the recap")
	}
	app.Post(func() { model.receive(live.Status{PID: 102}) })
	app.Advance(50 * time.Millisecond)
	app.Find("text:本次游戏 · 0 条")
	app.Find("text:识别到的字幕会显示在这里")
	app.Post(func() {
		model.paused.Set(false)
		status.PID = 102
		model.receive(status)
	})
	app.Advance(50 * time.Millisecond)
	app.Find("text:本次游戏 · 2 条")
	app.Post(func() { model.receive(live.Status{}) })
	app.Advance(50 * time.Millisecond)
	app.Find("text:本次游戏 · 0 条")
	if raw, _ := app.Storage().GetItem("studio"); strings.Contains(raw, "晚间新闻") || strings.Contains(raw, "请各单位回应") {
		t.Fatal("session text was persisted")
	}
}

func TestRecapLongSession(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless session test")
	}
	var model *application
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model = newApplication(cx, false)
		return model.layout()
	}, nsgotest.Size(1020, 755))
	app.Post(func() {
		model.receive(live.Status{PID: 123})
		for index := range 2000 {
			model.recap.Append(sub.Entry{Kind: sub.NPC, Time: time.Unix(int64(index), 0),
				Cue: sub.Cue{Chinese: fmt.Sprintf("对白第%04d句", index)}})
		}
		model.recapSize.Set(model.recap.Len())
	})
	app.Press("role:button 概要")
	app.Find("text:对白第1999句")
	app.Find("text:本次游戏 · 2000 条")
	app.Find("text:本页 100 条")
	app.ScrollTo("id:recap-list", core.Point{})
	app.Find("text:对白第1900句")
	app.ScrollTo("id:recap-list", core.Point{Y: 200000})
	app.Find("text:对白第1999句")
	app.Press("role:button 更早")
	app.WaitFor("text:对白第1899句", 2*time.Second)
	app.Post(func() {
		model.recap.Append(sub.Entry{Kind: sub.NPC, Cue: sub.Cue{Chinese: "对白第2000句"}})
		model.recapSize.Set(model.recap.Len())
	})
	app.WaitFor("text:本次游戏 · 2001 条", 2*time.Second)
	app.Find("text:对白第1899句")
	app.Press("role:button 更新")
	app.WaitFor("text:对白第1999句", 2*time.Second)
	app.Press("role:button 最新")
	app.WaitFor("text:对白第2000句", 2*time.Second)
	app.Press("role:button 筛选路人对白")
	app.Type("id:recap-search", "第0000句")
	app.WaitFor("text:对白第0000句", 2*time.Second)
	app.Find("text:本页 1 条")
	app.Post(func() {
		model.recap.Append(sub.Entry{Kind: sub.NPC, Cue: sub.Cue{Chinese: "搜索时新增第0000句"}})
		model.recapSize.Set(model.recap.Len())
	})
	app.WaitFor("text:搜索时新增第0000句", 2*time.Second)
	app.Find("text:本页 2 条")
	app.Press("role:button 筛选警用电台")
	app.WaitFor("text:没有匹配的字幕", 2*time.Second)
	app.Press("role:button 筛选全部")
	app.Clear("id:recap-search")
	app.Find("text:搜索时新增第0000句")
	app.Type("id:recap-search", "第0000句")
	app.Post(func() { model.receive(live.Status{PID: 456}) })
	app.Advance(50 * time.Millisecond)
	app.Find("text:识别到的字幕会显示在这里")
	if app.Exists("text:对白第0000句") {
		t.Fatal("old search results survived a process change")
	}
}
