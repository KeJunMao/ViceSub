package sub

import (
	"testing"
	"time"
)

func TestDispatchQueue(t *testing.T) {
	now := time.Unix(100, 0)
	style := Defaults()[Police]
	style.ExtraSeconds = 20
	var queue DispatchQueue
	for index, role := range []DispatchRole{Tower, DispatchCenter, Officer, AirDispatch} {
		track := &Track{Role: role, Cues: []Cue{{End: 1, Chinese: "收到。", Source: "Copy."}}}
		start := now.Add(time.Duration(index) * 450 * time.Millisecond)
		queue.Update(Play{Track: track, Start: start}, start, style)
	}
	view := func(ms int) Card { return queue.View(now.Add(time.Duration(ms)*time.Millisecond), style) }
	for index, role := range []DispatchRole{DispatchCenter, Officer, AirDispatch} {
		message := view(4450).Dispatch[index]
		if message.Role != role || message.Text != "收到。" || message.Opacity != 1 {
			t.Fatal("expected the latest three reports in order", message)
		}
	}
	if rows := view(4625).Dispatch; rows[0].Opacity != .5 || rows[1].Opacity != 1 || rows[2].Opacity != 1 {
		t.Fatal("reports should fade independently", rows)
	}
	if rows := view(4800).Dispatch; rows[0].Role != Officer || rows[1].Role != AirDispatch || rows[2].Opacity != 0 {
		t.Fatal("expired report left a gap", rows)
	}
	if card := view(25350); card.Opacity != 1 || card.Dispatch[0].Role != AirDispatch {
		t.Fatal("last report lost its extra hold", card)
	}
	if card := view(25500); card.Opacity <= 0 || card.Opacity >= 1 {
		t.Fatal("last report should fade", card)
	}
	if view(25700) != (Card{}) {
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
	if rows := queue.View(at(550), style).Dispatch; queue.count != 2 || rows[0].Text != "一" || rows[1].Text != "二" {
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
	queue.Update(Play{}, at(5600), style)
	queue.Update(first, at(5700), style)
	if queue.Active() {
		t.Fatal("expired report returned")
	}
	style.Enabled = false
	queue.Update(Play{}, at(5800), style)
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
	if log.View(start.Add(6*time.Second), style) != (Card{}) {
		t.Fatal("zero extra time should restore the three-second hold")
	}
	style.ExtraSeconds = 20
	if log.View(start.Add(24*time.Second), style).Lines[1] == "" {
		t.Fatal("longer retention did not apply to visible messages")
	}
	log.Update(Play{}, start.Add(26*time.Second), style)
	if log.Active() {
		t.Fatal("expired report persisted")
	}
}

func TestNextChange(t *testing.T) {
	start := time.Unix(300, 0)
	styles := Defaults()
	plays := Plays{
		Radio: {Start: start, Track: &Track{Duration: 10, Cues: []Cue{{Start: 1, End: 5, Chinese: "一句"}}}},
	}
	if wait, ok := plays.NextChange(start, styles); !ok || wait != time.Second {
		t.Fatalf("before cue start: got (%v, %v), want (1s, true)", wait, ok)
	}
	if wait, ok := plays.NextChange(start.Add(1050*time.Millisecond), styles); !ok || wait != 0 {
		t.Fatalf("during fade-in: got (%v, %v), want (0, true)", wait, ok)
	}
	if wait, ok := plays.NextChange(start.Add(2*time.Second), styles); !ok || wait < 2800*time.Millisecond || wait > 2900*time.Millisecond {
		t.Fatalf("during static hold: got (%v, %v), want ~2.86s", wait, ok)
	}
	if wait, ok := plays.NextChange(start.Add(4950*time.Millisecond), styles); !ok || wait != 0 {
		t.Fatalf("during fade-out: got (%v, %v), want (0, true)", wait, ok)
	}
	if _, ok := plays.NextChange(start.Add(6*time.Second), styles); ok {
		t.Fatal("after last cue should not schedule")
	}
	track := plays[Radio].Track
	track.Cues = append(track.Cues, Cue{Start: 3, End: 4, Chinese: "下一句"})
	if wait, ok := plays.NextChange(start.Add(2*time.Second), styles); !ok || wait != time.Second {
		t.Fatalf("overlapping cue: got (%v, %v), want (1s, true)", wait, ok)
	}

	var queue DispatchQueue
	style := styles[Police]
	queue.Update(Play{Start: start, Track: &Track{Cues: []Cue{{End: 1, Chinese: "收到"}}}}, start, style)
	if wait, ok := queue.NextChange(start.Add(time.Second), style); !ok || wait != 3*time.Second {
		t.Fatalf("dispatch static hold: got (%v, %v), want (3s, true)", wait, ok)
	}
	if wait, ok := queue.NextChange(start.Add(4100*time.Millisecond), style); !ok || wait != 0 {
		t.Fatalf("dispatch fade-out: got (%v, %v), want (0, true)", wait, ok)
	}
	if _, ok := queue.NextChange(start.Add(5*time.Second), style); ok {
		t.Fatal("expired dispatch should not schedule")
	}
}
