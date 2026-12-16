package sub

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

func testLibrary(engine *Engine, kind Kind) *library {
	if kind == Podcast {
		kind = Radio
	}
	for _, lib := range engine.libs {
		if lib.kind == kind {
			return lib
		}
	}
	return nil
}

func mixedAudio(length int, noise float64, seed uint64) []float64 {
	random := rand.New(rand.NewPCG(127, seed))
	pcm := make([]float64, length)
	for index := range pcm {
		pcm[index] = noise*random.NormFloat64() + .03*math.Sin(2*math.Pi*105*float64(index)/Rate)
	}
	return pcm
}

func BenchmarkRecognition(b *testing.B) {
	engine := originalEngine(b)
	clip := synth(testLibrary(engine, Radio), 51, 0)
	for _, scenario := range []string{"ambient", "broadcast", "noisy", "traffic"} {
		b.Run(scenario, func(b *testing.B) {
			styles := Defaults()
			step := int(engine.AnalysisInterval(styles) * Rate / time.Second)
			noise := .012
			if scenario == "noisy" {
				noise = .2
			}
			stream := mixedAudio(Buffer+step*80, noise, 8)
			if scenario == "traffic" {
				stream = trafficNoise(len(stream), 8)
			} else if scenario != "ambient" {
				for index := range stream {
					stream[index] += clip[index%len(clip)]
				}
			}
			engine.Reset()
			length := Buffer
			b.ReportAllocs()
			for b.Loop() {
				now := time.Unix(100, 0).Add(time.Duration(length) * time.Second / Rate)
				if _, err := engine.Step(stream[length-Buffer:length], now, styles); err != nil {
					b.Fatal(err)
				}
				length += step
				if length > len(stream) {
					engine.Reset()
					length = Buffer
				}
			}
		})
	}
}

func TestNoisyRecognition(t *testing.T) {
	checkNoisyRecognition(t, [Count][]int{
		Radio:   {200, 700, 1020, 2600, 3150, 4670},
		Podcast: {2, 3, 5, 6, 8, 10},
		Music:   {100, 224, 390, 510, 602, 750},
		NPC:     {1201, 5200, 11000, 20009, 23001, 32001},
		Police:  {70000, 250000, 380002, 710000, 930005, 1100005},
	})
}

func TestNoisyRecognitionValidation(t *testing.T) {
	checkNoisyRecognition(t, [Count][]int{
		Radio:   {145, 832, 1540, 2389, 3950, 4894},
		Podcast: {11, 12, 14, 15, 18, 20},
		Music:   {47, 168, 321, 431, 549, 719},
		NPC:     {3277, 7564, 15193, 18110, 27419, 34007},
		Police:  {110123, 298217, 546002, 612169, 825802, 1024719},
	})
}

func TestNoisyRecognitionShortSpeech(t *testing.T) {
	checkNoisyRecognition(t, [Count][]int{
		Radio:   {342, 1283, 2160, 3329, 4214, 4992},
		Podcast: {4, 7, 9, 13, 16, 17},
		Music:   {62, 206, 364, 490, 579, 686},
		NPC:     {2112, 9127, 14384, 21631, 28227, 33321},
		Police:  {81730, 303090, 420060, 657103, 803718, 1045200},
	})
}

func shortDispatchClips(t *testing.T, engine *Engine) ([]*Track, map[int][]float64) {
	t.Helper()
	ids := []int{
		9502, 21637, 26576, 95423, 145502, 162412, 189664, 299327, 444508, 451724,
		466362, 545579, 596524, 739415, 821041, 922818, 993297, 993645, 996090, 998744,
		1066579, 1066855, 1066993, 1067292, 1067384, 1067453, 1067476, 1067683, 1068902, 1068971,
		1068994, 1069293, 1069385, 1069707, 1069868, 1070236, 1070351, 1070650, 1070765, 1070811,
		1070834, 1070949, 1071041, 1071110, 1071248, 1071340, 1071432, 1071478, 1071662, 1072260,
	}
	lib := testLibrary(engine, Police)
	tracks := make([]*Track, 0, len(ids))
	for _, id := range ids {
		track, err := lib.load(id)
		if err != nil {
			t.Fatal(err)
		}
		if track.Duration <= 0 || track.Duration >= 1 {
			t.Fatalf("expected a short dispatch, got %d lasting %.3f s", id, track.Duration)
		}
		tracks = append(tracks, track)
	}
	return tracks, synthClips(lib, ids, 0)
}

