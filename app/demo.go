package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"vicesub/internal/sub"
)

const demoLength = 12 * time.Second

var demoTracks = sub.Plays{
	sub.Radio: {Track: &sub.Track{Duration: 12, Cues: []sub.Cue{
		{Start: 0, End: 3, Chinese: "你正在收听罪城电台。", Traditional: "你正在收聽罪城電台。", Source: "You're tuned in to Vice City."},
		{Start: 3, End: 6, Chinese: "夜幕降临，该上路了。", Traditional: "夜幕降臨，該上路了。", Source: "Night falls. Time to hit the road."},
	}}},
	sub.Podcast: {Track: &sub.Track{Duration: 12, Cues: []sub.Cue{
		{Start: 6, End: 9, Chinese: "欢迎回到我们的节目。", Traditional: "歡迎回到我們的節目。", Source: "Welcome back to the show."},
		{Start: 9, End: 12, Chinese: "今晚，我们聊聊这座城市。", Traditional: "今晚，我們聊聊這座城市。", Source: "Tonight, let's talk about the city."},
	}}},
	sub.Music: {Track: &sub.Track{Duration: 12, Cues: []sub.Cue{
		{Start: 0, End: 2.5, Chinese: "海风渐起", Traditional: "海風漸起", Source: "Sea breeze rising"},
		{Start: 2.5, End: 5, Chinese: "循着灯光回家", Traditional: "循著燈光回家", Source: "Follow the lights home"},
		{Start: 5, End: 7.5, Chinese: "黎明之前", Traditional: "黎明之前", Source: "Before the dawn"},
		{Start: 7.5, End: 10, Chinese: "我们沿海岸驰骋", Traditional: "我們沿海岸馳騁", Source: "We ride along the shore"},
		{Start: 10, End: 12, Chinese: "直到天边泛白", Traditional: "直到天邊泛白", Source: "Till the sky turns pale"},
	}}},
	sub.NPC: {Track: &sub.Track{Duration: 12, Cues: []sub.Cue{
		{Start: 1.5, End: 4.5, Chinese: "嗨，你也去市中心吗？", Source: "Hey, are you heading downtown?"},
		{Start: 6.5, End: 9.5, Chinese: "下个路口右转。", Source: "Turn right at the next light."},
	}}},
}

var demoDispatch = [...]sub.Track{
	{Role: sub.DispatchCenter, Cues: []sub.Cue{{End: 1.5, Chinese: "附近有巡逻车吗？", Source: "Any units nearby?"}}},
	{Role: sub.Officer, Cues: []sub.Cue{{End: 1.5, Chinese: "调度中心，收到。", Source: "Dispatch, copy that."}}},
	{Role: sub.AirDispatch, Cues: []sub.Cue{{End: 1.5, Chinese: "目标正沿海岸向北行驶。", Source: "Heading north along the coast."}}},
}

func (studio *studio) cards(styles sub.Styles) sub.Cards {
	if studio.game != nil {
		return studio.game.cards(studio, styles)
	}
	elapsed := studio.elapsed.Get()
	if elapsed < 0 {
		var cards sub.Cards
		for _, kind := range channels {
			if kind == sub.Radio {
				kind = studio.currentProgram(styles)
			}
			cards[kind] = sample(kind, styles[kind].Language)
		}
		return cards
	}
	now := time.Time{}.Add(elapsed)
	cards := demoTracks.View(now, styles)
	var queue sub.DispatchQueue
	for index := range demoDispatch {
		start := time.Time{}.Add(time.Duration(1+index*2) * time.Second)
		confirmed := start.Add(-time.Second)
		if now.Before(confirmed) {
			break
		}
		queue.Update(sub.Play{Track: &demoDispatch[index], Start: start}, confirmed, styles[sub.Police])
	}
	cards[sub.Police] = queue.View(now, styles[sub.Police])
	return cards
}

func (studio *studio) inDemo() bool { return studio.elapsed.Get() >= 0 }

func (studio *studio) showTime(elapsed time.Duration) {
	studio.elapsed.Set(elapsed)
	selected := studio.kind.GetUntracked()
	if channelFor(selected) != sub.Radio || studio.dragging {
		return
	}
	cards := demoTracks.View(time.Time{}.Add(elapsed), studio.config.GetUntracked().Styles)
	for _, kind := range []sub.Kind{sub.Radio, sub.Podcast} {
		if kind != selected && cards[kind].Opacity > 0 {
			studio.kind.Set(kind)
			studio.program.Set(kind)
		}
	}
}

func (studio *studio) pauseDemo() {
	if studio.stopTick != nil {
		studio.stopTick()
		studio.stopTick = nil
	}
	studio.running.Set(false)
}

func (studio *studio) stopDemo() {
	studio.pauseDemo()
	studio.elapsed.Set(-time.Second)
}

func (studio *studio) toggleDemo() {
	if studio.dragging {
		return
	}
	if studio.inDemo() {
		studio.stopDemo()
		return
	}
	studio.elapsed.Set(0)
	studio.resumeDemo()
}

func (studio *studio) resumeDemo() {
	studio.running.Set(true)
	start := studio.scope.Now().Add(-studio.elapsed.GetUntracked())
	var tick func()
	tick = func() {
		elapsed := studio.scope.Now().Sub(start)
		if elapsed >= demoLength {
			studio.stopDemo()
			return
		}
		studio.showTime(elapsed)
		studio.stopTick = studio.scope.AfterFunc(time.Second/30, tick)
	}
	studio.scope.Run(tick)
}

func (studio *studio) timeline() core.Node {
	control := choose(studio.running.Get, func() core.Node {
		return studio.tool("暂停试播", lucide.Pause(), studio.pauseDemo)
	}, func() core.Node {
		return studio.tool("继续试播", lucide.Play(), studio.resumeDemo)
	})
	seek := ui.Slider{Label: "试播进度", TestID: "seek", Max: demoLength.Seconds(),
		Value: func() float64 { return studio.elapsed.Get().Seconds() },
		OnChange: func(seconds float64) {
			studio.pauseDemo()
			studio.showTime(time.Duration(seconds * float64(time.Second)))
		},
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}}
	return row(control, dynamic(func() string {
		return fmt.Sprintf("00:%02d", int(studio.elapsed.Get().Seconds()))
	}, 12, studio.ink), seek, text("00:12", 12, studio.muted), dynamic(func() string {
		if studio.running.Get() {
			return "点选字幕，定格编辑"
		}
		return "已暂停，可拖动字幕"
	}, 12, studio.muted))
}
