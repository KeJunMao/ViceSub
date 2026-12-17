package sub

import (
	"bytes"
	"context"
	"encoding/gob"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/s2"
)

const (
	recapBlock     = 256
	recapMaxBlocks = 16384
	recapMaxBytes  = 256 << 20
	RecapPageSize  = 100
)

type Entry struct {
	ID    int
	Time  time.Time
	Kind  Kind
	Role  DispatchRole
	Title string
	Cue   Cue
}

type position struct {
	audio       string
	id, index   int
	start, seen time.Time
}

func (last *position) repeated(now time.Time, kind Kind, card Card) bool {
	track := card.play.Track
	same := !last.seen.IsZero() && track.Audio == last.audio && (track.Audio != "" || track.ID == last.id)
	drift := card.play.Start.Sub(last.start).Abs()
	continuous := drift < 600*time.Millisecond || kind == Music && drift < 3*time.Second
	if same && continuous && card.index <= last.index {
		last.seen = now
		return true
	}
	previous := *last
	*last = position{audio: track.Audio, id: track.ID, index: card.index, start: card.play.Start, seen: now}
	if kind != Music || !same || previous.index >= len(track.Cues) {
		return false
	}
	if !continuous && (card.play.Start.After(previous.seen) || now.Sub(previous.seen) > 3*time.Second) {
		return false
	}
	current := track.Cues[card.index]
	first, end := min(previous.index, card.index), max(previous.index, card.index)
	for _, cue := range track.Cues[first : end+1] {
		if strings.TrimSpace(cue.Source) != strings.TrimSpace(current.Source) ||
			strings.TrimSpace(cue.Chinese) != strings.TrimSpace(current.Chinese) ||
			strings.TrimSpace(cue.Traditional) != strings.TrimSpace(current.Traditional) {
			return false
		}
	}
	return true
}

type recapStore struct {
	mu     sync.RWMutex
	file   *os.File
	closed bool
}