func TestShortDispatch(t *testing.T) {
	engine := originalEngine(t)
	tracks, clips := shortDispatchClips(t, engine)
	for _, mix := range []struct {
		noise, snr float64
		minTimely  int
	}{
		{.012, 0, 45}, {.12, 0, 45}, {.2, 0, 39},
		{0, -6, 45}, {0, -12, 45}, {0, -16, 45},
	} {
		var detected, timely int
		var total time.Duration
		for _, track := range tracks {
			id := track.ID
			onset := Buffer + id%871
			length := int(track.Duration * Rate)
			var pcm []float64
			if mix.snr < 0 {
				pcm = trafficNoise(onset+length+Rate/2, uint64(id))
				mixDispatch(pcm[onset:onset+length], clips[id], mix.snr)
			} else {
				pcm = mixedAudio(onset+int((track.Duration+.45)*Rate), mix.noise, uint64(id))
				for index := range pcm[onset:] {
					pcm[onset+index] += clips[id][index]
				}
			}
			first := checkDispatchAudio(t, engine, id, pcm, onset, track)
			if first > 0 {
				detected++
				total += first
				if first.Seconds() <= track.Duration {
					timely++
				}
			}
		}
		average := total / time.Duration(max(1, detected))
		if mix.snr < 0 {
			t.Logf("traffic %g dB locked %d/%d, %d before speech ended, mean %v", mix.snr, detected, len(tracks), timely, average)
		} else {
			t.Logf("noise %.3f locked %d/%d, %d before speech ended, mean %v", mix.noise, detected, len(tracks), timely, average)
		}
		if timely < mix.minTimely || average > 600*time.Millisecond {
			t.Error("short dispatch recognition regressed")
		}
	}
}

func TestTrafficWithoutDispatch(t *testing.T) {
	engine := originalEngine(t)
	for _, seed := range []int{466362, 1067476, 1068902, 1070236} {
		pcm := trafficNoise(Buffer+6*Rate, uint64(seed))
		checkDispatchAudio(t, engine, seed, pcm, Buffer, nil)
	}
}

func TestHarmonicsWithoutDispatch(t *testing.T) {
	engine := originalEngine(t)
	for _, seed := range []uint64{18, 34, 210, 494, 798, 998, 1482, 1726, 2354, 2518, 2926, 4578, 4810} {
		random := rand.New(rand.NewPCG(734561, seed))
		pcm := trafficNoise(Buffer, seed)
		level := random.Float64() * .25
		fundamental := 130 + random.Float64()*130
		var phase float64
		for pos := range pcm {
			pcm[pos] *= level
			seconds := float64(pos) / Rate
			phase += 2 * math.Pi * fundamental * (1 + .08*math.Sin(seconds*16) + .13*math.Cos(seconds*11)) / Rate
			for harmonic := range 12 {
				pcm[pos] += math.Sin(phase*float64(2+harmonic)) * .01 * (.8 + .6*math.Sin(float64(32+harmonic*7)*seconds))
			}
		}
		checkBackgroundAudio(t, engine, seed, pcm)
	}
}

func TestBackgroundWithoutDispatch(t *testing.T) {
	engine := originalEngine(t)
	mixes := []struct {
		seed                        uint64
		program, voice, song, onset int
		level                       float64
	}{
		{216, 0, 6084, 100, 3686, .289148},
		{277, 289, 27572, 390, 3878, .239344},
		{507, 0, 14063, 0, 3751, .099484},
		{611, 613, 2530, 0, 141, .355014},
		{1135, 1981, 0, 100, 0, .370805},
		{1138, 1801, 1423, 0, 5820, .39249},
		{1250, 61, 0, 0, 0, .341586},
		{1590, 0, 0, 602, 0, .207291},
		{1783, 1813, 26545, 602, 1557, .103183},
		{2648, 2569, 25834, 0, 798, .165791},
		{2671, 4621, 21094, 390, 3186, .381885},
		{3434, 2965, 1581, 0, 2147, .249479},
		{3452, 1849, 29389, 0, 570, .337115},
		{3529, 4525, 19277, 224, 5804, .262918},
		{251, 1117, 23385, 0, 3035, .069502},
		{1026, 0, 1344, 750, 4336, .055536},
		{1634, 217, 25755, 0, 5755, .051447},
		{2186, 1441, 3161, 0, 5895, .076916},
		{2723, 4285, 9007, 0, 3727, .322698},
		{3169, 1057, 11930, 390, 3191, .323979},
		{3504, 0, 19514, 510, 5647, .284926336652442},
	}
	var programs, voices, songs []int
	for _, mix := range mixes {
		programs = append(programs, mix.program)
		voices = append(voices, mix.voice)
		songs = append(songs, mix.song)
	}
	broadcast := synthClips(testLibrary(engine, Radio), programs, 0)
	dialogue := synthClips(testLibrary(engine, NPC), voices, 0)
	music := synthClips(testLibrary(engine, Music), songs, 800)
	for _, mix := range mixes {
		stream := trafficNoise(Buffer, mix.seed)
		for pos := range stream {
			stream[pos] *= mix.level
			if mix.voice != 0 && pos >= mix.onset {
				stream[pos] += dialogue[mix.voice][pos-mix.onset]
			}
			if mix.program != 0 {
				stream[pos] += broadcast[mix.program][pos]
			}
			if mix.song != 0 {
				stream[pos] += music[mix.song][pos]
			}
		}
		checkBackgroundAudio(t, engine, mix.seed, stream)
	}
}

