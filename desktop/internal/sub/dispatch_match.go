package sub

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"time"
)

const dispatchIsolatedPeaks = 8

func (lib *library) referencePeaks(id int) []byte {
	if id <= 0 || id >= len(lib.peakOffsets)-1 {
		return nil
	}
	return lib.peaks[128+2*int(lib.peakOffsets[id]) : 128+2*int(lib.peakOffsets[id+1])]
}

func (engine *Engine) trackingDispatch(now time.Time) bool {
	state := &engine.locks[Police]
	return state.Track != nil && now.Sub(state.last) < recentLimit &&
		now.Sub(state.Start)+alignmentTolerance < time.Duration(state.Track.Duration*float64(time.Second))
}

func (engine *Engine) followDispatch(lib *library, start, now time.Time, result *evidence) {
	current := engine.locks[Police].Play
	group := alignment{id: current.Track.ID, center: frameOffset(start.Sub(current.Start))}
	group.refine(lib, engine.audio.marks)
	if len(group.pairs) < dispatchVotes {
		group.refine(lib, engine.audio.extra)
	}
	result.consider(score(Police, group.id, group.pairs, start, now), current)
}

func (engine *Engine) dispatchCandidate(candidate hit) hit {
	current := engine.dispatch
	if current.Track == nil || candidate.follows(current) {
		return candidate
	}
	elapsed := candidate.origin.Sub(current.Start)
	if elapsed <= alignmentTolerance {
		return hit{}
	}
	end := current.Start.Add(time.Duration(current.Track.Duration * float64(time.Second)))
	if candidate.origin.Add(alignmentTolerance).Before(end) {
		last := engine.locks[Police].last
		if last.Sub(candidate.origin) > alignmentTolerance || candidate.last.Sub(last) < recentLimit {
			return hit{}
		}
		if candidate.votes < 12 || candidate.origin.Sub(last) < recentLimit || candidate.prior.Before(end) {
			candidate.tentative = true
		}
	}
	return candidate
}

func (engine *Engine) verifyDispatch(lib *library, start time.Time, result *evidence) {
	candidate := result.discovery()
	if candidate.id == 0 || candidate.verified || candidate.votes >= 16 || candidate.follows(engine.locks[Police].Play) {
		return
	}
	center := frameOffset(start.Sub(candidate.origin))
	support := comparePeaks(lib.referencePeaks(candidate.id), engine.audio.frames, center)
	if candidate.compact && candidate.votes < 12 && !support.consistent() {
		result.best = hit{}
	} else {
		result.best.verified = candidate.compact && support.strong()
		result.best.tentative = candidate.tentative || !support.precise(candidate.pairs) || !support.clearPeaks(candidate.votes)
	}
}

func (engine *Engine) refineDispatch(lib *library, start, now time.Time, result *evidence) {
	if result.discovery().id == 0 && result.continuation.votes < 5 {
		engine.recoverDispatch(lib, start, now, result)
	}
	primary := result.best
	engine.verifyDispatch(lib, start, result)
	if result.discovery().id == 0 && result.continuation.votes < 5 {
		if speech := engine.searchSpeech(lib, start, now); speech.discovery().id != 0 {
			if primary.id != speech.best.id && primary.votes >= dispatchVotes && speech.best.votes < 2*primary.votes {
				speech.best.tentative = true
			}
			*result = speech
		}
	}
}

func (frame *spectrumFrame) prominent(bin int) bool {
	band := &frame.power
	level := band[bin]
	if level < -15.2 || level < slices.Max(band[bin-2:bin+3]) {
		return false
	}
	neighbors := band[max(0, bin-6) : bin+7]
	var sum float64
	for _, power := range neighbors {
		sum += power
	}
	return level-sum/float64(len(neighbors)) > .92
}

type peakSupport struct {
	matched, available, local, dominant, isolated int
	distinct, transient                           uint64
}

func (support peakSupport) precise(pairs []vote) bool {
	if support.isolated >= dispatchIsolatedPeaks {
		return true
	}
	if support.isolated < 5 || support.isolated*2 < support.matched {
		return false
	}
	low, high := window/2, 0
	for _, pair := range pairs {
		source, target := pair.bins()
		low, high = min(low, source, target), max(high, source, target)
	}
	return high-low >= 80
}

