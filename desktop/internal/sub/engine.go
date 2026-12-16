package sub

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"sort"
	"time"
)

type hit struct {
	id, votes                    int
	origin, prior, last          time.Time
	pairs                        []vote
	compact, verified, tentative bool
}

type evidence struct {
	best, runner, continuation hit
	requireConfirmation        bool
}

type lock struct {
	Play
	last    time.Time
	pending hit
}

type Engine struct {
	libs       []*library
	locks      [Count]lock
	buckets    []byte
	seeds      [1 << 12]int
	groups     []alignment
	main       spectrumCache
	probe      spectrumCache
	stereo     stereoProbe
	audio      analyzer
	silent     time.Time
	mainSilent time.Time
	burst      time.Time
	speech     hit
	dispatch   Play
}

const (
	alignmentTolerance = 180 * time.Millisecond
	recentLimit        = 350 * time.Millisecond
	priorLimit         = 600 * time.Millisecond
	seedVotes          = 4
	pendingLimit       = 750 * time.Millisecond
	dispatchWindow     = 1400 * time.Millisecond
	dispatchVotes      = 6
)

func (engine *Engine) AnalysisInterval(styles Styles) time.Duration {
	if styles[Police].Enabled {
		if !engine.burst.IsZero() && engine.locks[Police].Track == nil {
			return 45 * time.Millisecond
		}
		return 90 * time.Millisecond
	}
	return 185 * time.Millisecond
}

func Open(dirs map[string]string) (*Engine, error) {
	engine := &Engine{buckets: make([]byte, 1<<20)}
	for id, kind := range map[string]Kind{"radio": Radio, "music": Music, "npc": NPC, "police": Police} {
		if dirs[id] == "" {
			continue
		}
		lib := &library{kind: kind}
		engine.libs = append(engine.libs, lib)
		if err := lib.open(dirs[id]); err != nil {
			engine.Close()
			return nil, fmt.Errorf("%s · %w", id, err)
		}
	}
	return engine, nil
}

func (engine *Engine) Close() {
	for _, lib := range engine.libs {
		lib.close()
	}
}

func (engine *Engine) Reset() {
	engine.locks = [Count]lock{}
	engine.main.reset()
	engine.probe.reset()
	engine.stereo.last = time.Time{}
	engine.silent = time.Time{}
	engine.mainSilent = time.Time{}
	engine.burst = time.Time{}
	engine.speech = hit{}
	engine.dispatch = Play{}
}

func (candidate hit) follows(current Play) bool {
	return current.Track != nil && candidate.id == current.Track.ID && candidate.origin.Sub(current.Start).Abs() <= alignmentTolerance
}

func (result *evidence) consider(candidate hit, current Play) {
	if candidate.follows(current) && candidate.votes > result.continuation.votes {
		result.continuation = candidate
	}
	if candidate.votes > result.best.votes {
		if result.best.id != candidate.id {
			result.runner = result.best
		}
		result.best = candidate
	} else if candidate.id != result.best.id && candidate.votes > result.runner.votes {
		result.runner = candidate
	}
}

func (result evidence) discovery() hit {
	best, runner := result.best.votes, result.runner.votes
	if (result.best.compact || result.best.verified) && best >= seedVotes && best >= runner*2 {
		return result.best
	}
	clearLead := best*100 >= runner*155 || best-runner >= 32 && best*3 >= runner*4
	if best < 9 || !clearLead {
		return hit{}
	}
	return result.best
}

func (result *evidence) resolveIntro(start, now time.Time) {
	if result.runner.votes == 0 || result.best.votes-result.runner.votes < 32 || result.discovery().id != 0 {
		return
	}
	common := result.runner.marks()
	distinct := make([]vote, 0, len(result.best.pairs))
	for _, pair := range result.best.pairs {
		if !common[pair.mark] {
			distinct = append(distinct, pair)
		}
	}
	shared := len(result.best.pairs) - len(distinct)
	if shared*10 >= result.runner.votes*9 && score(Podcast, result.best.id, distinct, start, now).votes >= 32 {
		result.runner = hit{}
	}
}

func (candidate hit) marks() map[mark]bool {
	used := make(map[mark]bool, len(candidate.pairs))
	for _, pair := range candidate.pairs {
		used[pair.mark] = true
	}
	return used
}

