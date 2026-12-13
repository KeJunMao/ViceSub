package sub

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestTiming(t *testing.T) {
	now := time.Now()
	styles := Defaults()
	track := &Track{Duration: 4, Cues: []Cue{{0, 1, "one", "一", ""}, {1, 2, "two", "二", ""}, {2, 3, "three", "三", ""}}}
	play := Play{track, now}
	plays := Plays{Radio: play, Podcast: play, Music: play}
	cards := plays.View(now.Add(1100*time.Millisecond), styles)
	if cards[Radio].Lines[1] != "" || cards[Podcast].Lines[1] != "二" || cards[Music].Lines != [3]string{"一\none", "二\ntwo", "三\nthree"} || cards[Music].Shift <= 0 {
		t.Fatal(cards)
	}
	if plays.View(now.Add(time.Second), styles)[Podcast].Opacity != 1 || plays.View(now.Add(2950*time.Millisecond), styles)[Podcast].Opacity >= 1 {
		t.Fatal("adjacent phrases should stay visible until the final fade")
	}
	styles[Podcast].Enabled = false
	styles[Radio].Offset = 300
	if plays.View(now.Add(1100*time.Millisecond), styles)[Radio].Lines[1] != "一" {
		t.Fatal("delay")
	}
	if plays.View(now.Add(3300*time.Millisecond), styles)[Radio] != (Card{}) || plays.View(now.Add(4*time.Second), styles) != (Cards{}) {
		t.Fatal("overrun")
	}
	state := lock{Play: play, last: now}
	lib := &library{kind: Radio}
	state.advance(lib, evidence{}, now.Add(900*time.Millisecond), 0)
	if state.Track == nil {
		t.Fatal("noise dropout")
	}
	state.advance(lib, evidence{}, now.Add(1300*time.Millisecond), 0)
	if state.Track != nil {
		t.Fatal("stale subtitle")
	}
}

func TestLyricBreaks(t *testing.T) {
	start := time.Unix(10, 0)
	track := &Track{Title: "Night Ride", Duration: 60, Cues: []Cue{
		{Start: 12, End: 15, Source: "one", Chinese: "一"},
		{Start: 16, End: 18, Source: "two", Chinese: "二"},
		{Start: 49, End: 52, Source: "three", Chinese: "三"},
	}}
	plays := Plays{Music: {Track: track, Start: start}}
	styles := Defaults()
	view := func(seconds int) Card {
		return plays.View(start.Add(time.Duration(seconds)*time.Second), styles)[Music]
	}
	if intro := view(2); intro.Lines != [3]string{"Night Ride", "一\none", ""} || intro != view(11) || intro.Opacity >= view(12).Opacity {
		t.Fatal(intro)
	}
	if view(12).Lines[1] != "一\none" || view(15).Lines[1] != "一\none" || view(16).Lines[1] != "二\ntwo" {
		t.Fatal("short gap interrupted the lyrics")
	}
	if gap := view(29); gap.Lines != view(17).Lines || gap != view(48) || gap.Opacity <= 0 || gap.Opacity >= view(17).Opacity || gap.Shift != 0 {
		t.Fatal(gap)
	}
	if view(49).Shift <= 0 || view(50).Shift != 0 {
		t.Fatal("lyrics should scroll when singing resumes")
	}
	last := view(51)
	if before := plays.View(start.Add(51950*time.Millisecond), styles)[Music]; before != last {
		t.Fatal("last lyric faded before the outro", before)
	}
	outro := view(52)
	if outro.Lines != last.Lines || outro.Opacity != view(29).Opacity || outro != view(59) || view(60) != (Card{}) {
		t.Fatal("outro should hold the last lyrics until the track ends", outro)
	}
	if fade := plays.View(start.Add(59950*time.Millisecond), styles)[Music]; fade.Lines != last.Lines || fade.Opacity <= 0 || fade.Opacity >= outro.Opacity {
		t.Fatal("lyrics should fade at the track end", fade)
	}
	styles[Music].Offset = 1000
	styles[Music].Language = "原文"
	if view(49).Lines != [3]string{"one", "two", "three"} || view(50).Lines[1] != "three" {
		t.Fatal("offset or language")
	}
	if view(53).Lines[1] != "three" || view(60) != view(53) || view(61) != (Card{}) {
		t.Fatal("offset did not apply to the outro")
	}
	styles[Music].Enabled = false
	if view(20) != (Card{}) || view(55) != (Card{}) {
		t.Fatal("disabled lyrics")
	}
}