func checkBackgroundAudio(t *testing.T, engine *Engine, seed uint64, pcm []float64) {
	t.Helper()
	engine.Reset()
	styles := Defaults()
	for end := Rate / 3; end <= len(pcm); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
		now := time.Unix(100, 0).Add(time.Duration(end) * time.Second / Rate)
		plays, err := engine.Step(pcm[:end], now, styles)
		if err != nil {
			t.Fatal(err)
		}
		if report := plays[Police].Track; report != nil {
			t.Errorf("background mix %d triggered %s %d at sample %d", seed, report.Role, report.ID, end)
			return
		}
	}
}

func TestProgramUnderUncaptionedSpeech(t *testing.T) {
	engine := originalEngine(t)
	radio, npc := testLibrary(engine, Radio), testLibrary(engine, NPC)
	programs := synthClips(radio, []int{51, 700, 825}, 0)
	voices := synthClips(npc, []int{86, 1148, 1489}, 0)
	styles := Defaults()
	for _, mix := range []struct {
		program, voice int
		gain, pan      float64
	}{
		{51, 86, 8, 0},
		{700, 1148, 8, 0},
		{825, 1489, 16, .6},
		{825, 1489, 16, -.4},
	} {
		engine.Reset()
		stream := mixedAudio(Buffer+2*Rate, .006, uint64(mix.voice))
		side := make([]float64, len(stream))
		for pos, sample := range programs[mix.program] {
			stream[pos] += sample
		}
		for pos, sample := range voices[mix.voice] {
			stream[pos+Rate] += mix.gain * sample
			side[pos+Rate] = mix.pan * mix.gain * sample
		}
		var dialogue bool
		for end := Rate / 3; end <= len(stream); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
			now := time.Unix(100, 0).Add(time.Duration(end) * time.Second / Rate)
			start := max(0, end-Buffer)
			plays, err := engine.StepStereo(stream[start:end], side[start:end], now, styles)
			if err != nil {
				t.Fatal(err)
			}
			cards := plays.View(now, styles)
			if track := plays[NPC].Track; track != nil && end < Buffer {
				if track.ID != mix.voice || len(track.Cues) != 0 || cards[NPC].Opacity != 0 {
					t.Fatal("expected uncaptioned speech", track.ID)
				}
				dialogue = true
			}
			if end >= Rate && end <= Buffer {
				play := plays[Radio]
				if play.Track == nil || play.Track.ID != mix.program || cards[Radio].Opacity <= 0 || play.Start.Sub(time.Unix(100, 0)).Abs() > 80*time.Millisecond {
					t.Fatalf("lost program %d during voice %d at %d, pan %.1f", mix.program, mix.voice, end, mix.pan)
				}
			}
			if end >= Buffer+Rate*3/2 && plays[Radio].Track != nil {
				t.Fatalf("stale broadcast during voice %d", mix.voice)
			}
			if plays[Police].Track != nil {
				t.Fatal("speech masking a program triggered dispatch")
			}
		}
		if !dialogue {
			t.Fatal("missing uncaptioned speech", mix.voice)
		}
	}
}