func (support peakSupport) clearPeaks(votes int) bool {
	if votes < dispatchVotes && support.isolated*2 < support.available {
		return false
	}
	transients := bits.OnesCount64(support.transient)
	if support.local*5 >= support.matched*4 {
		if transients >= 8 && support.matched*6 >= support.available*5 {
			return true
		}
		if votes >= 2*seedVotes && support.matched*3 >= support.available*2 && support.dominant*10 >= support.matched*7 {
			return true
		}
	}
	return support.dominant*10 >= support.matched*9 ||
		support.dominant*5 >= support.matched*4 && transients >= 6
}

func (support peakSupport) consistent() bool {
	return support.matched >= 8 && support.matched*100 >= support.available*52 && bits.OnesCount64(support.distinct) >= 5
}

func (support peakSupport) strong() bool {
	if bits.OnesCount64(support.distinct) < 5 || bits.OnesCount64(support.transient) < 4 {
		return false
	}
	if support.matched >= 10 && support.matched*4 >= support.available*3 {
		return support.local*2 >= support.matched
	}
	return support.local*4 >= support.matched*3 && (support.matched >= 12 && support.matched*5 >= support.available*3 ||
		support.matched >= 16 && support.matched*2 >= support.available)
}

func comparePeaks(reference []byte, frames []spectrumFrame, offset int) peakSupport {
	var support peakSupport
	var bins [PolicePeakFrames]byte
	for ; len(reference) >= 2; reference = reference[2:] {
		bin, frame := int(reference[0]), int(reference[1])
		index := frame - offset
		if index >= len(frames) {
			break
		}
		if index < 0 || frame >= PolicePeakFrames || bin < 3 || bin > 235 {
			continue
		}
		support.available++
		if frames[index].prominent(bin) {
			support.matched++
			support.distinct |= 1 << frame
			level := frames[index].power[bin]
			if level >= slices.Max(frames[index].power[max(0, bin-8):bin+9]) {
				support.dominant++
			}
			if index > 0 && index+1 < len(frames) && level >= frames[index-1].power[bin] && level >= frames[index+1].power[bin] {
				support.local++
				if level > slices.Max(frames[index-1].power[bin-2:bin+3])+.3 && level > slices.Max(frames[index+1].power[bin-2:bin+3])+.3 {
					support.isolated++
				}
			}
			if bins[frame] == 0 || level > frames[index].power[bins[frame]] {
				bins[frame] = byte(bin)
			}
		}
	}
	if support.matched < 10 || support.matched*2 < support.available {
		return support
	}
	for mask := support.distinct; mask != 0; mask &= mask - 1 {
		frame := bits.TrailingZeros64(mask)
		if !(point{frame - offset, int(bins[frame])}).sustained(frames) {
			support.transient |= 1 << frame
		}
	}
	return support
}

func (analysis *analyzer) speechPeaks() []peak {
	const low, high = 16, 163
	frames := analysis.frames
	points := analysis.points[:0]
	for frame := max(1, len(frames)-PolicePeakFrames); frame < len(frames)-1; frame++ {
		band := &frames[frame].power
		var floor float64
		for _, power := range band[low:high] {
			floor += power
		}
		floor /= high - low
		var top [4]int
		count := 0
		for bin := low; bin < high; bin++ {
			level := band[bin]
			if level < floor+1.4 || level < slices.Max(band[bin-2:bin+3]) ||
				level < slices.Max(frames[frame-1].power[bin-1:bin+2]) ||
				level <= slices.Max(frames[frame+1].power[bin-1:bin+2]) {
				continue
			}
			for rank := range top {
				if rank == count || level > band[top[rank]] {
					copy(top[rank+1:], top[rank:])
					top[rank] = bin
					count = min(count+1, len(top))
					break
				}
			}
		}
		for _, bin := range top[:count] {
			points = append(points, peak{point{frame, bin}, band[bin] >= floor+2.7})
		}
	}
	return points
}