func TestBroadcastConfirmation(t *testing.T) {
	now := time.Unix(100, 0)
	lib := &library{kind: Radio}
	var state lock
	first := hit{id: 8, votes: 26, origin: now.Add(-time.Second), prior: now.Add(-80 * time.Millisecond), last: now}
	for _, elapsed := range []time.Duration{0, 190 * time.Millisecond} {
		state.advance(lib, evidence{best: first}, now.Add(elapsed), 0)
		if state.Track != nil || state.pending.origin != first.origin {
			t.Fatal("same evidence cannot confirm itself")
		}
	}
	jump := first
	jump.origin = now.Add(-3 * time.Second)
	jump.last = now.Add(320 * time.Millisecond)
	jump.prior = now.Add(240 * time.Millisecond)
	state.advance(lib, evidence{best: jump}, jump.last, 0)
	if state.Track != nil || state.pending.origin != jump.origin {
		t.Fatal("different position cannot confirm the same track")
	}
	state.Play = Play{Track: &Track{ID: first.id, Duration: 60}, Start: first.origin}
	state.last = now
	state.advance(lib, evidence{best: hit{id: 22, votes: 12, last: jump.last}}, jump.last, 0)
	if state.Track == nil || state.Track.ID != first.id {
		t.Fatal("one different candidate interrupted the current subtitle")
	}
	if (evidence{best: first, runner: hit{id: 10, votes: 20}}).discovery().id != 0 {
		t.Fatal("ambiguous candidates")
	}
}

func TestPendingEvidence(t *testing.T) {
	now := time.Unix(100, 0)
	lib := &library{kind: Music}
	weak := hit{id: 7, votes: 6, origin: now.Add(-time.Second), last: now, prior: now.Add(-90 * time.Millisecond), pairs: []vote{{}}}
	var state lock
	state.advance(lib, evidence{best: weak, runner: hit{id: 8, votes: 5}}, now, 0)
	if state.pending.id != 0 {
		t.Fatal("ambiguous signal started confirmation")
	}
	state.advance(lib, evidence{best: weak}, now, 0)
	if state.Track != nil || state.pending.id != weak.id || state.pending.pairs != nil {
		t.Fatal("weak evidence should only retain timing for confirmation")
	}
	strong := weak
	strong.votes = 18
	state.advance(lib, evidence{best: strong}, now.Add(200*time.Millisecond), 0)
	if state.Track != nil {
		t.Fatal("reprocessing the same audio confirmed a pending match")
	}
	state.advance(lib, evidence{}, now.Add(pendingLimit+time.Millisecond), 0)
	if state.pending.id != 0 {
		t.Fatal("stale pending evidence")
	}
}

func TestSharedPodcastIntro(t *testing.T) {
	start := time.Unix(10, 0)
	var pairs []vote
	for index := range 144 {
		frame := index / 2
		pairs = append(pairs, vote{mark{uint32(index+1) << 12, frame, frame + 3}, 5})
	}
	now := start.Add(frameDuration(76))
	result := evidence{best: score(Podcast, 1, pairs, start, now), runner: hit{id: 2, votes: 112, pairs: pairs[:112]}}
	if result.discovery().id != 0 {
		t.Fatal("expected the shared intro to obscure the lead")
	}
	stale := result
	stale.runner.pairs = pairs[32:]
	stale.resolveIntro(start, now)
	if stale.discovery().id != 0 {
		t.Fatal("old distinct evidence broke a current tie")
	}
	result.resolveIntro(start, now)
	if result.discovery().id != 1 {
		t.Fatal("missed a distinct recent segment after the common intro")
	}
}

func TestChannelEvidenceUsesReferenceIndex(t *testing.T) {
	start := time.Unix(10, 0)
	lib := &library{kind: Music, cap: 240, bits: 15, offsets: make([]uint32, 13), packed: make([]byte, 128+12*4)}
	song := hit{id: 10, votes: 9, origin: start.Add(-frameDuration(100))}
	broadcast := hit{id: 11, votes: 12}
	for index := range 12 {
		lib.offsets[index+1] = uint32(index + 1)
		binary.LittleEndian.PutUint32(lib.packed[128+4*index:], uint32(song.id<<lib.bits|(index+100)))
		broadcast.pairs = append(broadcast.pairs, vote{mark{uint32(index), index, index + 4}, 50})
	}
	result := evidence{best: broadcast, continuation: broadcast}
	result.excludeShared(lib, song, start)
	if result.best.id != 0 || result.continuation.id != 0 {
		t.Fatal("extra queries promoted the same song to an independent broadcast")
	}
	result.best = broadcast
	song.origin = song.origin.Add(time.Second)
	result.excludeShared(lib, song, start)
	if result.best.id != broadcast.id {
		t.Fatal("unrelated playback positions were treated as shared evidence")
	}
}

