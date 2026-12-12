package sub

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"time"
)

type hit struct {
	id, votes           int
	origin, prior, last time.Time
	pairs               []vote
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
	libs    []*library
	locks   [Count]lock
	buckets []byte
	seeds   [1 << 12]int
	groups  []alignment
	main    spectrumCache
	probe   spectrumCache
	audio   analyzer
	silent  time.Time
	burst   time.Time
}

const (
	alignmentTolerance = 180 * time.Millisecond
	recentLimit        = 350 * time.Millisecond
	priorLimit         = 600 * time.Millisecond
	seedVotes          = 4
	pendingLimit       = 750 * time.Millisecond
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
	engine.silent = time.Time{}
	engine.burst = time.Time{}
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

func (lib *library) contains(pair mark, id, center int) bool {
	mask := uint32(1<<lib.bits - 1)
	for data := lib.postings(pair.hash); len(data) > 0; data = data[4:] {
		value := binary.LittleEndian.Uint32(data)
		if int(value>>lib.bits) == id {
			offset := int(value&mask) - pair.frame
			if offset >= center-2 && offset <= center+2 {
				return true
			}
		}
	}
	return false
}

func (candidate hit) overlapsSpeech(speech hit) bool {
	if candidate.votes < 9 || speech.votes < 5 || candidate.origin.Sub(speech.origin).Abs() > alignmentTolerance {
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

func (result *evidence) excludeShared(lib *library, stronger hit, start time.Time) {
	if stronger.id == 0 {
		return
	}
	center := frameOffset(start.Sub(stronger.origin))
	for _, candidate := range []*hit{&result.best, &result.continuation} {
		unique := 0
		required := min(9, max(5, len(candidate.pairs)/2+1))
		for _, pair := range candidate.pairs {
			if !lib.contains(pair.mark, stronger.id, center) {
				unique++
				if unique == required {
					break
				}
			}
		}
		if unique < required {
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
	if final-first < 6 || bits.OnesCount64(anchors) < 3 || bits.OnesCount64(endpoints) < 3 || bits.OnesCount64(frequencies) < 3 {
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

func (group *alignment) add(query mark, offset int) {
	for _, pair := range group.pairs {
		if pair.hash == query.hash {
			return
		}
	}
	group.pairs = append(group.pairs, vote{query, offset})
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
		if lib.kind == Police && since > 1400*time.Millisecond {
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
	firstGroup := len(engine.groups)
	engine.findAlignments(lib, marks, now.Sub(start))
	if lib.kind != Police {
		engine.seedPending(lib.kind, start, now)
		if lib.kind == Radio {
			engine.seedPending(Podcast, start, now)
		}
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
		results[kind].consider(score(kind, group.id, group.pairs, start, now), engine.locks[kind].Play)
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
		if pending.id == group.id && now.Sub(pending.last) <= pendingLimit && group.id != 0 {
			recheck = true
		}
	}
	best := preliminary.best
	if (!recheck && best.votes < seedVotes) || (best.votes >= 16 && preliminary.discovery().id != 0) {
		return
	}
	engine.collect(lib, engine.audio.extra)
	kind := lib.channel(best.id)
	if kind == Police || best.follows(engine.locks[kind].Play) || kind != NPC && best.votes >= 9 {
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
	if !enabled || now.Sub(engine.burst) > 1400*time.Millisecond {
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

func (engine *Engine) filterChannels(matches *[Count]evidence, start time.Time) {
	for _, lib := range engine.libs {
		switch lib.kind {
		case Music:
			song := matches[Music].discovery()
			matches[Radio].excludeShared(lib, song, start)
			matches[Podcast].excludeShared(lib, song, start)
		case NPC:
			matches[Police].excludeShared(lib, matches[NPC].discovery(), start)
		}
	}
}

func (engine *Engine) Step(pcm []float64, now time.Time, styles Styles) (Plays, error) {
	var plays Plays
	energy := 0.0
	tail := pcm[max(0, len(pcm)-Rate/5):]
	for _, sample := range tail {
		energy += sample * sample
	}
	if len(pcm) < window || energy < float64(len(tail))*3.16228e-7 {
		engine.Reset()
		engine.silent = now
		return plays, nil
	}
	engine.detectBurst(pcm, now, styles[Police].Enabled)
	if since := now.Sub(engine.silent); !engine.silent.IsZero() && since < time.Duration(len(pcm))*time.Second/Rate {
		available := int(max(0, since) * Rate / time.Second)
		pcm = pcm[len(pcm)-available:]
	}
	grid := engine.main.update(pcm, true)
	start := now.Add(-time.Duration(len(pcm)-grid.skip) * time.Second / Rate)
	engine.audio.landmarks(grid.frames, false)
	engine.groups = engine.groups[:0]
	var matches [Count]evidence
	for _, lib := range engine.libs {
		if !needsLibrary(lib.kind, styles) {
			continue
		}
		engine.match(lib, start, now, &matches)
	}
	engine.filterChannels(&matches, start)
	matches[Podcast].resolveIntro(start, now)
	matches[Police].requireConfirmation = matches[Police].best.overlapsSpeech(matches[NPC].best)
	engine.probeDispatch(pcm, now, &matches[Police])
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
	earlyDispatch := lib.kind == Police && candidate.votes >= 12 && candidate.votes >= 3*result.runner.votes &&
		now.Sub(candidate.last) <= 180*time.Millisecond && now.Sub(candidate.prior) <= 300*time.Millisecond
	if continuous || result.requireConfirmation || candidate.votes < 16 && !earlyDispatch {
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