func (lib *library) lookup(pair mark, id, center, tolerance int) (int, bool) {
	mask := uint32(1<<lib.bits - 1)
	frame := pair.frame + center
	if frame < -tolerance || frame > int(mask)+tolerance {
		return 0, false
	}
	data := lib.postings(pair.hash)
	if lib.kind == Police {
		key := uint32(id<<lib.bits | max(0, frame-tolerance))
		pos := sort.Search(len(data)/4, func(index int) bool {
			return binary.LittleEndian.Uint32(data[index*4:]) >= key
		})
		if pos == len(data)/4 {
			return 0, false
		}
		data = data[pos*4 : pos*4+4]
	}
	for ; len(data) > 0; data = data[4:] {
		value := binary.LittleEndian.Uint32(data)
		if int(value>>lib.bits) == id {
			offset := int(value&mask) - pair.frame
			if offset >= center-tolerance && offset <= center+tolerance {
				return offset, true
			}
		}
	}
	return 0, false
}

func (candidate hit) overlapsSpeech(speech hit) bool {
	if candidate.votes < seedVotes || speech.votes < 5 || candidate.origin.Sub(speech.origin).Abs() > alignmentTolerance {
		return false
	}
	used := speech.marks()
	shared := 0
	for _, pair := range candidate.pairs {
		if used[pair.mark] {
			shared++
			if shared >= 3 {
				return true
			}
		}
	}
	return false
}

func (candidate hit) sharedSpeech(lib *library) bool {
	mask := uint32(1<<lib.bits - 1)
	type support struct{ count, last int }
	counts := make(map[int]support)
	required := len(candidate.pairs)/2 + 1
	for index, pair := range candidate.pairs {
		for data := lib.postings(pair.hash); len(data) > 0; data = data[4:] {
			value := binary.LittleEndian.Uint32(data)
			offset := int(value&mask) - pair.frame
			if offset < pair.offset-1 || offset > pair.offset+1 {
				continue
			}
			id := int(value >> lib.bits)
			shared := counts[id]
			if shared.last != index+1 {
				shared.count++
				shared.last = index + 1
				counts[id] = shared
				if shared.count >= required {
					return true
				}
			}
		}
	}
	return false
}

func (candidate hit) independent(lib *library, id, center, required int) bool {
	for _, pair := range candidate.pairs {
		if _, found := lib.lookup(pair.mark, id, center, 2); !found {
			required--
			if required == 0 {
				return true
			}
		}
	}
	return false
}

func (result *evidence) excludeShared(lib *library, stronger hit, start time.Time) {
	if stronger.id == 0 {
		return
	}
	center := frameOffset(start.Sub(stronger.origin))
	for _, candidate := range []*hit{&result.best, &result.continuation} {
		required := min(9, max(5, len(candidate.pairs)/2+1))
		if candidate.verified && len(candidate.pairs) == seedVotes {
			required = seedVotes
		}
		if !candidate.independent(lib, stronger.id, center, required) {
			*candidate = hit{}
		}
	}
}

type vote struct {
	mark
	offset int
}

func frameDuration(frames int) time.Duration {
	return time.Duration(float64(frames) * frameTime * float64(time.Second))
}

func frameOffset(duration time.Duration) int {
	step := frameDuration(1)
	return int(duration.Round(step) / step)
}

func (candidate hit) compactSpeech(start, now time.Time) bool {
	if len(candidate.pairs) < dispatchVotes || now.Sub(candidate.origin) > dispatchWindow {
		return false
	}
	center := frameOffset(start.Sub(candidate.origin))
	var anchors, endpoints, frequencies uint64
	aligned, first, last := 0, Buffer/hop, 0
	low, high := window/2, 0
	for _, pair := range candidate.pairs {
		if pair.offset != center {
			continue
		}
		aligned++
		first, last = min(first, pair.frame), max(last, pair.end)
		anchors |= 1 << (pair.frame & 63)
		endpoints |= 1 << (pair.end & 63)
		source, target := pair.bins()
		frequencies |= 1<<(source&63) | 1<<(target&63)
		low, high = min(low, source, target), max(high, source, target)
	}
	return aligned >= dispatchVotes && aligned*3 >= len(candidate.pairs)*2 && last-first >= 9 && high-low >= 12 &&
		now.Sub(start.Add(frameDuration(last+1))) <= recentLimit &&
		bits.OnesCount64(anchors) >= 3 && bits.OnesCount64(endpoints) >= 3 &&
		bits.OnesCount64(anchors|endpoints) >= 6 && bits.OnesCount64(frequencies) >= 5
}

