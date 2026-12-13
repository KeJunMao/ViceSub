package sub

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDispatchPeakIndex(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "unified.postings.")
	header := make([]byte, 128)
	copy(header, arrayHeader)
	points := []byte{30, 4, 37, 10}
	if err := os.WriteFile(prefix+"peaks.npy", append(header, points...), 0644); err != nil {
		t.Fatal(err)
	}
	for _, offsets := range [][]uint32{{0, 0, 2}, {0, 0, 3}, {0, 3, 2}, {0, 2}} {
		data := header
		for _, offset := range offsets {
			data = binary.LittleEndian.AppendUint32(data, offset)
		}
		if err := os.WriteFile(prefix+"peak-offsets.npy", data, 0644); err != nil {
			t.Fatal(err)
		}
		lib := library{kind: Police, bits: 10}
		err := lib.openPeaks(prefix, 1)
		if slices.Equal(offsets, []uint32{0, 0, 2}) {
			if err != nil || !slices.Equal(lib.referencePeaks(1), points) || lib.referencePeaks(0) != nil || lib.referencePeaks(2) != nil {
				t.Error("incorrect reference peak boundaries", err)
			}
		} else if !errors.Is(err, ErrPoliceIndex) {
			t.Error("accepted invalid reference peak offsets", offsets, err)
		}
		lib.close()
	}
}

func TestDispatchPeakSupport(t *testing.T) {
	frames := make([]spectrumFrame, 32)
	var reference []byte
	for frame := 2; frame <= 20; frame += 2 {
		bin := 40 + frame
		reference = append(reference, byte(bin), byte(frame))
		frames[frame+3].power[bin] = 8
	}
	if support := comparePeaks(reference, frames[:20], -3); support.available != 8 || !support.consistent() || support.strong() {
		t.Fatal("the prefix used future peaks or bypassed confirmation", support)
	}
	if support := comparePeaks(reference, frames, -3); !support.strong() {
		t.Fatal("missed isolated peaks at a consistent offset", support)
	}
	if comparePeaks(reference, frames, -4).consistent() {
		t.Fatal("matched peaks at the wrong time")
	}
	for frame := range frames {
		frames[frame].power[37+frame] = 8
	}
	if support := comparePeaks(reference, frames, -3); support.strong() || support.transient != 0 {
		t.Fatal("a sustained sweep passed speech verification", support)
	}
	support := peakSupport{matched: 12, available: 20, distinct: 0b111111, transient: 0b111111, local: 8}
	if support.strong() {
		t.Fatal("weak match without enough local maxima")
	}
	support.local, support.distinct = 12, 0b1111
	if support.strong() {
		t.Fatal("peaks concentrated in too few frames")
	}
}

func TestDispatchTemporalContrast(t *testing.T) {
	start := time.Unix(100, 0)
	frames := make([]spectrumFrame, 28)
	lib := library{kind: Police, peaks: make([]byte, 128), peakOffsets: []uint32{0, 0, 12}}
	for frame := 2; frame <= 24; frame += 2 {
		bin := 30 + frame
		lib.peaks = append(lib.peaks, byte(bin), byte(frame))
		frames[frame].power[bin] = 8
		frames[frame+1].power[bin+2] = 7.9
	}
	engine := Engine{audio: analyzer{frames: frames}}
	now := start.Add(frameDuration(len(frames)))
	candidate := hit{id: 1, origin: start, last: now, prior: now.Add(-frameDuration(2)), votes: 12, compact: true}
	result := evidence{best: candidate}
	engine.verifyDispatch(&lib, start, &result)
	if !result.best.tentative {
		t.Fatal("a moving tone bypassed confirmation with twelve matching pairs")
	}
	var state lock
	if err := state.advance(&lib, result, now, 0); err != nil || state.pending.id != 1 || state.Track != nil {
		t.Fatal("a single window of harmonics started a dispatch", err)
	}
	for frame := 2; frame <= 24; frame += 2 {
		frames[frame+1] = spectrumFrame{}
	}
	result = evidence{best: candidate}
	engine.verifyDispatch(&lib, start, &result)
	if result.best.tentative || !result.best.verified {
		t.Fatal("clearly separated peaks should still take the fast path")
	}
	support := peakSupport{matched: 10, isolated: 6}
	pairs := []vote{{mark: mark{hash: 30 << 12}}, {mark: mark{hash: 55 << 12}}}
	if support.precise(pairs) {
		t.Fatal("a narrow group of weak peaks passed verification")
	}
	pairs[1].hash = 140 << 12
	if !support.precise(pairs) {
		t.Fatal("lost a short match spread across the speech band")
	}
	support = peakSupport{available: 20, matched: 14, isolated: 8, dominant: 14}
	if support.clearPeaks(seedVotes) {
		t.Fatal("too few exact pairs with sparse isolated peaks bypassed confirmation")
	}
	support.isolated = 12
	if !support.clearPeaks(seedVotes) {
		t.Fatal("a short match with clear reference peaks should not need another window")
	}
}