func TestStereoPrograms(t *testing.T) {
	engine := originalEngine(t)
	styles := Defaults()
	origin := time.Unix(100, 0)
	radio := synthClips(testLibrary(engine, Radio), []int{51, 52, 1}, 0)
	voice := synth(testLibrary(engine, NPC), 1489, 0)
	music := synth(testLibrary(engine, Music), 510, 800)
	report := synth(testLibrary(engine, Police), 761087, 0)
	for _, sample := range []struct {
		kind Kind
		id   int
		clip []float64
	}{{Radio, 51, radio[51]}, {Podcast, 1, radio[1]}, {Music, 510, music}, {Police, 0, report}} {
		engine.Reset()
		mid := make([]float64, Buffer)
		locked := false
		for end := Rate / 3; end <= Buffer; end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
			now := origin.Add(time.Duration(end) * time.Second / Rate)
			plays, err := engine.StepStereo(mid[:end], sample.clip[:end], now, styles)
			if err != nil {
				t.Fatal(err)
			}
			for kind, play := range plays {
				if play.Track != nil {
					if Kind(kind) != sample.kind || play.Track.ID != sample.id {
						t.Fatalf("side channel %s triggered %s %d", Names[sample.kind], Names[kind], play.Track.ID)
					}
					locked = true
				}
			}
		}
		if sample.id != 0 && !locked {
			t.Fatal("did not acquire side-only program", Names[sample.kind])
		}
	}
	engine.Reset()
	mid := mixedAudio(2*Buffer+2*Rate, .008, 201)
	side := make([]float64, len(mid))
	for pos := range mid {
		speech := voice[pos%Buffer] * 30
		mid[pos] += speech
		side[pos] = .65 * speech
		if pos < 2*Buffer {
			mid[pos] += radio[51+pos/Buffer][pos%Buffer]
		}
	}
	for end := Rate / 3; end <= len(mid); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
		start := max(0, end-Buffer)
		now := origin.Add(time.Duration(end) * time.Second / Rate)
		plays, err := engine.StepStereo(mid[start:end], side[start:end], now, styles)
		if err != nil {
			t.Fatal(err)
		}
		track := plays[Radio].Track
		if end%Buffer >= Rate*3/2 {
			if end >= 2*Buffer {
				if track != nil {
					t.Fatal("stopped radio survived under speech")
				}
			} else if track == nil || track.ID != 51+end/Buffer {
				t.Fatalf("missed radio acquisition or station change under speech at sample %d", end)
			}
		}
		if plays[Police].Track != nil {
			t.Fatal("program search triggered a dispatch")
		}
	}
}

func TestNPCDoesNotTriggerDispatch(t *testing.T) {
	engine := originalEngine(t)
	ids := []int{13, 25, 32, 37, 40, 42, 47, 49, 53, 54, 55, 58, 61, 65, 71, 91}
	clips := synthClips(testLibrary(engine, NPC), ids, 0)
	for _, id := range ids {
		for _, noise := range []float64{.012, .12, .2} {
			onset := Buffer + id%871
			pcm := mixedAudio(onset+2*Rate, noise, uint64(id))
			for index := range pcm[onset:] {
				pcm[onset+index] += clips[id][index]
			}
			checkDispatchAudio(t, engine, id, pcm, onset, nil)
		}
	}
}

func checkDispatchAudio(t *testing.T, engine *Engine, id int, pcm []float64, onset int, want *Track) time.Duration {
	t.Helper()
	engine.Reset()
	styles := Defaults()
	var first time.Duration
	for end := Buffer; end <= len(pcm); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
		now := time.Unix(100, 0).Add(time.Duration(end) * time.Second / Rate)
		plays, err := engine.Step(pcm[end-Buffer:end], now, styles)
		if err != nil {
			t.Fatal(err)
		}
		play := plays[Police]
		if play.Track == nil {
			continue
		}
		elapsed := time.Duration(end-onset) * time.Second / Rate
		if want == nil || play.Track.Audio != want.Audio || play.Track.Role != want.Role ||
			elapsed <= 0 || (now.Sub(play.Start)-elapsed).Abs() > 80*time.Millisecond {
			t.Fatalf("clip %d triggered police %d at %v", id, play.Track.ID, elapsed)
		}
		if first == 0 {
			first = elapsed
		}
	}
	return first
}

func trafficNoise(length int, seed uint64) []float64 {
	random := rand.New(rand.NewPCG(528, seed))
	pcm := make([]float64, length)
	phase := 4 * random.Float64()
	var engine, siren, road float64
	for index := range pcm {
		seconds := float64(index)/Rate + phase
		engine += 2 * math.Pi * (95 + 45*math.Sin(3.5*seconds)) / Rate
		siren += 2 * math.Pi * (1000 + 410*math.Sin(7*seconds)) / Rate
		road = .92*road + .08*random.NormFloat64()
		impact := math.Exp(-28 * math.Mod(seconds, .57))
		pcm[index] = .08*math.Sin(engine) + .05*math.Sin(3*engine) + .035*math.Sin(6*engine) +
			.10*math.Sin(siren) + .04*math.Sin(2*siren) + .22*road + (.035+.19*impact)*random.NormFloat64()
	}
	return pcm
}