func TestIndexedEvidence(t *testing.T) {
	engine := &Engine{buckets: make([]byte, 1<<12)}
	const count = 13
	lib := &library{kind: Radio, cap: 240, bits: 19, packed: make([]byte, 128+count*4), offsets: make([]uint32, (count<<12)+9)}
	var marks []mark
	for index := range count {
		hash := uint32((index+1)<<12 | 7)
		frame := 3 * index
		marks = append(marks, mark{hash, frame, frame + 7})
		lib.offsets[hash], lib.offsets[hash+1] = uint32(index), uint32(index+1)
		binary.LittleEndian.PutUint32(lib.packed[128+4*index:], uint32(51<<19|(frame+100+index%2)))
	}
	start := time.Unix(10, 0)
	probe := func(query []mark, frames int) hit {
		var results [Count]evidence
		engine.groups = engine.groups[:0]
		engine.audio.marks = query
		engine.match(lib, start, start.Add(frameDuration(frames)), &results)
		return results[Radio].discovery()
	}
	if match := probe(marks, 46); match.votes != count || match.id != 51 {
		t.Fatal("failed to combine adjacent offsets", match)
	}
	if probe(marks, 76).id != 0 {
		t.Fatal("stale endpoints identified a broadcast")
	}
	var repeated []mark
	for range 5 {
		repeated = append(repeated, marks[:7]...)
	}
	if probe(repeated, 28).id != 0 {
		t.Fatal("repeated hashes inflated a weak candidate")
	}
	engine.buckets = make([]byte, 1)
	if probe(repeated, 28).id != 0 || probe(append(repeated, marks...), 46).votes != count {
		t.Fatal("bucket collisions changed the exact vote count")
	}
	engine.audio.extra = marks
	if match := probe([]mark{marks[0], marks[4], marks[9], marks[12]}, 46); match.id != 51 || match.votes != count {
		t.Fatal("additional pairs failed to confirm a weak alignment", match)
	}
	if probe(marks[:5], 46).id != 0 {
		t.Fatal("stale evidence triggered an extended search")
	}
}

func TestDispatchOverlappingSpeech(t *testing.T) {
	now := time.Unix(100, 0)
	dispatch := hit{id: 2, votes: 17, origin: now.Add(-time.Second), last: now, prior: now.Add(-time.Millisecond * 80)}
	for index := range dispatch.votes {
		dispatch.pairs = append(dispatch.pairs, vote{mark: mark{hash: uint32(index), frame: index, end: index + 4}})
	}
	speech := hit{id: 9, votes: 8, origin: dispatch.origin, pairs: dispatch.pairs[:8]}
	result := evidence{best: dispatch, requireConfirmation: dispatch.overlapsSpeech(speech)}
	var state lock
	if !result.requireConfirmation {
		t.Fatal("shared fingerprints did not require confirmation")
	}
	if err := state.advance(&library{kind: Police}, result, now, 0); err != nil || state.Track != nil || state.pending.id != dispatch.id {
		t.Fatal("ambiguous dispatch bypassed confirmation")
	}
	speech.origin = speech.origin.Add(time.Second)
	if dispatch.overlapsSpeech(speech) {
		t.Fatal("different origins are independent")
	}
	speech.origin = dispatch.origin
	speech.pairs = []vote{{mark: mark{hash: 42, frame: 7, end: 13}}}
	if dispatch.overlapsSpeech(speech) {
		t.Fatal("unrelated simultaneous speech delayed a dispatch")
	}
}

