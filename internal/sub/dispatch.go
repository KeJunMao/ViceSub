package sub

import (
	"time"
	"unicode"
)

type DispatchRole string

const (
	DispatchCenter DispatchRole = "Dispatch"
	AirDispatch    DispatchRole = "Air Dispatch"
	Officer        DispatchRole = "Officer"
	AirOfficer     DispatchRole = "Air Officer"
	Tower          DispatchRole = "Tower"
	HelicopterPA   DispatchRole = "Helicopter PA"
)

var dispatchVariants = map[string]DispatchRole{
	"central_approx_v1":             DispatchCenter,
	"heli_approx_v1":                AirDispatch,
	"officers_generic_candidate_v1": Officer,
	"officers_raw_v1":               Officer,
	"officers_heli_candidate_v1":    AirOfficer,
	"aviation_atc_heli_v1":          Tower,
	"aviation_pa_heli_v1":           HelicopterPA,
}

type dispatchEntry struct {
	play      Play
	confirmed time.Time
	shown     time.Time
}

type DispatchQueue struct {
	entries [8]dispatchEntry
	count   int
	latest  Play
}

func readingTime(text string) time.Duration {
	duration := 1100 * time.Millisecond
	word := false
	for _, char := range text {
		switch {
		case unicode.Is(unicode.Han, char), unicode.Is(unicode.Hiragana, char), unicode.Is(unicode.Katakana, char):
			duration += 165 * time.Millisecond
			word = false
		case unicode.IsLetter(char), unicode.IsDigit(char):
			if !word {
				duration += 310 * time.Millisecond
			}
			word = true
		default:
			word = false
		}
	}
	return min(8*time.Second, max(3*time.Second, duration))
}

func (entry dispatchEntry) ready(style Style) time.Time {
	start := entry.play.Start.Add(time.Duration(style.Offset)*time.Millisecond + time.Duration(entry.play.Track.Cues[0].Start*float64(time.Second)))
	if start.Before(entry.confirmed) {
		return entry.confirmed
	}
	return start
}

func (queue *DispatchQueue) advance(now time.Time, style Style) (Play, time.Time) {
	for queue.count > 0 {
		entry := &queue.entries[0]
		if entry.shown.IsZero() {
			if ready := entry.ready(style); !now.Before(ready) {
				entry.shown = ready
			} else {
				break
			}
		}
		cue := entry.play.Track.Cues[0]
		end := entry.play.Start.Add(time.Duration(style.Offset)*time.Millisecond + time.Duration(cue.End*float64(time.Second)))
		if read := entry.shown.Add(readingTime(cue.Text(style.Language))); end.Before(read) {
			end = read
		}
		end = end.Add(time.Duration(style.ExtraSeconds) * time.Second)
		if queue.count > 1 {
			next := &queue.entries[1]
			ready := next.ready(style)
			hold := entry.shown.Add(800 * time.Millisecond)
			if ready.Before(hold) {
				ready = ready.Add(min(hold.Sub(ready), 1200*time.Millisecond))
			}
			if !now.Before(ready) {
				next.shown = ready
			} else if now.Before(end) {
				return entry.play, end
			}
		} else if now.Before(end) {
			return entry.play, end
		}
		queue.count--
		copy(queue.entries[:queue.count], queue.entries[1:])
		queue.entries[queue.count] = dispatchEntry{}
	}
	return Play{}, time.Time{}
}

func (queue *DispatchQueue) Update(play Play, now time.Time, style Style) {
	if !style.Enabled {
		*queue = DispatchQueue{}
		return
	}
	queue.advance(now, style)
	track, previous := play.Track, queue.latest.Track
	if track == nil || len(track.Cues) == 0 || track.Cues[0].Text(style.Language) == "" {
		return
	}
	if previous != nil {
		delta := play.Start.Sub(queue.latest.Start)
		if delta <= alignmentTolerance || delta < 600*time.Millisecond && (previous == track || track.Audio != "" && track.Audio == previous.Audio) {
			return
		}
	}
	if queue.count == len(queue.entries) {
		copy(queue.entries[1:], queue.entries[2:])
		queue.count--
	}
	queue.latest = play
	queue.entries[queue.count] = dispatchEntry{play: play, confirmed: now}
	queue.count++
	queue.advance(now, style)
}

func (queue DispatchQueue) Active() bool {
	return queue.count > 0
}

func (queue DispatchQueue) View(now time.Time, style Style) Card {
	if !style.Enabled || !queue.Active() {
		return Card{}
	}
	play, until := queue.advance(now, style)
	if play.Track == nil {
		return Card{}
	}
	return Card{Lines: [3]string{1: play.Track.Cues[0].Text(style.Language)}, Role: play.Track.Role, Opacity: min(1, until.Sub(now).Seconds()/.35), play: play}
}
