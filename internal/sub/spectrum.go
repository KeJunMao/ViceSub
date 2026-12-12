package sub

import (
	"math"
	"math/bits"
	"math/cmplx"
	"slices"
)

const (
	Rate      = 11025
	window    = 512
	hop       = 256
	Buffer    = hop * 152
	frameTime = float64(hop) / Rate
)

var hann [window]float64
var roots [window / 2]complex128
var spread [window / 2]float64

func init() {
	for index := range hann {
		hann[index] = .5 - .5*math.Cos(2*math.Pi*float64(index+1)/(window+1))
	}
	for index := range roots {
		roots[index] = cmplx.Exp(complex(0, -2*math.Pi*float64(index)/window))
		spread[index] = math.Exp(-float64(index*index) / (2 * 30 * 30))
	}
}

func spectrum(pcm []float64) [256]float64 {
	var bins [window / 2]complex128
	for index := range bins {
		even := 2 * index
		bins[bits.Reverse8(uint8(index))] = complex(hann[even]*pcm[even], hann[even+1]*pcm[even+1])
	}
	for width := 2; width <= len(bins); width *= 2 {
		for base := 0; base < len(bins); base += width {
			for index := 0; index < width/2; index++ {
				low := base + index
				high := low + width/2
				term := bins[high] * roots[index*(window/width)]
				bins[low], bins[high] = bins[low]+term, bins[low]-term
			}
		}
	}
	var power [256]float64
	for index := range power {
		packed := bins[index]
		mirror := cmplx.Conj(bins[(-index)&(len(bins)-1)])
		even, odd := (packed+mirror)*.5, (packed-mirror)*(-.5i)
		value := even + roots[index]*odd
		power[index] = math.Log(max(1e-30, real(value)*real(value)+imag(value)*imag(value)))
	}
	return power
}

func noiseBand(pcm []float64) (float64, float64) {
	power := spectrum(pcm)
	band := power[14:163]
	var level, energy float64
	for _, value := range band {
		level += value
		energy += math.Exp(value)
	}
	level /= float64(len(band))
	return level, math.Exp(level) * float64(len(band)) / energy
}

func staticBurst(pcm []float64) bool {
	const history = 12 * hop
	if len(pcm) < history {
		return false
	}
	recent := pcm[len(pcm)-history:]
	before, _ := noiseBand(recent)
	after, _ := noiseBand(recent[10*hop:])
	threshold := max(-10, before+2, after+1.3)
	for frame := 8; frame >= 4; frame-- {
		level, flatness := noiseBand(recent[frame*hop:])
		if level > threshold && flatness > .18 {
			return true
		}
	}
	return false
}

type point struct{ frame, bin int }
type mark struct {
	hash       uint32
	frame, end int
}

func (pair mark) bins() (int, int) {
	return FingerprintBins(pair.hash)
}

func FingerprintBins(hash uint32) (int, int) {
	source := int(hash >> 12 & 255)
	delta := int(hash >> 6 & 63)
	if delta >= 32 {
		delta -= 64
	}
	return source, source + delta
}

func (peak point) sustained(frames []spectrumFrame) bool {
	level := frames[peak.frame].power[peak.bin] - 1.1
	for _, delta := range [...]int{-2, -1, 1, 2} {
		neighbor := peak.frame + delta
		if neighbor < 0 || neighbor >= len(frames) {
			continue
		}
		radius := 4 * max(delta, -delta)
		band := &frames[neighbor].power
		if slices.Max(band[max(0, peak.bin-radius):min(len(band), peak.bin+radius+1)]) < level {
			return false
		}
	}
	return true
}

type envelope [window / 2]float64

func (mask *envelope) decay(factor float64) {
	for bin := range mask {
		mask[bin] *= factor
	}
}

func (mask *envelope) raise(center int, level, threshold float64) {
	mask[center] = max(mask[center], level)
	for distance := 1; distance < len(spread); distance++ {
		value := level * spread[distance]
		if value < threshold {
			break
		}
		if left := center - distance; left >= 0 {
			mask[left] = max(mask[left], value)
		}
		if right := center + distance; right < len(mask) {
			mask[right] = max(mask[right], value)
		}
	}
}

