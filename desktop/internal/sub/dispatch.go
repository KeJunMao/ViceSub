package sub

import "time"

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
	play       Play
	confirmed  time.Time
	shown      bool
	superseded bool
}

type DispatchMessage struct {
	Text    string
	Role    DispatchRole
	Opacity float64
	play    Play
}

func (message DispatchMessage) SamePlay(other DispatchMessage) bool {
	return message.play == other.play
}

type DispatchQueue struct {
	entries [8]dispatchEntry
	count   int
	latest  Play
}

func (entry dispatchEntry) ready(style Style) time.Time {
	start := entry.play.Start.Add(time.Duration(style.Offset)*time.Millisecond + time.Duration(entry.play.Track.Cues[0].Start*float64(time.Second)))
	if start.Before(entry.confirmed) {
		return entry.confirmed
	}
	return start
}

func (entry dispatchEntry) fadeStart(style Style) time.Time {
	end := time.Duration(entry.play.Track.Cues[0].End * float64(time.Second))
	hold := 3 * time.Second
	if !entry.superseded {
		hold += time.Duration(style.ExtraSeconds) * time.Second
	}
	return entry.play.Start.Add(end + time.Duration(style.Offset)*time.Millisecond + hold)
}

func (entry dispatchEntry) opacity(now time.Time, style Style) float64 {
	return min(1, 1-now.Sub(entry.fadeStart(style)).Seconds()/.35)
}

func (queue *DispatchQueue) advance(now time.Time, style Style) {
	ready := 0
	for _, entry := range queue.entries[:queue.count] {
		if !entry.shown && now.Before(entry.ready(style)) {
			break
		}
		ready++
	}
	kept := 0
	for index, entry := range queue.entries[:queue.count] {
		if index < ready {
			entry.shown = true
			entry.superseded = entry.superseded || index < ready-1
			if index < ready-len(Card{}.Dispatch) || entry.opacity(now, style) <= 0 {
				continue
			}
		}
		queue.entries[kept] = entry
		kept++
	}
	clear(queue.entries[kept:queue.count])
	queue.count = kept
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
		copy(queue.entries[:], queue.entries[1:])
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
	queue.advance(now, style)
	var card Card
	for index, entry := range queue.entries[:queue.count] {
		if !entry.shown {
			break
		}
		track := entry.play.Track
		card.Lines[1], card.Role = track.Cues[0].Text(style.Language), track.Role
		card.Opacity, card.play = entry.opacity(now, style), entry.play
		card.Dispatch[index] = DispatchMessage{card.Lines[1], card.Role, card.Opacity, card.play}
	}
	return card
}

func (queue DispatchQueue) NextChange(now time.Time, style Style) (time.Duration, bool) {
	if !style.Enabled || !queue.Active() {
		return 0, false
	}
	queue.advance(now, style)
	if !queue.Active() {
		return 0, false
	}
	var earliest time.Duration
	pending := false
	for _, entry := range queue.entries[:queue.count] {
		var wait time.Duration
		if !entry.shown {
			wait = entry.ready(style).Sub(now)
		} else {
			wait = entry.fadeStart(style).Sub(now)
		}
		if wait <= 0 {
			return 0, true
		}
		if !pending || wait < earliest {
			earliest, pending = wait, true
		}
	}
	return earliest, pending
}
