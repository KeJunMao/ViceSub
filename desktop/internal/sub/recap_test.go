package sub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRecapDay(t *testing.T) {
	const total = 24 * 60 * 60 * 2
	var recap Recap
	t.Cleanup(recap.Reset)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Unix(120, 0)
	for index := range total {
		now := start.Add(time.Duration(index) * time.Second / 2)
		cue := Cue{Chinese: fmt.Sprintf("第 %d 段，附近还有巡逻车吗？", index),
			Traditional: fmt.Sprintf("第 %d 段，附近還有巡邏車嗎？", index),
			Source:      fmt.Sprintf("Report %d, are there any units nearby?", index)}
		track := &Track{ID: index + 1, Cues: []Cue{cue}}
		var cards Cards
		cards[index%int(Count)] = Card{play: Play{Track: track, Start: now}, Opacity: 1, Lines: [3]string{1: cue.Chinese}}
		recap.Observe(now, cards)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if recap.Len() != total || recap.Dropped != 0 || !recap.Archived() || len(recap.recent) > 2*recapBlock {
		t.Fatal("failed to bound recent entries", recap.Len(), len(recap.recent), recap.Dropped)
	}
	for kind, count := range recap.Counts {
		if count != total/int(Count) {
			t.Fatal("channel count", kind, count)
		}
	}
	t.Logf("%d entries, %d recent, retained Go heap delta %.2f MiB, temporary file %.2f MiB",
		total, len(recap.recent), float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/(1<<20), float64(recap.offset(len(recap.offsets)))/(1<<20))
	begin := time.Now()
	page, err := recap.Page(t.Context(), RecapCursor{}, func(entry Entry) bool {
		return entry.Kind == Radio && strings.Contains(entry.Cue.Text("繁中"), "第 0 段")
	})
	if err != nil || len(page.Entries) != 1 || !page.Entries[0].Time.Equal(start) || page.Entries[0].ID != 1 {
		t.Fatal("could not retrieve first entry", err, page)
	}
	t.Log("search for the first line", time.Since(begin))
	path := recap.store.name()
	recap.Reset()
	if _, err := os.Stat(path); !os.IsNotExist(err) || recap.Len() != 0 || recap.Counts != [Count]int{} {
		t.Fatal("session survived reset", err)
	}
}

func TestRecapProcessExit(t *testing.T) {
	const flag = "VICESUB_TEST_RECAP_EXIT"
	if os.Getenv(flag) == "1" {
		file, err := openRecapFile()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Print(file.Name())
		os.Exit(17)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRecapProcessExit$")
	child.Env = append(os.Environ(), flag+"=1")
	output, err := child.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 17 || len(output) == 0 {
		t.Fatalf("unexpected child exit %v %s", err, output)
	}
	if _, err := os.Stat(string(output)); !os.IsNotExist(err) {
		t.Fatal("temporary file survived process exit", err)
	}
}

func TestRecapPages(t *testing.T) {
	var recap Recap
	t.Cleanup(recap.Reset)
	for index := range 1450 {
		recap.Append(Entry{Kind: Kind(index % int(Count)), Title: fmt.Sprint(index), Role: Officer})
	}
	frozen := recap.Snapshot()
	for range 600 {
		recap.Append(Entry{Kind: NPC})
	}
	filter := func(entry Entry) bool { return entry.Kind == Police }
	latest, err := frozen.Page(t.Context(), RecapCursor{}, filter)
	if err != nil || !latest.Earlier || latest.Later || len(latest.Entries) != RecapPageSize || latest.Entries[99].ID != 1450 {
		t.Fatal("latest page", err, len(latest.Entries))
	}
	previous, err := frozen.Page(t.Context(), RecapCursor{Before: latest.Entries[0].ID}, filter)
	if err != nil || !previous.Earlier || !previous.Later || len(previous.Entries) != RecapPageSize || previous.Entries[99].ID != 950 {
		t.Fatal("middle page", err, len(previous.Entries))
	}
	first, err := frozen.Page(t.Context(), RecapCursor{Before: previous.Entries[0].ID}, filter)
	if err != nil || first.Earlier || !first.Later || len(first.Entries) != 90 || first.Entries[0].Title != "4" || first.Entries[0].Role != Officer {
		t.Fatal("first page", err, len(first.Entries))
	}
	next, err := frozen.Page(t.Context(), RecapCursor{After: first.Entries[89].ID}, filter)
	if err != nil || len(next.Entries) != RecapPageSize || next.Entries[0].ID != 455 || next.Entries[99].ID != 950 {
		t.Fatal("next page", err, len(next.Entries))
	}
	if _, ok := recap.Update(latest, filter); ok {
		t.Fatal("a stale snapshot must reload before skipping any archived matches")
	}
	latest, err = recap.Page(t.Context(), RecapCursor{}, filter)
	if err != nil {
		t.Fatal(err)
	}
	recap.Append(Entry{Kind: Police})
	scanned := 0
	page, ok := recap.Update(latest, func(entry Entry) bool {
		scanned++
		return filter(entry)
	})
	if !ok || scanned != 1 || len(page.Entries) != RecapPageSize || page.Entries[99].ID != 2051 {
		t.Fatal("incremental filter", scanned, len(page.Entries))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := frozen.Page(ctx, RecapCursor{}, filter); !errors.Is(err, context.Canceled) {
		t.Fatal("search did not stop", err)
	}
}

func TestRecapWriteFailure(t *testing.T) {
	var recap Recap
	t.Cleanup(recap.Reset)
	file, err := openRecapFile()
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	recap.store = &recapStore{file: file}
	for range 10 * recapBlock {
		recap.Append(Entry{Kind: Music})
	}
	if recap.Len() != 2*recapBlock || recap.Counts[Music] != recap.Len() || recap.Dropped != 8*recapBlock || recap.recent[0].ID != recap.Dropped+1 {
		t.Fatal("failed to bound recent history on write failure", recap.Len(), recap.Counts, recap.Dropped)
	}
}

func TestRecap(t *testing.T) {
	start := time.Unix(120, 0)
	styles := Defaults()
	song := &Track{ID: 8, Audio: "song", Title: "Night", Duration: 20, Cues: []Cue{
		{Start: 2, End: 3, Chinese: "海风", Source: "Breeze"},
		{Start: 6, End: 7, Chinese: "海浪", Source: "Waves"},
	}}
	plays := Plays{Music: {Track: song, Start: start}, NPC: {Track: &Track{ID: 3}, Start: start}}
	var recap Recap
	observe := func(seconds int) {
		now := start.Add(time.Duration(seconds) * time.Second)
		recap.Observe(now, plays.View(now, styles))
	}
	observe(1)
	if recap.Len() != 0 {
		t.Fatal("captured a preview lyric or an uncaptioned voice")
	}
	observe(2)
	observe(4)
	plays[Music].Start = start.Add(35 * time.Millisecond)
	styles[Music].Language = "原文"
	observe(5)
	observe(7)
	observe(15)
	if recap.Len() != 2 || recap.recent[0].Title != "Night" || recap.recent[1].Cue.Start != 6 || recap.Counts[Music] != 2 || recap.store != nil {
		t.Fatal("did not distinguish a repeated lyric from a held cue", recap.recent)
	}
	plays = Plays{}
	observe(16)
	plays[Music] = Play{Track: song, Start: start.Add(35 * time.Millisecond)}
	observe(17)
	if recap.Len() != 2 {
		t.Fatal("reacquired track duplicated the last line")
	}
	plays[Music].Start = start.Add(16 * time.Second)
	observe(19)
	if recap.Len() != 3 || recap.recent[2].Cue.Start != 2 {
		t.Fatal("a new play was not recorded")
	}
}

func TestRecapLyrics(t *testing.T) {
	start := time.Unix(120, 0)
	styles := Defaults()
	refrain := Cue{Chinese: "海风", Source: "Breeze", Traditional: "海風"}
	song := &Track{ID: 8, Audio: "song", Duration: 220}
	for index := range 56 {
		cue := refrain
		cue.Start, cue.End = float64(index+1), float64(index+2)
		song.Cues = append(song.Cues, cue)
	}
	song.Cues = append(song.Cues,
		Cue{Start: 60, End: 61, Chinese: "海浪", Source: "Waves"},
		Cue{Start: 64, End: 65, Chinese: "海风", Source: "Breeze", Traditional: "海風"},
		Cue{Start: 68, End: 69, Chinese: "海风", Source: "Sea wind", Traditional: "海風"})
	var recap Recap
	observe := func(second int, origin time.Time) {
		now := start.Add(time.Duration(second) * time.Second)
		plays := Plays{Music: {Track: song, Start: origin}}
		recap.Observe(now, plays.View(now, styles))
	}
	for second := 1; second <= 58; second++ {
		observe(second, start)
	}
	observe(58, start.Add(20*time.Second))
	observe(59, start)
	if recap.Len() != 1 {
		t.Errorf("consecutive identical lyric lines produced %d rows", recap.Len())
	}
	observe(60, start)
	observe(61, start.Add(1500*time.Millisecond))
	observe(62, start)
	observe(64, start)
	observe(68, start)
	observe(72, start.Add(time.Second))
	observe(73, start)
	if recap.Len() != 4 || recap.recent[2].Cue.Start != 64 || recap.recent[3].Cue.Source != "Sea wind" {
		t.Fatalf("expected verse, chorus and distinct original without duplicate reacquisitions, got %d", recap.Len())
	}
	observe(221, start.Add(220*time.Second))
	if recap.Len() != 5 {
		t.Fatal("a replay of the song should start a fresh history")
	}
}

func TestRecapMusicLibrary(t *testing.T) {
	lib := testLibrary(originalEngine(t), Music)
	rows, err := lib.tracks.Query("SELECT n FROM tracks ORDER BY n")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tracks []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		tracks = append(tracks, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	styles := Defaults()
	var recap Recap
	t.Cleanup(recap.Reset)
	var shown, expected int
	for _, id := range tracks {
		track, err := lib.load(id)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Unix(int64(id)*1000, 0)
		plays := Plays{Music: {Track: track, Start: start}}
		var previous [3]string
		for _, cue := range track.Cues {
			now := start.Add(time.Duration(cue.Start*float64(time.Second)) + time.Microsecond)
			cards := plays.View(now, styles)
			if cards[Music].Lines[1] == "" {
				continue
			}
			shown++
			line := [3]string{strings.TrimSpace(cue.Source), strings.TrimSpace(cue.Chinese), strings.TrimSpace(cue.Traditional)}
			if line != previous {
				expected++
			}
			previous = line
			recap.Observe(now, cards)
			recap.Observe(now, cards)
			if recap.Len() != expected {
				t.Fatalf("track %d at %.3fs: expected %d entries, got %d", id, cue.Start, expected, recap.Len())
			}
		}
	}
	t.Logf("%d songs, %d visible cues, %d consecutive duplicates merged", len(tracks), shown, shown-recap.Len())
}

func TestRecapConcurrentSubtitles(t *testing.T) {
	start := time.Unix(120, 0)
	styles := Defaults()
	makePlay := func(id int, text string) Play {
		return Play{Track: &Track{ID: id, Duration: 8, Cues: []Cue{{End: 8, Chinese: text}}}, Start: start}
	}
	plays := Plays{Radio: makePlay(1, "电台"), Podcast: makePlay(2, "播客"), NPC: makePlay(3, "路人"), Music: makePlay(4, "歌词")}
	first, second := makePlay(5, "第一句"), makePlay(6, "第二句")
	first.Track.Role, second.Track.Role = DispatchCenter, Officer
	second.Start = start.Add(400 * time.Millisecond)
	var queue DispatchQueue
	queue.Update(first, start, styles[Police])
	queue.Update(second, second.Start, styles[Police])
	var recap Recap
	for millis := 400; millis <= 1200; millis += 25 {
		now := start.Add(time.Duration(millis) * time.Millisecond)
		cards := plays.View(now, styles)
		cards[Police] = queue.View(now, styles[Police])
		recap.Observe(now, cards)
	}
	if recap.Counts != [Count]int{0, 1, 1, 1, 2} || recap.Len() != 5 {
		t.Fatal("recorded a hidden channel or missed simultaneous cues", recap.Counts)
	}
	if recap.recent[3].Role != DispatchCenter || recap.recent[4].Role != Officer || recap.recent[4].Time != second.Start {
		t.Fatal("dispatch not recorded in display order", recap.recent)
	}
}

func TestRecapSnapshotConcurrentReset(t *testing.T) {
	var recap Recap
	t.Cleanup(recap.Reset)
	for index := range 1200 {
		recap.Append(Entry{Kind: NPC, Cue: Cue{Chinese: fmt.Sprintf("第%d句", index)}})
	}
	snapshot := recap.Snapshot()
	var group sync.WaitGroup
	for range 4 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 20 {
				page, err := snapshot.Page(t.Context(), RecapCursor{}, func(Entry) bool { return true })
				if err != nil && !errors.Is(err, os.ErrClosed) {
					t.Errorf("unexpected snapshot read error: %v", err)
					return
				}
				if err == nil && len(page.Entries) == 0 {
					t.Errorf("unexpected empty page")
					return
				}
			}
		}()
	}
	for index := range 600 {
		recap.Append(Entry{Kind: Radio, Cue: Cue{Chinese: fmt.Sprintf("新增%d", index)}})
	}
	recap.Reset()
	group.Wait()
}
