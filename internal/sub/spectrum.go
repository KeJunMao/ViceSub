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
	var bins [window]complex128
	for index, weight := range hann {
		bins[bits.Reverse16(uint16(index))>>7] = complex(weight*pcm[index], 0)
	}
	for width := 2; width <= window; width *= 2 {
		for base := 0; base < window; base += width {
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
		value := bins[index]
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

type envelope [window / 2]float64

func (mask *envelope) decay(factor float64) {
	for bin := range mask {
		mask[bin] *= factor
	}
}

func (mask *envelope) raise(center int, level float64) {
	for bin := range mask {
		distance := max(bin-center, center-bin)
		mask[bin] = max(mask[bin], level*spread[distance])
	}
}

func peaks(pcm []float64, decay float64) []point {
	if len(pcm) < window {
		return nil
	}
	frames := make([][window / 2]float64, (len(pcm)-window)/hop+1)
	loudest := math.Inf(-1)
	for frame := range frames {
		frames[frame] = spectrum(pcm[frame*hop:])
		loudest = max(loudest, slices.Max(frames[frame][:]))
	}
	floor := loudest - 12*math.Ln10
	var average float64
	for frame := range frames {
		for bin, level := range frames[frame] {
			frames[frame][bin] = max(level, floor)
			average += frames[frame][bin]
		}
	}
	average /= float64(len(frames) * len(frames[0]))
	var baseline, mask envelope
	for bin := range baseline {
		baseline[bin] = average
	}
	candidates := make([][]int, len(frames))
	for frame := range frames {
		levels := &frames[frame]
		for bin, level := range levels {
			levels[bin] = level - baseline[bin]
			baseline[bin] += .02 * levels[bin]
		}
		var strongest [5]int
		count := 0
		for bin, level := range levels {
			if level <= mask[bin] || bin > 0 && level <= levels[bin-1] || bin+1 < len(levels) && level < levels[bin+1] {
				continue
			}
			for rank := range strongest {
				if rank == count || level > levels[strongest[rank]] {
					copy(strongest[rank+1:], strongest[rank:])
					strongest[rank] = bin
					count = min(len(strongest), count+1)
					break
				}
			}
		}
		candidates[frame] = strongest[:count]
		for _, bin := range candidates[frame] {
			mask.raise(bin, levels[bin])
		}
		mask.decay(decay)
	}
	mask = envelope{}
	points := make([]point, 0, len(frames))
	for frame := len(frames) - 1; frame >= 0; frame-- {
		start := len(points)
		for _, bin := range candidates[frame] {
			level := frames[frame][bin]
			if level >= mask[bin] {
				mask.raise(bin, level)
				points = append(points, point{frame, bin})
			}
		}
		slices.SortFunc(points[start:], func(first, second point) int { return second.bin - first.bin })
		mask.decay(decay)
	}
	slices.Reverse(points)
	return points
}

func landmarks(pcm []float64) []mark {
	return pairPeaks(peaks(pcm, .983), 3)
}

func pairPeaks(points []point, limit int) []mark {
	marks := make([]mark, 0, limit*len(points))
	for index, anchor := range points {
		paired := 0
		for _, target := range points[index+1:] {
			delay := target.frame - anchor.frame
			if delay > 62 || paired == limit {
				break
			}
			diff := target.bin - anchor.bin
			if delay < 2 || diff < -30 || diff > 30 {
				continue
			}
			hash := anchor.bin<<12 | (diff&63)<<6 | delay
			marks = append(marks, mark{uint32(hash), anchor.frame, target.frame})
			paired++
		}
	}
	return marks
}