func mixDispatch(pcm, clip []float64, snr float64) {
	var signal, noise float64
	for index, sample := range pcm {
		signal += clip[index] * clip[index]
		noise += sample * sample
	}
	gain := math.Sqrt(noise/signal) * math.Pow(10, snr/20)
	for index := range pcm {
		pcm[index] += gain * clip[index]
	}
}

func TestSimultaneousTracks(t *testing.T) {
	engine := originalEngine(t)
	styles := Defaults()
	for _, sample := range []struct {
		kind        Kind
		song, voice int
	}{
		{NPC, 100, 1201}, {NPC, 390, 11000}, {NPC, 62, 2112}, {NPC, 364, 14384},
		{Radio, 510, 3150}, {Radio, 602, 1020}, {Radio, 206, 1283}, {Radio, 579, 4214},
	} {
		engine.Reset()
		song := synth(testLibrary(engine, Music), sample.song, 800)
		voice := synth(testLibrary(engine, sample.kind), sample.voice, 0)
		onset := Rate/2 + 93
		stream := mixedAudio(Buffer, .012, uint64(sample.song))
		for index := range stream {
			stream[index] += song[index]
			if index >= onset {
				stream[index] += voice[index-onset]
			}
		}
		var expected [Count]int
		expected[Music], expected[sample.kind] = sample.song, sample.voice
		together := false
		for end := Rate / 3; end <= len(stream); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
			now := time.Unix(100, 0).Add(time.Duration(end) * time.Second / Rate)
			plays, err := engine.Step(stream[:end], now, styles)
			if err != nil {
				t.Fatal(err)
			}
			for kind, play := range plays {
				if play.Track != nil && (play.Track.ID != expected[kind] || Kind(kind) == sample.kind && end < onset) {
					t.Fatalf("mix %v triggered %s %d at sample %d", expected, Names[kind], play.Track.ID, end)
				}
			}
			if plays[Music].Track != nil && plays[sample.kind].Track != nil {
				together = true
			}
		}
		if !together {
			t.Errorf("did not recognize both tracks in mix %v", expected)
		}
	}
}

func TestOverlappingDispatch(t *testing.T) {
	engine := originalEngine(t)
	police := testLibrary(engine, Police)
	ids := []int{761087, 1082271, 666942, 1116066, 856414, 1113475, 1108984, 1108775,
		1113377, 1080844, 473059, 923645, 1085769, 1077813, 95423, 1092337}
	clips := synthClips(police, ids, 0)
	voices := []int{13, 40, 1201, 5200}
	dialogue := synthClips(testLibrary(engine, NPC), voices, 0)
	broadcast := synth(testLibrary(engine, Radio), 3150, 0)
	music := synth(testLibrary(engine, Music), 510, 800)
	styles := Defaults()
	for index := 0; index < len(ids); index += 2 {
		first, second := ids[index], ids[index+1]
		voice := voices[index/2%len(voices)]
		const gap = Rate/3 + 63
		for _, mix := range []struct {
			name        string
			expected    [Count]int
			secondDelay int
		}{
			{"together", [Count]int{Police: first}, 0},
			{"overlap", [Count]int{Police: first}, gap},
			{"late", [Count]int{Police: first}, gap + Rate/3},
			{"dialogue", [Count]int{Police: first, NPC: voice}, -1},
			{"music", [Count]int{Police: first, Music: 510}, -1},
			{"radio", [Count]int{Police: first, Radio: 3150}, -1},
			{"all", [Count]int{Police: first, NPC: voice, Music: 510, Radio: 3150}, -1},
			{"no police", [Count]int{NPC: voice, Music: 510, Radio: 3150}, -1},
		} {
			engine.Reset()
			stream := mixedAudio(Buffer, .018, uint64(first))
			onset := Rate/2 + 31
			dual := mix.secondDelay >= 0
			for pos := range stream {
				if mix.expected[Music] != 0 {
					stream[pos] += .8 * music[pos]
				}
				if mix.expected[Radio] != 0 {
					stream[pos] += .8 * broadcast[pos]
				}
				if pos >= onset && mix.expected[Police] != 0 {
					stream[pos] += clips[first][pos-onset]
				}
				if pos >= onset+gap && mix.expected[NPC] != 0 {
					stream[pos] += dialogue[voice][pos-onset-gap]
				}
				if dual && pos >= onset+mix.secondDelay {
					stream[pos] += clips[second][pos-onset-mix.secondDelay]
				}
			}
			var log DispatchQueue
			var confirmed Play
			visible := false
			for end := Rate / 3; end <= len(stream); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
				now := time.Unix(100, 0).Add(time.Duration(end) * time.Second / Rate)
				plays, err := engine.Step(stream[:end], now, styles)
				if err != nil {
					t.Fatal(err)
				}
				log.Update(plays[Police], now, styles[Police])
				cards := plays.View(now, styles)
				cards[Police] = log.View(now, styles[Police])
				together := true
				for channel, play := range plays {
					if play.Track != nil && play.Track.ID != mix.expected[channel] && !(dual && Kind(channel) == Police && play.Track.ID == second) {
						t.Fatalf("%s %d/%d triggered %s %d", mix.name, first, second, Names[channel], play.Track.ID)
					}
					if mix.expected[channel] != 0 && cards[channel].Opacity <= 0 {
						together = false
					}
				}
				card := cards[Police]
				if card.Lines[2] != "" || card.Lines[0] != "" {
					t.Fatalf("%s %d/%d duplicated a dispatch %v", mix.name, first, second, card.Lines)
				}
				if report := plays[Police]; report.Track != nil {
					if confirmed.Track != nil && confirmed.Track.ID != report.Track.ID && (mix.secondDelay == 0 || report.Start.Sub(confirmed.Start) <= alignmentTolerance) {
						t.Fatalf("%s %d/%d switched from %d to a competing or earlier report %d", mix.name, first, second, confirmed.Track.ID, report.Track.ID)
					}
					confirmed = report
				}
				visible = visible || together
			}
			if !visible {
				t.Errorf("%s %d/%d did not display the expected channels together", mix.name, first, second)
			}
		}
	}
}

