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
	for _, scenario := range []string{"ambient", "broadcast", "noisy"} {
		b.Run(scenario, func(b *testing.B) {
			styles := Defaults()
			step := int(engine.AnalysisInterval(styles) * Rate / time.Second)
			noise := .012
			if scenario == "noisy" {
				noise = .2
			}
			stream := mixedAudio(Buffer+step*80, noise, 8)
			if scenario != "ambient" {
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