type spectrumFrame struct {
	power   [window / 2]float64
	loudest float64
}

type spectrumGrid struct {
	frames []spectrumFrame
	skip   int
}

type spectrumCache struct {
	samples []float64
	grids   [2]spectrumGrid
	phase   int
}

func (cache *spectrumCache) reset() {
	clear(cache.samples)
	cache.samples = cache.samples[:0]
	cache.phase = 0
	for index := range cache.grids {
		cache.grids[index].frames = cache.grids[index].frames[:0]
	}
}

func overlap(previous, pcm []float64) int {
	length := min(len(previous), len(pcm))
	if length < window {
		return 0
	}
	anchor := 0
	for anchor < length-1 && pcm[anchor] == 0 {
		anchor++
	}
	shift := slices.Index(previous[anchor:], pcm[anchor])
	if shift < 0 {
		return 0
	}
	shared := len(previous) - shift
	if shared > length || !slices.Equal(previous[shift:], pcm[:shared]) {
		return 0
	}
	return shared
}

func (cache *spectrumCache) update(pcm []float64, alternate bool) spectrumGrid {
	shared := overlap(cache.samples, pcm)
	shift := len(cache.samples) - shared
	for index := range cache.grids {
		grid := &cache.grids[index]
		if shared < window {
			grid.skip = min(index*hop/len(cache.grids), len(pcm))
			grid.frames = grid.frames[:0]
			continue
		}
		skip := (grid.skip - shift) & (hop - 1)
		drop := min(len(grid.frames), (shift+skip-grid.skip)/hop)
		grid.frames = grid.frames[:copy(grid.frames, grid.frames[drop:])]
		grid.skip = skip
	}
	cache.samples = append(cache.samples[:0], pcm...)
	grid := &cache.grids[cache.phase]
	if alternate {
		cache.phase = (cache.phase + 1) % len(cache.grids)
	}
	pcm = pcm[grid.skip:]
	count := max(0, len(pcm)/hop-1)
	reused := len(grid.frames)
	grid.frames = slices.Grow(grid.frames, count-reused)[:count]
	for frame := reused; frame < count; frame++ {
		entry := &grid.frames[frame]
		entry.power = spectrum(pcm[frame*hop:])
		entry.loudest = slices.Max(entry.power[:])
	}
	return *grid
}

type peakFrame struct {
	bins   [5]int
	levels [5]float64
	count  int
}

type peak struct {
	point
	strong bool
}

type analyzer struct {
	frames     []spectrumFrame
	candidates []peakFrame
	points     []peak
	marks      []mark
	extra      []mark
	recovery   []mark
}

func (analysis *analyzer) peaks(frames []spectrumFrame, decay, threshold float64) []peak {
	if len(frames) == 0 {
		return analysis.points[:0]
	}
	loudest := math.Inf(-1)
	for frame := range frames {
		loudest = max(loudest, frames[frame].loudest)
	}
	floor := loudest - 12*math.Ln10
	var average float64
	for frame := range frames {
		for _, level := range &frames[frame].power {
			average += max(level, floor)
		}
	}
	average /= float64(len(frames) * len(frames[0].power))
	if loudest-average < 5 {
		decay = min(decay, .95)
	}
	var baseline, mask envelope
	for bin := range baseline {
		baseline[bin] = average
	}
	analysis.candidates = slices.Grow(analysis.candidates[:0], len(frames))[:len(frames)]
	for frame := range frames {
		var levels envelope
		for bin, level := range &frames[frame].power {
			levels[bin] = max(level, floor) - baseline[bin]
			baseline[bin] += .02 * levels[bin]
		}
		strongest := &analysis.candidates[frame]
		strongest.count = 0
		for bin, level := range &levels {
			if level < threshold || level <= mask[bin] || bin > 0 && level <= levels[bin-1] || bin+1 < len(levels) && level < levels[bin+1] {
				continue
			}
			for rank := range strongest.bins {
				if rank == strongest.count || level > levels[strongest.bins[rank]] {
					copy(strongest.bins[rank+1:], strongest.bins[rank:])
					strongest.bins[rank] = bin
					strongest.count = min(len(strongest.bins), strongest.count+1)
					break
				}
			}
		}
		for rank, bin := range strongest.bins[:strongest.count] {
			strongest.levels[rank] = levels[bin]
			mask.raise(bin, levels[bin], threshold)
		}
		mask.decay(decay)
	}
	mask = envelope{}
	points := analysis.points[:0]
	for frame := len(frames) - 1; frame >= 0; frame-- {
		start := len(points)
		strongest := &analysis.candidates[frame]
		for rank, bin := range strongest.bins[:strongest.count] {
			level := strongest.levels[rank]
			if level >= mask[bin] {
				mask.raise(bin, level, threshold)
				points = append(points, peak{point{frame, bin}, level >= 4*math.Ln2})
			}
		}
		slices.SortFunc(points[start:], func(first, second peak) int { return second.bin - first.bin })
		mask.decay(decay)
	}
	slices.Reverse(points)
	return points
}