func TestCompactDispatch(t *testing.T) {
	start := time.Unix(100, 0)
	now := start.Add(frameDuration(18))
	var pairs []vote
	for index := range dispatchVotes {
		frame := index * 2
		hash := uint32((32+index*4)<<12 | 3<<6 | 5)
		pairs = append(pairs, vote{mark{hash, frame, frame + 5}, 0})
	}
	match := func(kind Kind, pairs []vote, runner int) hit {
		return (evidence{best: score(kind, 1, pairs, start, now), runner: hit{id: 2, votes: runner}}).discovery()
	}
	if got := match(Police, pairs, 0); !got.compact || got.id != 1 {
		t.Fatal("missed an aligned short dispatch", got)
	}
	if match(NPC, pairs, 0).id != 0 || match(Police, pairs, 5).id != 0 {
		t.Fatal("short dispatch bypassed channel or lead requirements")
	}
	drift := slices.Clone(pairs)
	drift[0].offset++
	if match(Police, drift, 0).id != 0 {
		t.Fatal("offset outlier supported a short dispatch")
	}
	sweep := slices.Clone(pairs)
	for index := range sweep {
		sweep[index].hash = uint32((32+index)<<12 | 1<<6 | 5)
	}
	if match(Police, sweep, 0).id != 0 {
		t.Fatal("narrow sweep identified a dispatch")
	}
	now = now.Add(recentLimit)
	if match(Police, pairs, 0).id != 0 {
		t.Fatal("stale compact match")
	}
}

func TestSharedSpeechBeforeNPCLock(t *testing.T) {
	lib := &library{kind: NPC, bits: 10, cap: 8, offsets: make([]uint32, 7), packed: make([]byte, 128+6*4)}
	candidate := hit{id: 10, votes: 6, compact: true}
	for index := range candidate.votes {
		lib.offsets[index+1] = uint32(index + 1)
		binary.LittleEndian.PutUint32(lib.packed[128+index*4:], uint32(7<<10|index))
		candidate.pairs = append(candidate.pairs, vote{mark{uint32(index), index, index + 4}, 0})
	}
	engine := Engine{libs: []*library{lib}}
	var matches [Count]evidence
	matches[Police].best = candidate
	engine.filterChannels(&matches, time.Time{})
	if matches[Police].best.id != 0 {
		t.Fatal("shared NPC speech triggered a report before NPC confirmation")
	}
	for index := range 3 {
		candidate.pairs[index].offset = 20
	}
	matches[Police].best = candidate
	engine.filterChannels(&matches, time.Time{})
	if matches[Police].best.id != candidate.id {
		t.Fatal("unrelated positions combined into a majority")
	}
}

func TestDispatchRejectsSustainedSweep(t *testing.T) {
	frames := make([]spectrumFrame, 24)
	for frame := range frames {
		frames[frame].power[40+frame] = 6
	}
	var sweep, speech hit
	for frame := 2; frame <= 14; frame += 2 {
		hash := uint32((40+frame)<<12 | 2<<6 | 2)
		sweep.pairs = append(sweep.pairs, vote{mark: mark{hash, frame, frame + 2}})
	}
	analysis := analyzer{frames: frames}
	if sweep.hasTransientPeaks(frames) || len(analysis.transients()) != 0 {
		t.Fatal("a continuous sweep supplied independent speech peaks")
	}
	for frame := 2; frame <= 14; frame += 4 {
		frames[frame].power[100] = 5
		if frame > 2 {
			speech.pairs = append(speech.pairs, vote{mark: mark{100<<12 | 4, frame - 4, frame}})
		}
	}
	if !speech.hasTransientPeaks(frames) || len(analysis.transients()) != 4 {
		t.Fatal("transient peaks masked by a louder sweep")
	}
}

func TestSpectrumCache(t *testing.T) {
	var cache spectrumCache
	stream := mixedAudio(Buffer*2, .02, 9)
	check := func(pcm []float64, skip int) {
		t.Helper()
		grid := cache.update(pcm, true)
		if grid.skip != skip || len(grid.frames) != max(0, (len(pcm)-skip)/hop-1) {
			t.Fatalf("got skip %d and %d frames for %d samples, want skip %d", grid.skip, len(grid.frames), len(pcm), skip)
		}
		for index := range grid.frames {
			if grid.frames[index].power != spectrum(pcm[skip+index*hop:]) {
				t.Fatalf("stale spectrum at frame %d", index)
			}
		}
	}
	for index, end := range []int{window, 19*hop + 7, 40 * hop, Buffer, Buffer + 992, Buffer + 1488, Buffer + 3527} {
		start := max(0, end-Buffer)
		check(stream[start:end], (index%2*hop/2-start)&(hop-1))
	}
	stream[4000] += 1
	check(stream[3527:Buffer+3527], hop/2)
	cache.reset()
	check(stream[3527:Buffer+3527], 0)
}

func TestRealSpectrum(t *testing.T) {
	pcm := mixedAudio(window, .04, 27)
	for bin, power := range spectrum(pcm) {
		var cosine, sine float64
		for index, sample := range pcm {
			sin, cos := math.Sincos(2 * math.Pi * float64(index*bin) / window)
			cosine += sample * hann[index] * cos
			sine += sample * hann[index] * sin
		}
		want := math.Log(max(1e-30, cosine*cosine+sine*sine))
		if math.IsNaN(power) || math.Abs(power-want) > 1e-9 {
			t.Fatalf("bin %d power %v, direct transform %v", bin, power, want)
		}
	}
}

