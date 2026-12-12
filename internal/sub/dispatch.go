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
}

type DispatchLog struct {
	entries  [3]dispatchEntry
	previous *Track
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

func (log DispatchLog) timeline(style Style) (lines [3]string, starts [3]time.Time, until time.Time) {
	for index, entry := range log.entries {
		if entry.play.Track == nil {
			break
		}
		cue := entry.play.Track.Cues[0]
		text := cue.Text(style.Language)
		lines[index] = text
		origin := entry.play.Start.Add(time.Duration(style.Offset) * time.Millisecond)
		start := origin.Add(time.Duration(cue.Start * float64(time.Second)))
		if start.Before(entry.confirmed) {
			start = entry.confirmed
		}
		starts[index] = start
		end := origin.Add(time.Duration(cue.End * float64(time.Second)))
		if earliest := start.Add(readingTime(text)); end.Before(earliest) {
			end = earliest
		}
		if end.After(until) {
			until = end
		}
	}
	return lines, starts, until.Add(time.Duration(style.ExtraSeconds) * time.Second)
}

func (log *DispatchLog) Update(play Play, now time.Time, style Style) {
	if !style.Enabled {
		*log = DispatchLog{}
		return
	}
	_, _, until := log.timeline(style)
	if !now.Before(until) {
		log.entries = [3]dispatchEntry{}
	}
	previous := log.previous
	log.previous = play.Track
	if play.Track == nil || play.Track == previous || len(play.Track.Cues) == 0 || play.Track.Cues[0].Text(style.Language) == "" {
		return
	}
	for index, entry := range log.entries {
		track := entry.play.Track
		if track == nil {
			log.entries[index] = dispatchEntry{play, now}
			return
		}
		if track == play.Track || track.Audio != "" && track.Audio == play.Track.Audio && entry.play.Start.Sub(play.Start).Abs() < 600*time.Millisecond {
			return
		}
	}
	copy(log.entries[:], log.entries[1:])
	log.entries[len(log.entries)-1] = dispatchEntry{play, now}
}

func (log DispatchLog) View(now time.Time, style Style) Card {
	var card Card
	if !style.Enabled {
		return card
	}
	lines, starts, until := log.timeline(style)
	if !now.Before(until) {
		return card
	}
	count := 0
	for index, text := range lines {
		if text == "" || now.Before(starts[index]) {
			continue
		}
		card.Lines[count] = text
		card.Roles[count] = log.entries[index].play.Track.Role
		card.RowOpacity[count] = min(1, now.Sub(starts[index]).Seconds()/.09, until.Sub(now).Seconds()/.35)
		card.Opacity = 1
		count++
	}
	return card
}
