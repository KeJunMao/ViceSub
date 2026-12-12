package sub

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"time"
)

type hit struct {
	id, votes           int
	origin, prior, last time.Time
	pairs               []vote
}

type evidence struct {
	best, runner, continuation hit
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
	silent  time.Time
	burst   time.Time
}

const alignmentTolerance = 180 * time.Millisecond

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

func (candidate hit) independentOf(stronger hit) bool {
	if stronger.votes < 9 || candidate.votes > stronger.votes || len(candidate.pairs) == 0 {
		return true
	}
	used := make(map[mark]bool, len(stronger.pairs))
	for _, pair := range stronger.pairs {
		used[pair.mark] = true
	}
	unique := 0
	for _, pair := range candidate.pairs {
		if !used[pair.mark] {
			unique++
		}
	}
	return unique >= 5 || unique*2 > len(candidate.pairs)
}

func (result *evidence) excludeShared(stronger hit) {
	if !result.best.independentOf(stronger) {
		result.best = hit{}
	}
	if !result.continuation.independentOf(stronger) {
		result.continuation = hit{}
	}
}

type vote struct {
	mark
	offset int
}

func frameDuration(frames int) time.Duration {
	return time.Duration(float64(frames) * frameTime * float64(time.Second))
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
	if now.Sub(candidate.prior) > 600*time.Millisecond || now.Sub(candidate.last) > 350*time.Millisecond {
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

func (engine *Engine) match(lib *library, marks []mark, start, now time.Time, results *[Count]evidence) {
	buckets := engine.buckets
	clear(buckets)
	wrap := len(buckets) - 1
	mask := uint32(1<<lib.bits - 1)
	candidates := make(map[uint64][]vote)
	for pass := 0; pass < 2; pass++ {
		for _, query := range marks {
			first, limit := lib.offsets[query.hash], lib.offsets[query.hash+1]
			if int(limit-first) > lib.cap {
				continue
			}
			data := lib.packed[128+int(first)*4 : 128+int(limit)*4]
			for len(data) > 0 {
				value := binary.LittleEndian.Uint32(data)
				data = data[4:]
				offset := int(value&mask) - query.frame
				id := value >> lib.bits
				bucket := (int(id)*2654435761 + offset) & wrap
				if pass == 0 {
					if buckets[bucket] < 255 {
						buckets[bucket]++
					}
					continue
				}
				for delta := -1; delta <= 1; delta++ {
					center := bucket + delta
					if int(buckets[(center-1)&wrap])+int(buckets[center&wrap])+int(buckets[(center+1)&wrap]) < 5 {
						continue
					}
					key := uint64(id)<<32 | uint64(uint32(offset+delta))
					group := candidates[key]
					duplicate := false
					for _, existing := range group {
						if existing.hash == query.hash {
							duplicate = true
							break
						}
					}
					if !duplicate {
						candidates[key] = append(group, vote{query, offset})
					}
				}
			}
		}
	}
	for key, group := range candidates {
		if len(group) < 5 {
			continue
		}
		id := int(key >> 32)
		kind := lib.kind
		if lib.podcasts[id] {
			kind = Podcast
		}
		results[kind].consider(score(kind, id, group, start, now), engine.locks[kind].Play)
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
	marks := pairPeaks(peaks(pcm[offset:], .95), 6)
	start := now.Add(-time.Duration(len(pcm)-offset) * time.Second / Rate)
	var short [Count]evidence
	for _, lib := range engine.libs {
		if lib.kind == Police || lib.kind == NPC {
			engine.match(lib, marks, start, now, &short)
		}
	}
	short[Police].excludeShared(short[NPC].discovery())
	candidate := short[Police].discovery()
	if candidate.id == 0 || candidate.origin.Sub(engine.burst).Abs() > 400*time.Millisecond {
		return
	}
	if full.best.id != candidate.id && full.best.votes >= 9 {
		return
	}
	full.consider(candidate, engine.locks[Police].Play)
	full.consider(short[Police].runner, engine.locks[Police].Play)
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
	start := now.Add(-time.Duration(len(pcm)) * time.Second / Rate)
	marks := landmarks(pcm)
	var matches [Count]evidence
	for _, lib := range engine.libs {
		if !needsLibrary(lib.kind, styles) {
			continue
		}
		engine.match(lib, marks, start, now, &matches)
	}
	matches[Radio].excludeShared(matches[Music].discovery())
	matches[Podcast].excludeShared(matches[Music].discovery())
	matches[Police].excludeShared(matches[NPC].discovery())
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
	if now.Sub(state.pending.last) > 750*time.Millisecond {
		state.pending = hit{}
	}
	if candidate.id == 0 {
		return nil
	}
	if candidate.follows(state.Play) {
		state.pending = hit{}
		return nil
	}
	earlyDispatch := lib.kind == Police && candidate.votes >= 12 && candidate.votes >= 3*result.runner.votes &&
		now.Sub(candidate.last) <= 180*time.Millisecond && now.Sub(candidate.prior) <= 300*time.Millisecond
	if continuous || candidate.votes < 16 && !earlyDispatch {
		if state.pending.id != candidate.id || state.pending.origin.Sub(candidate.origin).Abs() > 100*time.Millisecond {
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