func (candidate hit) hasTransientPeaks(frames []spectrumFrame) bool {
	var distinct [4]int
	count := 0
	for _, pair := range candidate.pairs {
		source, target := pair.bins()
		for _, peak := range [...]point{{pair.frame, source}, {pair.end, target}} {
			if slices.Contains(distinct[:count], peak.frame) || peak.sustained(frames) {
				continue
			}
			distinct[count] = peak.frame
			count++
			if count == len(distinct) {
				return true
			}
		}
	}
	return false
}

func score(kind Kind, id int, votes []vote, start, now time.Time) hit {
	var anchors, endpoints, frequencies uint64
	var total, first, final, prior, last int
	first = Buffer / hop
	for _, pair := range votes {
		anchors |= 1 << (pair.frame & 63)
		endpoints |= 1 << (pair.end & 63)
		frequencies |= 1 << ((pair.hash >> 12) & 63)
		total += pair.offset
		first, final = min(first, pair.frame), max(final, pair.frame)
		if pair.end > last {
			prior, last = last, pair.end
		} else if pair.end < last && pair.end > prior {
			prior = pair.end
		}
	}
	if bits.OnesCount64(anchors) < 3 || bits.OnesCount64(endpoints) < 3 || bits.OnesCount64(frequencies) < 3 {
		return hit{}
	}
	meanOffset := float64(total) / float64(len(votes))
	candidate := hit{
		id: id, votes: len(votes), pairs: votes,
		origin: start.Add(-time.Duration(meanOffset * frameTime * float64(time.Second))),
		prior:  start.Add(frameDuration(prior + 1)),
		last:   start.Add(frameDuration(last + 1)),
	}
	if now.Sub(candidate.prior) > priorLimit || now.Sub(candidate.last) > recentLimit {
		return hit{}
	}
	if (kind == Police || kind == NPC && candidate.votes >= 12) && candidate.compactSpeech(start, now) {
		candidate.compact = true
		return candidate
	}
	if final-first < 6 {
		return hit{}
	}
	span := 12
	if kind == Police && len(votes) >= 12 && bits.OnesCount64(anchors) >= 6 && bits.OnesCount64(endpoints) >= 5 {
		span = 8
	}
	if final-first < span || bits.OnesCount64(anchors) < 5 || bits.OnesCount64(endpoints) < 4 {
		candidate.votes = min(candidate.votes, 8)
	}
	return candidate
}

type alignment struct {
	id, center, next int
	pairs            []vote
}

func (lib *library) postings(hash uint32) []byte {
	first, limit := lib.offsets[hash], lib.offsets[hash+1]
	if int(limit-first) > lib.cap {
		return nil
	}
	return lib.packed[128+int(first)*4 : 128+int(limit)*4]
}

func (engine *Engine) seed(id, center int) {
	slot := &engine.seeds[id&(len(engine.seeds)-1)]
	for pos := *slot; pos != 0; pos = engine.groups[pos-1].next {
		group := &engine.groups[pos-1]
		if group.id == id && group.center == center {
			return
		}
	}
	index := len(engine.groups)
	engine.groups = slices.Grow(engine.groups, 1)[:index+1]
	group := &engine.groups[index]
	group.id, group.center, group.next = id, center, *slot
	group.pairs = group.pairs[:0]
	*slot = index + 1
}

func (group *alignment) add(query mark, offset int) bool {
	for _, pair := range group.pairs {
		if pair.hash == query.hash {
			return false
		}
	}
	group.pairs = append(group.pairs, vote{query, offset})
	return true
}

func (group *alignment) refine(lib *library, marks []mark) {
	for _, query := range marks {
		if offset, found := lib.lookup(query, group.id, group.center, 1); found {
			group.add(query, offset)
		}
	}
}