func checkNoisyRecognition(t *testing.T, tracks [Count][]int) {
	engine := originalEngine(t)
	styles := Defaults()
	levels := [...]float64{.012, .12, .2}
	var detected, trials [len(levels)]int
	var elapsed [len(levels)]time.Duration
	for channel, ids := range tracks {
		kind := Kind(channel)
		lib := testLibrary(engine, kind)
		start := 0
		if kind == Music || kind == Podcast {
			start = 800
		}
		for _, id := range ids {
			clip := synth(lib, id, start)
			for trial, noise := range levels {
				engine.Reset()
				trials[trial]++
				onset := Buffer + id%871
				pcm := mixedAudio(onset+2*Rate, noise, uint64(id))
				for index := range pcm[onset:] {
					pcm[onset+index] += clip[index]
				}
				var latency time.Duration
				wrong := false
				for end := Buffer; end <= len(pcm); end += int(engine.AnalysisInterval(styles) * Rate / time.Second) {
					now := time.Unix(100, 0).Add(time.Duration(end) * time.Second / Rate)
					plays, err := engine.Step(pcm[end-Buffer:end], now, styles)
					if err != nil {
						t.Fatal(err)
					}
					for other, play := range plays {
						if play.Track == nil {
							continue
						}
						position := time.Duration(end-onset+start*hop) * time.Second / Rate
						if other != channel || play.Track.ID != id || end < onset || (now.Sub(play.Start)-position).Abs() > 80*time.Millisecond {
							if !wrong {
								t.Errorf("%s %d noise %.3f triggered %s %d at %v, expected %v", Names[kind], id, noise, Names[other], play.Track.ID, now.Sub(play.Start), position)
							}
							wrong = true
							continue
						}
						if latency == 0 {
							latency = time.Duration(end-onset) * time.Second / Rate
						}
					}
				}
				if latency > 0 {
					detected[trial]++
					elapsed[trial] += latency
				} else {
					t.Logf("missed %s %d noise %.3f", Names[kind], id, noise)
				}
			}
		}
	}
	for trial, noise := range levels {
		t.Logf("noise %.3f detected %d/%d mean first lock %v", noise, detected[trial], trials[trial], elapsed[trial]/time.Duration(max(1, detected[trial])))
		minimum := trials[trial]
		if trial == len(levels)-1 {
			minimum = trials[trial] - 2
		}
		if detected[trial] < minimum {
			t.Errorf("noise %.3f detected %d, expected at least %d", noise, detected[trial], minimum)
		}
	}
}