func (store *recapStore) name() string {
	if store == nil {
		return ""
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.file == nil {
		return ""
	}
	return store.file.Name()
}

func (store *recapStore) writeAt(data []byte, offset int64) error {
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.closed || store.file == nil {
		return os.ErrClosed
	}
	_, err := store.file.WriteAt(data, offset)
	return err
}

func (store *recapStore) readAt(data []byte, offset int64) error {
	if store == nil {
		return os.ErrClosed
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.closed || store.file == nil {
		return os.ErrClosed
	}
	_, err := store.file.ReadAt(data, offset)
	return err
}

func (store *recapStore) close() {
	if store == nil {
		return
	}
	store.mu.Lock()
	if !store.closed {
		store.closed = true
		if store.file != nil {
			store.file.Close()
			store.file = nil
		}
	}
	store.mu.Unlock()
}

type Recap struct {
	RecapSnapshot
	Counts [Count]int
	last   [Count]position
}

type RecapSnapshot struct {
	store   *recapStore
	offsets []uint32
	recent  []Entry
	Dropped int
}

func (recap *Recap) Snapshot() RecapSnapshot {
	return RecapSnapshot{
		store:   recap.store,
		offsets: slices.Clone(recap.offsets),
		recent:  slices.Clone(recap.recent),
		Dropped: recap.Dropped,
	}
}

func (recap RecapSnapshot) Len() int {
	return len(recap.offsets)*recapBlock + len(recap.recent)
}

func (recap *Recap) Reset() {
	recap.store.close()
	*recap = Recap{}
}

func (recap *Recap) Observe(now time.Time, cards Cards) {
	for kind, card := range cards {
		if Kind(kind) == Police && card.Dispatch[0].play.Track != nil {
			for _, message := range card.Dispatch {
				if message.play.Track == nil || !message.play.Start.After(recap.last[Police].start) {
					continue
				}
				recap.last[Police].start = message.play.Start
				track := message.play.Track
				recap.Append(Entry{Time: now, Kind: Police, Role: message.Role, Title: track.Title, Cue: track.Cues[0]})
			}
			continue
		}
		track := card.play.Track
		if track == nil || card.Opacity <= 0 || card.Lines[1] == "" {
			continue
		}
		if recap.last[kind].repeated(now, Kind(kind), card) {
			continue
		}
		recap.Append(Entry{
			Time: now, Kind: Kind(kind), Role: card.Role, Title: track.Title, Cue: track.Cues[card.index],
		})
	}
}

func (recap *Recap) Append(entry Entry) {
	if len(recap.recent) == 2*recapBlock {
		block := recap.recent[:recapBlock]
		if !recap.archive(block) {
			recap.Dropped += len(block)
			for _, old := range block {
				recap.Counts[old.Kind]--
			}
		}
		recent := make([]Entry, recapBlock, 2*recapBlock)
		copy(recent, recap.recent[recapBlock:])
		recap.recent = recent
	}
	entry.ID = recap.Len() + recap.Dropped + 1
	recap.recent = append(recap.recent, entry)
	recap.Counts[entry.Kind]++
}

func (recap RecapSnapshot) offset(block int) int64 {
	if block == 0 {
		return 0
	}
	return int64(recap.offsets[block-1])
}

func (recap *Recap) archive(entries []Entry) bool {
	if recap.Dropped != 0 || len(recap.offsets) >= recapMaxBlocks {
		return false
	}
	if recap.store == nil {
		file, err := openRecapFile()
		if err != nil {
			return false
		}
		recap.store = &recapStore{file: file}
	}
	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(entries); err != nil {
		return false
	}
	data := s2.Encode(nil, buffer.Bytes())
	start := recap.offset(len(recap.offsets))
	end := start + int64(len(data))
	if end > recapMaxBytes {
		return false
	}
	if err := recap.store.writeAt(data, start); err != nil {
		return false
	}
	recap.offsets = append(recap.offsets, uint32(end))
	return true
}

func (recap RecapSnapshot) block(index int) ([]Entry, error) {
	if index == len(recap.offsets) {
		return recap.recent, nil
	}
	start := recap.offset(index)
	data := make([]byte, recap.offset(index+1)-start)
	if err := recap.store.readAt(data, start); err != nil {
		return nil, err
	}
	raw, err := s2.Decode(nil, data)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	err = gob.NewDecoder(bytes.NewReader(raw)).Decode(&entries)
	return entries, err
}

type RecapCursor struct {
	Before, After int
}

type RecapPage struct {
	Entries        []Entry
	Earlier, Later bool
	through        int
}

func (recap RecapSnapshot) Archived() bool {
	return len(recap.offsets) > 0
}

func (recap RecapSnapshot) Page(ctx context.Context, cursor RecapCursor, matches func(Entry) bool) (RecapPage, error) {
	page := RecapPage{Earlier: cursor.After > 0, Later: cursor.Before > 0, through: recap.Len() + recap.Dropped}
	first, step := len(recap.offsets), -1
	if cursor.Before > 0 {
		first = min(first, (cursor.Before-2)/recapBlock)
	} else if cursor.After > 0 {
		first, step = min(first, cursor.After/recapBlock), 1
	}
scan:
	for index := first; index >= 0 && index <= len(recap.offsets); index += step {
		if err := ctx.Err(); err != nil {
			return RecapPage{}, err
		}
		entries, err := recap.block(index)
		if err != nil {
			return RecapPage{}, err
		}
		for offset := range entries {
			if step < 0 {
				offset = len(entries) - 1 - offset
			}
			entry := entries[offset]
			if cursor.Before > 0 && entry.ID >= cursor.Before || entry.ID <= cursor.After || !matches(entry) {
				continue
			}
			if len(page.Entries) == RecapPageSize {
				page.Earlier = page.Earlier || step < 0
				page.Later = page.Later || step > 0
				break scan
			}
			page.Entries = append(page.Entries, entry)
		}
	}
	if step < 0 {
		slices.Reverse(page.Entries)
	}
	return page, nil
}

func (recap RecapSnapshot) Update(page RecapPage, matches func(Entry) bool) (RecapPage, bool) {
	total := recap.Len() + recap.Dropped
	if page.Later || page.through >= total {
		return page, true
	}
	start := len(recap.recent) - (total - page.through)
	if start < 0 {
		return RecapPage{}, false
	}
	entries := slices.Clone(page.Entries)
	for _, entry := range recap.recent[start:] {
		if matches(entry) {
			entries = append(entries, entry)
		}
	}
	if len(entries) > RecapPageSize {
		page.Earlier = true
		entries = entries[len(entries)-RecapPageSize:]
	}
	page.Entries, page.through = entries, total
	return page, true
}