func (engine *Engine) findAlignments(lib *library, marks []mark, age time.Duration) {
	buckets := engine.buckets
	if lib.kind != Police {
		buckets = buckets[:min(len(buckets), 1<<17)]
	}
	clear(buckets)
	clear(engine.seeds[:])
	wrap := len(buckets) - 1
	mask := uint32(1<<lib.bits - 1)
	for _, query := range marks {
		since := age - frameDuration(query.end+1)
		if lib.kind == Police && since > dispatchWindow {
			continue
		}
		increment := byte(1)
		if since <= priorLimit {
			increment += 16
		}
		for data := lib.postings(query.hash); len(data) > 0; data = data[4:] {
			value := binary.LittleEndian.Uint32(data)
			offset := int(value&mask) - query.frame
			bucket := (int(value>>lib.bits)*2654435761 + offset) & wrap
			count := buckets[bucket]
			if count&15 == 15 {
				buckets[bucket] = 255
			} else {
				buckets[bucket] = count + increment
			}
		}
	}
	for _, query := range marks {
		if age-frameDuration(query.end+1) > recentLimit {
			continue
		}
		for data := lib.postings(query.hash); len(data) > 0; data = data[4:] {
			value := binary.LittleEndian.Uint32(data)
			offset := int(value&mask) - query.frame
			id := int(value >> lib.bits)
			bucket := id*2654435761 + offset
			for delta := -1; delta <= 1; delta++ {
				center := bucket + delta
				left, middle, right := buckets[(center-1)&wrap], buckets[center&wrap], buckets[(center+1)&wrap]
				total := left&15 + middle&15 + right&15
				recent := left>>4 + middle>>4 + right>>4
				if total >= seedVotes && recent >= 2 {
					engine.seed(id, offset+delta)
				}
			}
		}
	}
}

func (engine *Engine) seedPending(kind Kind, start, now time.Time) {
	pending := engine.locks[kind].pending
	if pending.id == 0 || now.Sub(pending.last) > pendingLimit {
		return
	}
	center := frameOffset(start.Sub(pending.origin))
	for delta := -1; delta <= 1; delta++ {
		engine.seed(pending.id, center+delta)
	}
}

func (engine *Engine) match(lib *library, start, now time.Time, results *[Count]evidence) {
	marks := engine.audio.marks
	if len(marks) < seedVotes {
		return
	}
	if lib.kind == Police && engine.trackingDispatch(now) {
		engine.followDispatch(lib, start, now, &results[Police])
		return
	}
	firstGroup := len(engine.groups)
	engine.findAlignments(lib, marks, now.Sub(start))
	engine.seedPending(lib.kind, start, now)
	if lib.kind == Radio {
		engine.seedPending(Podcast, start, now)
	}
	if len(engine.groups) == firstGroup {
		return
	}
	engine.collect(lib, marks)
	groups := engine.groups[firstGroup:]
	if len(engine.audio.extra) != 0 {
		engine.refine(lib, groups, start, now)
	}
	for _, group := range groups {
		if len(group.pairs) < 5 {
			continue
		}
		kind := lib.channel(group.id)
		candidate := score(kind, group.id, group.pairs, start, now)
		if kind == Police {
			candidate = engine.dispatchCandidate(candidate)
		}
		results[kind].consider(candidate, engine.locks[kind].Play)
	}
}

func (lib *library) channel(id int) Kind {
	if lib.podcasts[id] {
		return Podcast
	}
	return lib.kind
}

func (engine *Engine) refine(lib *library, groups []alignment, start, now time.Time) {
	var preliminary evidence
	recheck := false
	for _, group := range groups {
		if len(group.pairs) < seedVotes {
			continue
		}
		kind := lib.channel(group.id)
		preliminary.consider(score(kind, group.id, group.pairs, start, now), Play{})
		pending := engine.locks[kind].pending
		if kind == Police || pending.id == group.id && now.Sub(pending.last) <= pendingLimit && group.id != 0 {
			recheck = true
		}
	}
	best := preliminary.best
	if (!recheck && best.votes < seedVotes) || (best.votes >= 16 && preliminary.discovery().id != 0) {
		return
	}
	if lib.kind == Police {
		var recovery []mark
		if best.votes < 9 && !best.follows(engine.locks[Police].Play) {
			recovery = engine.audio.recoveryPairs()
		}
		for index := range groups {
			group := &groups[index]
			if len(group.pairs) < seedVotes {
				continue
			}
			group.refine(lib, engine.audio.extra)
			group.refine(lib, recovery)
		}
		return
	}
	engine.collect(lib, engine.audio.extra)
	kind := lib.channel(best.id)
	if best.follows(engine.locks[kind].Play) || kind != NPC && best.votes >= 9 {
		return
	}
	engine.collect(lib, engine.audio.recoveryPairs())
}

