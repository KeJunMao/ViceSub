package sub

import (
	"testing"
	"time"
)

func TestDispatchReadingTime(t *testing.T) {
	if readingTime("收到。") != 3*time.Second || readingTime("Copy that.") != 3*time.Second {
		t.Fatal("short lines must remain readable")
	}
	text := "附近的巡逻车请回复调度中心，我们收到一份新的报告。"
	if readingTime(text) <= 4*time.Second || readingTime(text+"\nAny nearby units available to respond?") <= readingTime(text) || readingTime(text+text) != 8*time.Second {
		t.Fatal("reading time must account for both languages and have an upper bound")
	}
}

func TestDispatchLog(t *testing.T) {
	now := time.Unix(100, 0)
	style := Defaults()[Police]
	var log DispatchLog
	report := func(text string, start time.Time) Play {
		return Play{Track: &Track{Audio: text, Duration: 1, Cues: []Cue{{End: 1, Chinese: text, Source: "Copy."}}}, Start: start}
	}
	first := report("一", now.Add(-1200*time.Millisecond))
	log.Update(first, now, style)
	log.Update(report("一", first.Start.Add(60*time.Millisecond)), now.Add(300*time.Millisecond), style)
	at := func(seconds int) time.Time { return now.Add(time.Duration(seconds) * time.Second) }
	if card := log.View(at(7), style); card.Lines != [3]string{"一"} {
		t.Fatal("repeated match duplicated a short line", card)
	}
	log.Update(report("二", at(7)), at(8), style)
	log.Update(Play{}, at(14), style)
	log.Update(report("三", at(15)), at(16), style)
	if card := log.View(at(23), style); card.Lines != [3]string{"一", "二", "三"} || card.RowOpacity != [3]float64{1, 1, 1} {
		t.Fatal("spaced reports should remain readable together", card)
	}
	log.Update(report("四", at(23)), at(24), style)
	if card := log.View(at(32), style); card.Lines != [3]string{"二", "三", "四"} {
		t.Fatal("only the oldest entry should leave a full log", card)
	}
	log.Update(Play{}, at(33), style)
	log.Update(report("四", at(23).Add(100*time.Millisecond)), at(34), style)
	if card := log.View(at(37).Add(-200*time.Millisecond), style); card.RowOpacity[0] <= 0 || card.RowOpacity[0] >= 1 ||
		card.RowOpacity[0] != card.RowOpacity[1] || card.RowOpacity[1] != card.RowOpacity[2] {
		t.Fatal("the three reports should fade out together", card)
	}
	if card := log.View(at(37), style); card != (Card{}) {
		t.Fatal("reacquiring the same report extended the log", card)
	}
	log.Update(report("五", at(38)), at(39), style)
	if card := log.View(at(40), style); card.Lines != [3]string{"五"} {
		t.Fatal("expired messages came back with new traffic", card)
	}
	style.Enabled = false
	log.Update(Play{}, at(41), style)
	if log != (DispatchLog{}) {
		t.Fatal("disabled channel retained history")
	}
}

func TestDispatchOffsetsAndSilence(t *testing.T) {
	start := time.Unix(200, 0)
	style := Defaults()[Police]
	style.Offset, style.Language = 1500, "双语"
	var log DispatchLog
	play := Play{Track: &Track{Cues: []Cue{{End: 1, Chinese: "收到。", Source: "Copy."}}}, Start: start}
	log.Update(play, start.Add(600*time.Millisecond), style)
	if log.View(start.Add(time.Second), style) != (Card{}) {
		t.Fatal("positive offset ignored")
	}
	log.Update(Play{}, start.Add(2*time.Second), style)
	if log.View(start.Add(14*time.Second), style).Lines[0] != "收到。\nCopy." {
		t.Fatal("silence or offset shortened reading time")
	}
	style.ExtraSeconds = 0
	if log.View(start.Add(5*time.Second), style) != (Card{}) {
		t.Fatal("zero extra time should restore the reading budget")
	}
	style.ExtraSeconds = 20
	if log.View(start.Add(24*time.Second), style).Lines[0] == "" {
		t.Fatal("longer retention did not apply to visible messages")
	}
	log.Update(Play{}, start.Add(25*time.Second), style)
	if log != (DispatchLog{}) {
		t.Fatal("expired report persisted")
	}
}
