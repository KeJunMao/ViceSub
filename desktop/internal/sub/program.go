package sub

import (
	"math/bits"
	"slices"
	"time"
)

func (engine *Engine) followPrograms(lib *library, start, now time.Time, matches *[Count]evidence) {
	if lib.kind != Radio && lib.kind != Music {
		return
	}
	for _, kind := range []Kind{lib.kind, Podcast} {
		if kind == Podcast && lib.kind != Radio {
			continue
		}
		state := &engine.locks[kind]
		result := &matches[kind]
		if state.Track == nil || now.Sub(state.last) < recentLimit || result.continuation.last.After(state.last) {
			continue
		}
		center := frameOffset(start.Sub(state.Start))
		group := alignment{id: state.Track.ID, center: center}
		var anchors, ends uint64
		var last int
		for _, pair := range engine.audio.recoveryPairs() {
			if now.Sub(start.Add(frameDuration(pair.end+1))) > priorLimit {
				continue
			}
			if offset, found := lib.lookup(pair, group.id, center, 1); found && group.add(pair, offset) {
				anchors |= 1 << (pair.frame & 63)
				ends |= 1 << (pair.end & 63)
				last = max(last, pair.end)
			}
		}
		stamp := start.Add(frameDuration(last + 1))
		if len(group.pairs) >= 5 && bits.OnesCount64(anchors) >= 3 && bits.OnesCount64(ends) >= 3 && now.Sub(stamp) <= recentLimit {
			result.continuation = hit{id: group.id, origin: state.Start, last: stamp, votes: len(group.pairs), pairs: group.pairs}
		}
	}
}

type stereoProbe struct {
	last   time.Time
	pcm    []float64
	frames []spectrumFrame
}

func (probe *stereoProbe) background(mid, side []float64) []spectrumFrame {
	length := min(len(mid), 2*Rate)
	mid, side = mid[len(mid)-length:], side[len(side)-length:]
	var power, cross float64
	for index := max(0, length-Rate/2); index < length; index++ {
		power += mid[index] * mid[index]
		cross += mid[index] * side[index]
	}
	gain := cross / max(power, 1e-12)
	probe.pcm = slices.Grow(probe.pcm[:0], length)[:length]
	for index, sample := range mid {
		probe.pcm[index] = side[index] - gain*sample
	}
	if !audible(probe.pcm) {
		return nil
	}
	count := length/hop - 1
	probe.frames = slices.Grow(probe.frames[:0], count)[:count]
	for index := range probe.frames {
		frame := &probe.frames[index]
		frame.power = spectrum(probe.pcm[index*hop:])
		frame.loudest = slices.Max(frame.power[:])
	}
	return probe.frames
}

func (engine *Engine) probeStereo(mid, side []float64, mainStart, now time.Time, styles Styles, matches *[Count]evidence) {
	if len(side) < Rate/3 || !needsLibrary(Music, styles) || now.Sub(engine.stereo.last) < 160*time.Millisecond {
		return
	}
	engine.stereo.last = now
	frames := engine.stereo.background(mid, side)
	if len(frames) == 0 {
		return
	}
	start := now.Add(-time.Duration(len(engine.stereo.pcm)) * time.Second / Rate)
	engine.audio.landmarks(frames, false)
	var background [Count]evidence
	for _, lib := range engine.libs {
		if (lib.kind == Radio || lib.kind == Music) && needsLibrary(lib.kind, styles) {
			engine.match(lib, start, now, &background)
			engine.followPrograms(lib, start, now, &background)
		}
	}
	song := matches[Music].discovery()
	if song.id == 0 {
		song = background[Music].discovery()
	}
	for _, lib := range engine.libs {
		if lib.kind == Music && song.id != 0 {
			for _, kind := range []Kind{Radio, Podcast} {
				background[kind].excludeShared(lib, song, start)
				matches[kind].excludeShared(lib, song, mainStart)
			}
		}
	}
	background[Podcast].resolveIntro(start, now)
	for _, kind := range []Kind{Radio, Podcast, Music} {
		current, extra := &matches[kind], background[kind]
		follow := current.continuation
		if extra.continuation.last.After(follow.last) {
			follow = extra.continuation
		}
		if current.discovery().id == 0 && extra.discovery().id != 0 {
			*current = extra
		}
		current.continuation = follow
	}
}