func (engine *Engine) collect(lib *library, marks []mark) {
	mask := uint32(1<<lib.bits - 1)
	for _, query := range marks {
		for data := lib.postings(query.hash); len(data) > 0; data = data[4:] {
			value := binary.LittleEndian.Uint32(data)
			id := int(value >> lib.bits)
			for pos := engine.seeds[id&(len(engine.seeds)-1)]; pos != 0; {
				group := &engine.groups[pos-1]
				offset := int(value&mask) - query.frame
				if group.id == id && offset >= group.center-1 && offset <= group.center+1 {
					group.add(query, offset)
				}
				pos = group.next
			}
		}
	}
}

func needsLibrary(kind Kind, styles Styles) bool {
	switch kind {
	case Music:
		return styles[Music].Enabled || styles[Radio].Enabled || styles[Podcast].Enabled
	case Radio:
		return styles[Radio].Enabled || styles[Podcast].Enabled
	case NPC:
		return styles[NPC].Enabled || styles[Police].Enabled
	default:
		return styles[kind].Enabled
	}
}

func (engine *Engine) detectBurst(pcm []float64, now time.Time, enabled bool) {
	if !enabled || now.Sub(engine.burst) > dispatchWindow {
		engine.burst = time.Time{}
	}
	if enabled && engine.burst.IsZero() && staticBurst(pcm) {
		engine.burst = now.Add(-frameDuration(2))
	}
}

func (engine *Engine) probeDispatch(pcm []float64, now time.Time, full *evidence) {
	age := now.Sub(engine.burst)
	if engine.burst.IsZero() || age < 350*time.Millisecond || full.best.votes >= 12 {
		return
	}
	offset := len(pcm) - int(age*Rate/time.Second)
	if offset < 0 {
		return
	}
	offset = offset/hop*hop + hop/2
	grid := engine.probe.update(pcm[offset:], false)
	engine.audio.landmarks(grid.frames, true)
	start := now.Add(-time.Duration(len(pcm)-offset-grid.skip) * time.Second / Rate)
	var short [Count]evidence
	for _, lib := range engine.libs {
		if lib.kind == Police || lib.kind == NPC {
			engine.match(lib, start, now, &short)
		}
		if lib.kind == Police {
			engine.verifyDispatch(lib, start, &short[Police])
		}
	}
	engine.filterChannels(&short, start)
	candidate := short[Police].discovery()
	if candidate.id == 0 || candidate.origin.Sub(engine.burst).Abs() > 400*time.Millisecond {
		return
	}
	if full.best.id != candidate.id && full.best.votes >= 9 {
		return
	}
	if candidate.votes > full.best.votes {
		full.requireConfirmation = candidate.overlapsSpeech(short[NPC].best)
	}
	full.consider(candidate, engine.locks[Police].Play)
	full.consider(short[Police].runner, engine.locks[Police].Play)
}

func (engine *Engine) recoverDispatch(lib *library, start, now time.Time, result *evidence) {
	analysis := &engine.audio
	analysis.points = analysis.transients()
	if len(analysis.points) < 6 || len(analysis.points) > transientFrames*5 {
		return
	}
	analysis.marks, analysis.extra = pairPeaks(analysis.marks[:0], analysis.extra[:0], analysis.points, 24, 5)
	if len(analysis.marks) < seedVotes {
		return
	}
	first := len(engine.groups)
	clear(engine.seeds[:])
	clear(engine.buckets)
	mask := uint32(1<<lib.bits - 1)
	for _, query := range analysis.marks {
		recent := now.Sub(start)-frameDuration(query.end+1) <= recentLimit
		for data := lib.postings(query.hash); len(data) > 0; data = data[4:] {
			value := binary.LittleEndian.Uint32(data)
			offset := int(value&mask) - query.frame
			if offset+len(analysis.frames) > transientFrames {
				continue
			}
			id := int(value >> lib.bits)
			bucket := (id*2654435761 + offset) & (len(engine.buckets) - 1)
			count := engine.buckets[bucket]
			if count < 255 {
				engine.buckets[bucket]++
			}
			if count >= seedVotes-1 && recent {
				engine.seed(id, offset)
				if len(engine.groups)-first > 32 {
					return
				}
			}
		}
	}
	var recovered evidence
	for index := first; index < len(engine.groups); index++ {
		group := &engine.groups[index]
		group.refine(lib, analysis.marks)
		if len(group.pairs) < seedVotes {
			continue
		}
		group.refine(lib, analysis.extra)
		candidate := score(Police, group.id, group.pairs, start, now)
		recovered.consider(engine.dispatchCandidate(candidate), Play{})
	}
	if recovered.best.compact {
		result.consider(recovered.best, engine.locks[Police].Play)
		result.consider(recovered.runner, engine.locks[Police].Play)
	}
}