func (group *alignment) confirmSpeech(lib *library, analysis *analyzer, reference []byte) {
	var frequencies [PolicePeakFrames]uint64
	for ; len(reference) >= 2; reference = reference[2:] {
		if frame := reference[1]; frame < PolicePeakFrames {
			frequencies[frame] |= 1 << (reference[0] & 63)
		}
	}
	for _, marks := range [][]mark{analysis.marks, analysis.extra} {
		for _, query := range marks {
			first, last := query.frame+group.center, query.end+group.center
			if first < 0 || last >= PolicePeakFrames {
				continue
			}
			source, target := query.bins()
			if frequencies[first]&(1<<(source&63)) == 0 || frequencies[last]&(1<<(target&63)) == 0 {
				continue
			}
			if offset, ok := lib.lookup(query, group.id, group.center, 0); ok {
				group.add(query, offset)
			}
		}
	}
}

func (engine *Engine) searchSpeech(lib *library, start, now time.Time) evidence {
	analysis := &engine.audio
	analysis.points = analysis.speechPeaks()
	analysis.marks, analysis.extra = pairPeaks(analysis.marks[:0], analysis.extra[:0], analysis.points, 24, 16)
	first := len(engine.groups)
	engine.seedDispatch(lib)
	engine.seedPending(Police, start, now)
	if engine.speech.id != 0 && now.Sub(engine.speech.origin) < frameDuration(PolicePeakFrames) {
		engine.seed(engine.speech.id, frameOffset(start.Sub(engine.speech.origin)))
	} else {
		engine.speech = hit{}
	}
	var found evidence
	for index := first; index < len(engine.groups); index++ {
		group := &engine.groups[index]
		reference := lib.referencePeaks(group.id)
		support := comparePeaks(reference, analysis.frames, group.center)
		if support.matched < 7 || support.matched*2 < support.available {
			continue
		}
		group.confirmSpeech(lib, analysis, reference)
		if len(group.pairs) < seedVotes {
			continue
		}
		origin := start.Add(-frameDuration(group.center))
		if !support.strong() || !support.precise(group.pairs) {
			if len(group.pairs) > engine.speech.votes {
				engine.speech = hit{id: group.id, origin: origin, votes: len(group.pairs)}
			}
			continue
		}
		last := bits.Len64(support.distinct)
		prior := bits.Len64(support.distinct &^ (1 << (last - 1)))
		candidate := hit{
			id: group.id, votes: len(group.pairs), origin: origin, verified: true, pairs: group.pairs,
			tentative: support.isolated < dispatchIsolatedPeaks || !support.clearPeaks(len(group.pairs)),
			prior:     origin.Add(frameDuration(prior)), last: origin.Add(frameDuration(last)),
		}
		if now.Sub(candidate.last) <= recentLimit && now.Sub(candidate.prior) <= priorLimit {
			found.consider(engine.dispatchCandidate(candidate), engine.locks[Police].Play)
		}
	}
	return found
}

func (engine *Engine) seedDispatch(lib *library) {
	first := len(engine.groups)
	from := len(engine.audio.frames) - PolicePrefixFrames
	clear(engine.seeds[:])
	clear(engine.buckets)
	mask := uint32(1<<lib.bits - 1)
	for index := len(engine.audio.marks) - 1; index >= 0; index-- {
		query := engine.audio.marks[index]
		if query.frame < from {
			break
		}
		for data := lib.postings(query.hash); len(data) > 0; data = data[4:] {
			value := binary.LittleEndian.Uint32(data)
			offset := int(value&mask) - query.frame
			if offset+len(engine.audio.frames) > PolicePeakFrames {
				continue
			}
			id := int(value >> lib.bits)
			bucket := (id*2654435761 + offset) & (len(engine.buckets) - 1)
			count := engine.buckets[bucket]
			if count < 255 {
				engine.buckets[bucket]++
			}
			if count >= seedVotes-1 {
				engine.seed(id, offset)
				if len(engine.groups)-first >= 256 {
					return
				}
			}
		}
	}
}