func TestPairPriority(t *testing.T) {
	points := []peak{{point{0, 50}, false}, {point{2, 55}, false}, {point{4, 51}, true}, {point{6, 52}, true}}
	primary, extra := pairPeaks(nil, nil, points, 10, 2)
	if len(primary) != 4 || len(extra) != 2 || primary[0].end != 4 || extra[0].end != 2 || extra[1].end != 6 {
		t.Fatal("weak or distant pairs should be reserved for refinement", primary, extra)
	}
	all, skipped := pairPeaks(nil, nil, points, 10, 0)
	if len(skipped) != 0 || len(all) != len(primary)+len(extra) {
		t.Fatal("lost pairs between search stages")
	}
	steady := []peak{{point{0, 0}, true}, {point{3, 0}, true}, {point{6, 0}, true}}
	if marks, _ := pairPeaks(nil, nil, steady, 10, 0); len(marks) != 0 {
		t.Fatal("changes in DC level created fingerprints")
	}
}

func TestFingerprintFormat(t *testing.T) {
	pcm := make([]float64, hop*18)
	for _, peak := range []point{{3, 80}, {8, 69}, {13, 91}} {
		for index, weight := range hann {
			pcm[peak.frame*hop+index] = weight * .1 * math.Cos(float64(peak.bin*index)*2*math.Pi/window)
		}
	}
	var cache spectrumCache
	var analysis analyzer
	grid := cache.update(pcm, false)
	analysis.landmarks(grid.frames, false)
	for _, mark := range analysis.marks {
		if mark.frame == 3 && mark.hash == 80<<12|53<<6|5 {
			return
		}
	}
	t.Fatal("missing signed frequency delta")
}

func synth(lib *library, id, start int) []float64 {
	return synthClips(lib, []int{id}, start)[id]
}

func synthClips(lib *library, ids []int, start int) map[int][]float64 {
	selected := make([]bool, slices.Max(ids)+1)
	points := make(map[int]map[point]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
		points[id] = make(map[point]bool)
	}
	for hash := 0; hash < len(lib.offsets)-1; hash++ {
		for pos := lib.offsets[hash]; pos < lib.offsets[hash+1]; pos++ {
			value := int(binary.LittleEndian.Uint32(lib.packed[128+4*pos:]))
			id := value >> lib.bits
			if id >= len(selected) || !selected[id] {
				continue
			}
			frame := value&((1<<lib.bits)-1) - start
			bin := hash >> 12
			points[id][point{frame, bin}] = true
			points[id][point{frame + hash%64, bin + ((hash>>6+32)%64 - 32)}] = true
		}
	}
	clips := make(map[int][]float64, len(ids))
	for id, peaks := range points {
		clips[id] = synthPeaks(peaks)
	}
	return clips
}

func synthPeaks(points map[point]bool) []float64 {
	pcm := make([]float64, Buffer)
	noise := rand.New(rand.NewPCG(13, 7))
	for index := range pcm {
		pcm[index] = .002 * noise.NormFloat64()
	}
	ordered := make([]point, 0, len(points))
	for peak := range points {
		if peak.frame >= 0 && peak.frame*hop+window <= len(pcm) {
			ordered = append(ordered, peak)
		}
	}
	slices.SortFunc(ordered, func(first, second point) int {
		if first.frame != second.frame {
			return first.frame - second.frame
		}
		return first.bin - second.bin
	})
	for _, peak := range ordered {
		for index, weight := range hann {
			pcm[peak.frame*hop+index] += weight * .08 * math.Cos(float64(peak.bin*index)*2*math.Pi/window)
		}
	}
	return pcm
}

func originalEngine(t testing.TB) *Engine {
	t.Helper()
	root := os.Getenv("VICESUB_TEST_DB")
	if root == "" {
		t.Skip("local database test")
	}
	dirs := map[string]string{}
	for _, id := range []string{"radio", "npc", "music", "police"} {
		dirs[id] = filepath.Join(root, id)
	}
	engine, err := Open(dirs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)
	return engine
}