func TestDispatchTurn(t *testing.T) {
	start := time.Unix(100, 0)
	current := Play{Track: &Track{ID: 9, Duration: 2}, Start: start}
	engine := Engine{dispatch: current}
	engine.locks[Police] = lock{Play: current, last: start.Add(time.Second)}
	if !engine.trackingDispatch(start.Add(1200*time.Millisecond)) || engine.trackingDispatch(start.Add(1450*time.Millisecond)) {
		t.Fatal("only fresh evidence should suppress discovery")
	}
	next := hit{id: 10, votes: 20, last: start.Add(1600 * time.Millisecond)}
	for _, offset := range []time.Duration{-time.Second, 0, 150 * time.Millisecond, 700 * time.Millisecond} {
		next.origin = start.Add(offset)
		if engine.dispatchCandidate(next).id != 0 {
			t.Fatal("accepted out-of-order or competing speech", offset)
		}
	}
	next.origin = start.Add(1050 * time.Millisecond)
	if candidate := engine.dispatchCandidate(next); candidate.id != 10 || !candidate.tentative {
		t.Fatal("interrupted dispatch must be confirmed by fresh audio")
	}
	next.origin = start.Add(1850 * time.Millisecond)
	next.prior, next.last = start.Add(2100*time.Millisecond), start.Add(2200*time.Millisecond)
	if candidate := engine.dispatchCandidate(next); candidate.id != 10 || candidate.tentative {
		t.Fatal("natural handoff delayed")
	}
	next.origin = start.Add(1450 * time.Millisecond)
	if candidate := engine.dispatchCandidate(next); candidate.id != 10 || candidate.tentative {
		t.Fatal("an early cutoff with strong evidence past the previous end was lost")
	}
	engine.locks[Police].Play = Play{}
	next.origin = start.Add(-time.Second)
	if engine.dispatchCandidate(next).id != 0 {
		t.Fatal("releasing the lock permitted a backwards jump")
	}
	engine.Reset()
	if engine.dispatchCandidate(next).id != 10 {
		t.Fatal("reset retained the previous turn")
	}
}

func TestDispatchDelayedEvidence(t *testing.T) {
	frames := make([]spectrumFrame, 33)
	lib := &library{kind: Police, bits: 10, cap: 4, offsets: make([]uint32, 64<<12), packed: make([]byte, 128)}
	lib.peakOffsets = []uint32{0, 0, 10}
	lib.peaks = make([]byte, 128)
	for index, frame := range []int{2, 5, 8, 11, 30} {
		for _, bin := range []int{30 + index, 50 + index} {
			frames[frame].power[bin] = 8
			lib.peaks = append(lib.peaks, byte(bin), byte(frame))
		}
	}
	for _, bin := range []int{30, 31, 50, 51} {
		hash := bin<<12 | 1<<6 | 3
		lib.offsets[hash+1]++
		lib.packed = binary.LittleEndian.AppendUint32(lib.packed, uint32(1<<10|2+3*(bin%10)))
	}
	for index := 1; index < len(lib.offsets); index++ {
		lib.offsets[index] += lib.offsets[index-1]
	}
	start := time.Unix(100, 0)
	engine := Engine{buckets: make([]byte, 1<<12)}
	search := func(length int) hit {
		engine.groups = engine.groups[:0]
		engine.audio.frames = frames[:length]
		return engine.searchSpeech(lib, start, start.Add(frameDuration(length+1))).discovery()
	}
	if search(14).id != 0 || engine.speech.id != 1 {
		t.Fatal("an incomplete phrase should only seed the next search")
	}
	if candidate := search(len(frames)); !candidate.verified || candidate.id != 1 || candidate.votes != seedVotes {
		t.Fatal("missed new evidence after the initial pairs aged out", candidate)
	}
	engine.Reset()
	if search(len(frames)).id != 0 {
		t.Fatal("the previous search survived a reset")
	}
	for _, enabled := range []bool{true, false} {
		engine.speech = hit{id: 1, origin: start}
		styles := Defaults()
		styles[Police].Enabled = enabled
		pcm := make([]float64, window)
		if !enabled {
			pcm[window-1] = 1
		}
		if _, err := engine.Step(pcm, start.Add(time.Second), styles); err != nil || engine.speech.id != 0 {
			t.Fatal("retained a candidate during silence or with dispatch disabled", err)
		}
	}
}

func TestVerifiedDispatchWithDialogue(t *testing.T) {
	lib := &library{kind: NPC, bits: 10, cap: 8, offsets: []uint32{0, 1, 2, 3, 4}, packed: make([]byte, 128)}
	now := time.Unix(20, 0)
	candidate := hit{id: 1, verified: true, votes: seedVotes, origin: now, last: now, prior: now}
	for index := range seedVotes {
		lib.packed = binary.LittleEndian.AppendUint32(lib.packed, uint32(2<<10|index))
		candidate.pairs = append(candidate.pairs, vote{mark{uint32(index), index, index + 3}, 0})
	}
	dialogue := hit{id: 2, votes: 19, origin: now.Add(-time.Second)}
	result := evidence{best: candidate}
	result.excludeShared(lib, dialogue, now)
	if result.discovery().id != candidate.id {
		t.Fatal("independent verified dispatch was discarded during dialogue")
	}
	dialogue.origin = now
	result.excludeShared(lib, dialogue, now)
	if result.discovery().id != 0 {
		t.Fatal("shared dialogue appeared as a separate dispatch")
	}
	result = evidence{best: candidate, requireConfirmation: true}
	var state lock
	if err := state.advance(&library{kind: Police}, result, now, 0); err != nil || state.pending.id != candidate.id || state.Track != nil {
		t.Fatal("verification bypassed ambiguous speech confirmation", err)
	}
	result.runner = hit{id: 3, votes: seedVotes - 1}
	if result.discovery().id != 0 {
		t.Fatal("two close candidates bypassed the lead requirement")
	}
	result.runner = hit{}
	result.best.votes--
	if result.discovery().id != 0 {
		t.Fatal("too few exact pairs supported a dispatch")
	}
}