func (analysis *analyzer) landmarks(frames []spectrumFrame, probe bool) {
	analysis.frames = frames
	analysis.recovery = analysis.recovery[:0]
	analysis.extra = analysis.extra[:0]
	if probe {
		analysis.points = analysis.peaks(frames, .95, math.Ln10)
		analysis.marks, _ = pairPeaks(analysis.marks[:0], nil, analysis.points, 6, 0)
		return
	}
	analysis.points = analysis.peaks(frames, .983, math.Ln10)
	strong := 0
	for _, point := range analysis.points {
		if point.strong {
			strong++
		}
	}
	primary := max(2, len(frames)/max(1, strong))
	if strong*5 < len(frames) {
		primary = 10
	}
	analysis.marks, analysis.extra = pairPeaks(analysis.marks[:0], analysis.extra, analysis.points, 10, primary)
}

func (analysis *analyzer) recoveryPairs() []mark {
	if len(analysis.recovery) == 0 {
		analysis.points = analysis.peaks(analysis.frames, .90, 2)
		analysis.recovery, _ = pairPeaks(analysis.recovery, nil, analysis.points, 24, 0)
	}
	return analysis.recovery
}

const transientFrames = 36

func (analysis *analyzer) transients() []peak {
	frames := analysis.frames
	peaks := analysis.points[:0]
	for frame := max(0, len(frames)-transientFrames); frame < len(frames); frame++ {
		band := &frames[frame].power
		var floor float64
		for _, level := range band {
			floor += level
		}
		floor /= float64(len(band))
		for bin := 2; bin < len(band)-2; bin++ {
			level := band[bin]
			if level < floor+2.1 || level < band[bin-1] || level <= band[bin+1] || level < band[bin-2] || level <= band[bin+2] {
				continue
			}
			if frame > 0 && level <= slices.Max(frames[frame-1].power[bin-2:bin+3]) ||
				frame+1 < len(frames) && level < slices.Max(frames[frame+1].power[bin-2:bin+3]) {
				continue
			}
			current := point{frame, bin}
			if !current.sustained(frames) {
				peaks = append(peaks, peak{current, level >= floor+2.5})
			}
		}
	}
	return peaks
}

func pairPeaks(marks, extra []mark, points []peak, limit, primary int) ([]mark, []mark) {
	for index, anchor := range points {
		paired := 0
		for _, target := range points[index+1:] {
			delay := target.frame - anchor.frame
			if delay > 62 || paired == limit {
				break
			}
			diff := target.bin - anchor.bin
			if delay < 2 || diff < -30 || diff > 30 || anchor.bin == 0 && target.bin == 0 {
				continue
			}
			paired++
			hash := anchor.bin<<12 | (diff&63)<<6 | delay
			pair := mark{uint32(hash), anchor.frame, target.frame}
			if primary == 0 || paired <= primary && (anchor.strong || target.strong) {
				marks = append(marks, pair)
			} else {
				extra = append(extra, pair)
			}
		}
	}
	return marks, extra
}