func TestStaticBurst(t *testing.T) {
	random := rand.New(rand.NewPCG(31, 11))
	noise := make([]float64, 12*hop)
	tone := make([]float64, len(noise))
	steady := make([]float64, len(noise))
	for index := range steady {
		steady[index] = .04 * random.NormFloat64()
		if index >= 5*hop && index < 9*hop {
			noise[index] = steady[index]
			tone[index] = .1 * math.Sin(2*math.Pi*1700*float64(index)/Rate)
		}
	}
	if !staticBurst(noise) || staticBurst(steady) || staticBurst(tone) || staticBurst(nil) {
		t.Fatal("expected only the broadband transient to start a second search")
	}
	var engine Engine
	stamp := time.Unix(100, 0)
	engine.Step(make([]float64, len(noise)), stamp.Add(-180*time.Millisecond), Defaults())
	engine.Step(noise, stamp, Defaults())
	if engine.burst.IsZero() || engine.AnalysisInterval(Defaults()) != 45*time.Millisecond {
		t.Fatal("missed the burst after silence")
	}
	engine.Step(steady, stamp.Add(1500*time.Millisecond), Defaults())
	if !engine.burst.IsZero() || engine.AnalysisInterval(Defaults()) != 90*time.Millisecond {
		t.Fatal("kept searching after the burst")
	}
	engine.Step(noise, stamp.Add(2*time.Second), Defaults())
	styles := Defaults()
	styles[Police].Enabled = false
	engine.Step(noise, stamp.Add(2100*time.Millisecond), styles)
	if !engine.burst.IsZero() || engine.AnalysisInterval(styles) != 185*time.Millisecond {
		t.Fatal("retained a burst after disabling police radio")
	}
}

func TestAmbientAudio(t *testing.T) {
	engine := originalEngine(t)
	for scenario, label := range []string{"idle", "traffic", "wind", "chimes", "pulses", "sweep", "radio static and beeps"} {
		engine.Reset()
		random := rand.New(rand.NewPCG(123, uint64(scenario)))
		pcm := make([]float64, Rate*8)
		var phase, gust float64
		for index := range pcm {
			elapsed := float64(index) / Rate
			noise := random.NormFloat64()
			gust = .96*gust + .04*noise
			phase += 2 * math.Pi * (83 + 21*math.Sin(4*elapsed)) / Rate
			switch scenario {
			case 0:
				pcm[index] = .07*math.Sin(phase) + .03*math.Sin(phase*3) + .02*math.Sin(phase*5) + .004*gust
			case 1:
				for harmonic := 1; harmonic <= 18; harmonic++ {
					pcm[index] += math.Sin(phase*float64(harmonic)) * .08 / float64(harmonic)
				}
				pcm[index] += .04*gust + .001*noise
			case 2:
				pcm[index] = gust * (.15 + .1*math.Sin(elapsed*3))
			case 3:
				pcm[index] = .04 * (math.Sin(2*math.Pi*440*elapsed) + math.Sin(2*math.Pi*660*elapsed) + math.Sin(2*math.Pi*880*elapsed))
			case 4:
				pcm[index] = .03*gust + .2*noise*math.Exp(-45*math.Mod(elapsed, .27))
			case 5:
				pcm[index] = .12 * math.Sin(phase*10)
			case 6:
				pcm[index] = .02*math.Sin(phase) + .001*noise
				part := math.Mod(elapsed, 1.7)
				if part > .4 && part < .51 {
					pcm[index] += .06 * noise
				} else if part > .6 && part < .78 {
					pcm[index] += .06 * math.Sin(2*math.Pi*1400*elapsed)
				}
			}
		}
		var locks, visible [Count]int
		triggered := false
		steps := 0
		for length := Rate / 3; length <= len(pcm); length += int(engine.AnalysisInterval(Defaults()) * Rate / time.Second) {
			now := time.Unix(100, 0).Add(time.Duration(float64(length) / Rate * 1e9))
			plays, err := engine.Step(pcm[max(0, length-Buffer):length], now, Defaults())
			if err != nil {
				t.Fatal(err)
			}
			triggered = triggered || !engine.burst.IsZero()
			cards := plays.View(now, Defaults())
			for kind, play := range plays {
				if play.Track != nil {
					locks[kind]++
				}
				if cards[kind].Lines[1] != "" {
					visible[kind]++
				}
			}
			steps++
		}
		t.Log(label, steps, "checks, locks", locks, "visible", visible)
		if locks != [Count]int{} {
			t.Error("ambient audio triggered a match", label)
		}
		if scenario == 6 && !triggered {
			t.Error("static did not exercise the secondary search")
		}
	}
}