func (engine *Engine) filterChannels(matches *[Count]evidence, start time.Time) {
	dispatch := matches[Police].discovery()
	if dispatch.id != 0 && !dispatch.verified && !dispatch.follows(engine.locks[Police].Play) && len(engine.audio.frames) > 0 && !dispatch.hasTransientPeaks(engine.audio.frames) {
		matches[Police].best = hit{}
	}
	for _, lib := range engine.libs {
		switch lib.kind {
		case Music:
			song := matches[Music].discovery()
			matches[Radio].excludeShared(lib, song, start)
			matches[Podcast].excludeShared(lib, song, start)
		case NPC:
			matches[Police].excludeShared(lib, matches[NPC].discovery(), start)
			candidate := matches[Police].discovery()
			if candidate.id != 0 && !candidate.follows(engine.locks[Police].Play) && candidate.sharedSpeech(lib) {
				matches[Police].best = hit{}
			}
		}
	}
}

func (engine *Engine) Step(pcm []float64, now time.Time, styles Styles) (Plays, error) {
	return engine.StepStereo(pcm, nil, now, styles)
}

func audible(pcm []float64) bool {
	energy := 0.0
	tail := pcm[max(0, len(pcm)-Rate/5):]
	for _, sample := range tail {
		energy += sample * sample
	}
	return len(tail) != 0 && energy >= float64(len(tail))*3.16228e-7
}

func (engine *Engine) StepStereo(pcm, side []float64, now time.Time, styles Styles) (Plays, error) {
	var plays Plays
	if len(side) != len(pcm) {
		side = nil
	}
	mainAudible := audible(pcm)
	if len(pcm) < window || !mainAudible && !audible(side) {
		engine.Reset()
		engine.silent, engine.mainSilent = now, now
		return plays, nil
	}
	engine.detectBurst(pcm, now, mainAudible && styles[Police].Enabled)
	mid := pcm
	if !mainAudible {
		engine.main.reset()
		engine.probe.reset()
		engine.mainSilent = now
		engine.speech, engine.dispatch = hit{}, Play{}
		engine.locks[Police], engine.locks[NPC] = lock{}, lock{}
	}
	if since := now.Sub(engine.mainSilent); !engine.mainSilent.IsZero() && since < time.Duration(len(pcm))*time.Second/Rate {
		pcm = pcm[len(pcm)-int(max(0, since)*Rate/time.Second):]
	}
	var grid spectrumGrid
	if mainAudible {
		grid = engine.main.update(pcm, true)
	}
	start := now.Add(-time.Duration(len(pcm)-grid.skip) * time.Second / Rate)
	engine.audio.landmarks(grid.frames, false)
	engine.groups = engine.groups[:0]
	var matches [Count]evidence
	var police *library
	for _, lib := range engine.libs {
		if !mainAudible || !needsLibrary(lib.kind, styles) {
			continue
		}
		engine.match(lib, start, now, &matches)
		engine.followPrograms(lib, start, now, &matches)
		if lib.kind == Police {
			police = lib
		}
	}
	tracking := engine.trackingDispatch(now)
	if police != nil && !tracking {
		engine.refineDispatch(police, start, now, &matches[Police])
	}
	engine.filterChannels(&matches, start)
	matches[Podcast].resolveIntro(start, now)
	matches[Police].requireConfirmation = matches[Police].best.overlapsSpeech(matches[NPC].best)
	if police != nil && !tracking {
		engine.probeDispatch(pcm, now, &matches[Police])
	}
	if since := now.Sub(engine.silent); !engine.silent.IsZero() && since < time.Duration(len(side))*time.Second/Rate {
		available := int(max(0, since) * Rate / time.Second)
		mid, side = mid[len(mid)-available:], side[len(side)-available:]
	}
	engine.probeStereo(mid, side, start, now, styles, &matches)
	if police == nil || matches[Police].discovery().id != 0 {
		engine.speech = hit{}
	}
	for _, lib := range engine.libs {
		for _, kind := range []Kind{lib.kind, Podcast} {
			if kind == Podcast && lib.kind != Radio {
				continue
			}
			state := &engine.locks[kind]
			if !styles[kind].Enabled {
				*state = lock{}
				continue
			}
			if err := state.advance(lib, matches[kind], now, styles[kind].Offset); err != nil {
				return Plays{}, err
			}
			plays[kind] = state.Play
		}
	}
	if plays[NPC].Track != nil && plays[Police].Track != nil && plays[NPC].Track.Audio == plays[Police].Track.Audio {
		plays[Police] = Play{}
		engine.locks[Police] = lock{}
	}
	if police == nil {
		engine.dispatch = Play{}
	} else if plays[Police].Track != nil {
		engine.dispatch = plays[Police]
	}
	if plays[Radio].Track != nil && plays[Podcast].Track != nil {
		older, newer := Radio, Podcast
		if engine.locks[Radio].last.After(engine.locks[Podcast].last) {
			older, newer = Podcast, Radio
		}
		if now.Sub(engine.locks[older].last) > 400*time.Millisecond && matches[newer].discovery().follows(plays[newer]) {
			plays[older] = Play{}
			engine.locks[older] = lock{}
		}
	}
	return plays, nil
}

