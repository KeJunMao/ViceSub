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

func TestDispatchQueue(t *testing.T) {
	now := time.Unix(100, 0)
	style := Defaults()[Police]
	style.ExtraSeconds = 20
	var queue DispatchQueue
	for index, role := range []DispatchRole{DispatchCenter, Officer, AirDispatch} {
		track := &Track{Role: role, Cues: []Cue{{End: 1, Chinese: "收到。", Source: "Copy."}}}
		start := now.Add(time.Duration(index) * 450 * time.Millisecond)
		queue.Update(Play{Track: track, Start: start}, start, style)
	}
	for _, check := range []struct {
		millis int
		role   DispatchRole
	}{{900, Officer}, {1599, Officer}, {1600, AirDispatch}, {24000, AirDispatch}} {
		card := queue.View(now.Add(time.Duration(check.millis)*time.Millisecond), style)
		if card.Role != check.role || card.Lines != [3]string{1: "收到。"} || card.Opacity != 1 {
			t.Fatal(check, card)
		}
	}
	if card := queue.View(now.Add(24400*time.Millisecond), style); card.Opacity <= 0 || card.Opacity >= 1 {
		t.Fatal("last report should fade", card)
	}
	if queue.View(now.Add(24600*time.Millisecond), style) != (Card{}) {
		t.Fatal("tail did not expire")
	}
}

func TestPoliceSourceRoles(t *testing.T) {
	police := testLibrary(originalEngine(t), Police)
	for id, want := range map[int]DispatchRole{
		1: DispatchCenter, 992605: AirDispatch, 1066548: Officer, 1091975: AirOfficer,
		1093535: Officer, 1128303: Tower, 1128458: HelicopterPA,
	} {
		track, err := police.load(id)
		if err != nil {
			t.Fatal(err)
		}
		if track.Role != want || track.Title != "" || len(track.Cues) == 0 {
			t.Errorf("track %d got %q, want %q", id, track.Role, want)
		}
	}
}

func TestDispatchOrder(t *testing.T) {
	now := time.Unix(100, 0)
	style := Defaults()[Police]
	var queue DispatchQueue
	report := func(text string, start time.Time) Play {
		return Play{Track: &Track{Audio: text, Duration: 1, Cues: []Cue{{End: 1, Chinese: text, Source: "Copy."}}}, Start: start}
	}
	at := func(ms int) time.Time { return now.Add(time.Duration(ms) * time.Millisecond) }
	first := report("一", at(-800))
	queue.Update(first, now, style)
	queue.Update(report("一", at(-550)), at(100), style)
	queue.Update(report("二", at(200)), at(500), style)
	queue.Update(report("三", at(200)), at(550), style)
	if queue.count != 2 || queue.View(at(799), style).Lines[1] != "一" || queue.View(at(800), style).Lines[1] != "二" {
		t.Fatal("short report skipped or repeated")
	}
	queue.Update(first, at(900), style)
	style.Offset = 2000
	if card := queue.View(at(950), style); card.Lines[1] != "二" {
		t.Fatal("late old report or changed offset rewound the queue", card)
	}
	style.Offset = 0
	first.Start = at(1200)
	queue.Update(first, at(1700), style)
	if card := queue.View(at(1700), style); card.Lines[1] != "一" {
		t.Fatal("missed a repeated phrase with a new start", card)
	}
	queue.Update(Play{}, at(4800), style)
	queue.Update(first, at(4900), style)
	if queue.Active() {
		t.Fatal("expired report returned")
	}
	style.Enabled = false
	queue.Update(Play{}, at(5100), style)
	if queue != (DispatchQueue{}) {
		t.Fatal("disabled channel retained history")
	}
}

func TestDispatchOffsetsAndSilence(t *testing.T) {
	start := time.Unix(200, 0)
	style := Defaults()[Police]
	style.Offset, style.Language, style.ExtraSeconds = 1500, "双语", 10
	var log DispatchQueue
	play := Play{Track: &Track{Cues: []Cue{{End: 1, Chinese: "收到。", Source: "Copy."}}}, Start: start}
	log.Update(play, start.Add(600*time.Millisecond), style)
	if log.View(start.Add(time.Second), style) != (Card{}) {
		t.Fatal("positive offset ignored")
	}
	log.Update(Play{}, start.Add(2*time.Second), style)
	if log.View(start.Add(14*time.Second), style).Lines[1] != "收到。\nCopy." {
		t.Fatal("silence or offset shortened reading time")
	}
	style.ExtraSeconds = 0
	if log.View(start.Add(5*time.Second), style) != (Card{}) {
		t.Fatal("zero extra time should restore the reading budget")
	}
	style.ExtraSeconds = 20
	if log.View(start.Add(24*time.Second), style).Lines[1] == "" {
		t.Fatal("longer retention did not apply to visible messages")
	}
	log.Update(Play{}, start.Add(25*time.Second), style)
	if log.Active() {
		t.Fatal("expired report persisted")
	}
}