func TestOriginalIndex(t *testing.T) {
	engine := originalEngine(t)
	var err error
	for _, lib := range engine.libs {
		cases := map[Kind]int{lib.kind: 51}
		if lib.kind == Radio {
			cases[Podcast] = 1
		}
		for kind, id := range cases {
			engine.Reset()
			start := 0
			if kind == Music {
				start = 800
			}
			pcm := synth(lib, id, start)
			now := time.Now()
			var plays Plays
			var stamp time.Time
			var recognized time.Duration
			for length := hop * 16; length <= Buffer; length += hop * 8 {
				stamp = now.Add(frameDuration(length / hop))
				plays, err = engine.Step(pcm[:length], stamp, Defaults())
				if err != nil {
					t.Fatal(err)
				}
				for channel, play := range plays {
					if play.Track != nil && (Kind(channel) != kind || play.Track.ID != id) {
						t.Fatalf("%s triggered %s track %d", Names[kind], Names[channel], play.Track.ID)
					}
				}
				if recognized == 0 && plays[kind].Track != nil {
					recognized = stamp.Sub(now)
				}
				if recognized > 0 && plays[kind].Track == nil {
					t.Fatal("dropped confirmed track", Names[kind], stamp.Sub(now))
				}
			}
			t.Log(Names[kind], "first lock", recognized, "processing", time.Since(now))
			if plays[kind].Track == nil || plays[kind].Track.ID != id {
				t.Errorf("no match for %s, got %v", Names[kind], plays)
				continue
			}
			if len(plays[kind].Track.Cues) == 0 {
				t.Errorf("no cues for %s", Names[kind])
			}
			if math.Abs(stamp.Sub(plays[kind].Start).Seconds()-float64(Buffer+start*hop)/Rate) > .08 {
				t.Error("time drift")
			}
			clear(pcm)
			if reset, _ := engine.Step(pcm, now, Defaults()); reset != (Plays{}) {
				t.Fatal("silence")
			}
		}
	}
	engine.Reset()
	random := rand.New(rand.NewPCG(1, 2))
	pcm := make([]float64, Buffer)
	for range 8 {
		for index := range pcm {
			pcm[index] = random.NormFloat64() * .05
		}
		if play, err := engine.Step(pcm, time.Now(), Defaults()); err != nil || play != (Plays{}) {
			t.Fatal("noise", play, err)
		}
	}
}

func TestBroadcastChanges(t *testing.T) {
	engine := originalEngine(t)
	var radio *library
	for _, lib := range engine.libs {
		if lib.kind == Radio {
			radio = lib
		}
	}
	first, second := synth(radio, 51, 0), synth(radio, 52, 0)
	random := rand.New(rand.NewPCG(12, 3))
	for index := range first {
		first[index] += .006*random.NormFloat64() + .03*math.Sin(2*math.Pi*110*float64(index)/Rate)
	}
	stream := append(make([]float64, 97), first...)
	for index := 0; index < hop*32; index++ {
		stream = append(stream, .02*random.NormFloat64())
	}
	change := len(stream)
	stream = append(stream, second...)
	end := len(stream)
	for index := 0; index < Buffer; index++ {
		stream = append(stream, .02*random.NormFloat64())
	}
	for length := Rate / 3; length <= len(stream); length += 2095 {
		stamp := time.Unix(100, 0).Add(time.Duration(length) * time.Second / Rate)
		plays, err := engine.Step(stream[max(0, length-Buffer):length], stamp, Defaults())
		if err != nil {
			t.Fatal(err)
		}
		track := plays[Radio].Track
		switch {
		case length >= len(first) && length <= change:
			if track == nil || track.ID != 51 {
				t.Fatalf("lost mixed track during short masking at %d", length/hop)
			}
		case length >= change+hop*64 && length <= end:
			if track == nil || track.ID != 52 {
				t.Fatalf("did not switch at %d", length/hop)
			}
		case length >= end+hop*64:
			if plays != (Plays{}) {
				t.Fatalf("stale match at %d", length/hop)
			}
		}
	}
}