func (state *lock) advance(lib *library, result evidence, now time.Time, offset int) error {
	coast := 800 * time.Millisecond
	continuous := lib.kind == Radio || lib.kind == Music
	grace := max(0, float64(offset)/1000)
	if lib.kind == Police {
		grace = max(grace, .4)
	}
	if continuous {
		coast = 1250 * time.Millisecond
	}
	if state.Track != nil {
		follow := result.continuation
		if follow.votes >= 5 && follow.last.Sub(state.last) >= 50*time.Millisecond {
			state.Start = state.Start.Add(follow.origin.Sub(state.Start) / 4)
			state.last = follow.last
		}
		if now.Sub(state.last) > coast || now.Sub(state.Start).Seconds() >= state.Track.Duration+grace {
			state.Play = Play{}
		}
	}
	candidate := result.discovery()
	if now.Sub(state.pending.last) > pendingLimit {
		state.pending = hit{}
	}
	if candidate.id == 0 {
		if result.best.votes >= 5 && result.best.votes >= 2*result.runner.votes && state.pending.id == 0 && !result.best.follows(state.Play) {
			state.pending = result.best
			state.pending.pairs = nil
		}
		return nil
	}
	if candidate.follows(state.Play) {
		state.pending = hit{}
		return nil
	}
	early := false
	if now.Sub(candidate.last) <= 180*time.Millisecond && now.Sub(candidate.prior) <= 300*time.Millisecond {
		switch lib.kind {
		case Police:
			early = candidate.verified || (candidate.votes >= 12 || candidate.compact && candidate.votes >= 8) && candidate.votes >= 3*result.runner.votes
		case NPC:
			early = candidate.compact && candidate.votes >= 12 && candidate.votes >= 2*result.runner.votes
		}
	}
	if continuous || candidate.tentative || result.requireConfirmation || candidate.votes < 16 && !early {
		if state.pending.id != candidate.id || state.pending.origin.Sub(candidate.origin).Abs() > 100*time.Millisecond {
			candidate.pairs = nil
			state.pending = candidate
			return nil
		}
		if candidate.prior.Sub(state.pending.last) < 45*time.Millisecond || candidate.last.Sub(state.pending.last) < 110*time.Millisecond {
			return nil
		}
	}
	track, err := lib.load(candidate.id)
	if err != nil {
		return err
	}
	if now.Sub(candidate.origin).Seconds() < track.Duration+grace {
		*state = lock{Play: Play{Track: track, Start: candidate.origin}, last: candidate.last}
	}
	return nil
}