func TestPoliceSequence(t *testing.T) {
	engine := originalEngine(t)
	var police *library
	for _, lib := range engine.libs {
		if lib.kind == Police {
			police = lib
		}
	}
	ids := []int{1, 29, 51, 52, 53, 54, 55, 56}
	clips := synthClips(police, ids, 0)
	starts := map[int]int{}
	var pcm []float64
	for _, id := range ids {
		track, err := police.load(id)
		if err != nil {
			t.Fatal(err)
		}
		starts[id] = len(pcm)
		samples := int(track.Duration * Rate)
		clip := make([]float64, samples)
		copy(clip, clips[id])
		pcm = append(pcm, clip...)
	}
	first := map[int]int{}
	var dispatch DispatchQueue
	var visible []int
	for length := Rate / 3; length <= len(pcm); length += int(engine.AnalysisInterval(Defaults()) * Rate / time.Second) {
		stamp := time.Unix(100, 0).Add(time.Duration(length) * time.Second / Rate)
		plays, err := engine.Step(pcm[max(0, length-Buffer):length], stamp, Defaults())
		if err != nil {
			t.Fatal(err)
		}
		track := plays[Police].Track
		dispatch.Update(plays[Police], stamp, Defaults()[Police])
		if card := dispatch.View(stamp, Defaults()[Police]); card.Opacity > 0 {
			current := dispatch.entries[0].play.Track
			if card.Lines != [3]string{1: current.Cues[0].Text("简中")} || card.Role != current.Role {
				t.Fatalf("wrong active dispatch %d: %v", current.ID, card)
			}
			if len(visible) == 0 || visible[len(visible)-1] != current.ID {
				visible = append(visible, current.ID)
			}
		}
		if track != nil && first[track.ID] == 0 {
			if _, exists := starts[track.ID]; !exists {
				t.Fatalf("unexpected police track %d", track.ID)
			}
			first[track.ID] = length
		}
	}
	if !slices.Equal(visible, ids) {
		t.Errorf("visible reports %v, expected %v", visible, ids)
	}
	total := 0
	for _, id := range ids {
		if first[id] == 0 {
			t.Errorf("missed police track %d", id)
			continue
		}
		total += first[id] - starts[id]
		t.Logf("police %d first lock %.3f s", id, float64(first[id]-starts[id])/Rate)
	}
	average := float64(total) / float64(len(ids)*Rate)
	t.Logf("average police first lock %.4f s", average)
	if average > .65 {
		t.Error("police recognition latency regressed")
	}
}

func TestPoliceAfterStatic(t *testing.T) {
	engine := originalEngine(t)
	var police *library
	for _, lib := range engine.libs {
		if lib.kind == Police {
			police = lib
		}
	}
	step := int(engine.AnalysisInterval(Defaults()) * Rate / time.Second)
	random := rand.New(rand.NewPCG(211, 91))
	ids := []int{1, 29, 51, 52, 53, 54, 55, 56, 992605, 992607, 1066527, 1066529, 1091975, 1091976, 1093535, 1093536, 1128303, 1128304, 1128458, 1128459}
	clips := synthClips(police, ids, 0)
	var total [2]int
	faster := 0
	for _, id := range ids {
		onset := Buffer + random.IntN(step)
		pcm := make([]float64, onset+Rate*2)
		copy(pcm[onset:], clips[id])
		for index := range pcm {
			pcm[index] += .025*math.Sin(2*math.Pi*105*float64(index)/Rate) + .012*random.NormFloat64()
			if index >= onset-Rate/10 && index < onset {
				pcm[index] += .09 * random.NormFloat64()
			}
		}
		var latency [2]int
		for trial := range latency {
			engine.Reset()
			for length := Buffer - Rate/2; length <= len(pcm); length += int(engine.AnalysisInterval(Defaults()) * Rate / time.Second) {
				stamp := time.Unix(100, 0).Add(time.Duration(length) * time.Second / Rate)
				plays, err := engine.Step(pcm[max(0, length-Buffer):length], stamp, Defaults())
				if err != nil {
					t.Fatal(err)
				}
				if trial == 0 {
					engine.burst = time.Time{}
				}
				if track := plays[Police].Track; track != nil {
					if track.ID != id || length < onset {
						t.Fatalf("static triggered an unrelated track %d", track.ID)
					}
					latency[trial] = length - onset
					total[trial] += length - onset
					break
				}
			}
			if latency[trial] == 0 {
				t.Errorf("track %d trial %d was not detected", id, trial)
			}
		}
		if latency[1] < latency[0] {
			faster++
		}
		t.Logf("track %d baseline %.3f s assisted %.3f s", id, float64(latency[0])/Rate, float64(latency[1])/Rate)
	}
	t.Logf("mean baseline %.4f s assisted %.4f s, %d/%d earlier", float64(total[0])/float64(len(ids)*Rate), float64(total[1])/float64(len(ids)*Rate), faster, len(ids))
	if total[1] >= total[0] {
		t.Error("static cue did not improve first lock")
	}
}
