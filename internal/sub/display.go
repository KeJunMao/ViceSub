package sub

import (
	"math"
	"sort"
	"strings"
	"time"
)

type Kind int

const (
	Radio Kind = iota
	Podcast
	Music
	NPC
	Police
	Count
)

var Names = [Count]string{"电台", "播客", "双语歌词", "路人对白", "警用电台"}

type Style struct {
	Enabled      bool
	Language     string
	Size         int
	Color        string
	Left, Top    int
	Offset       int
	ExtraSeconds int
}
type Styles [Count]Style

func Defaults() Styles {
	return Styles{
		{true, "简中", 26, "#FFFFFF", 50, 10, 0, 0},
		{true, "简中", 26, "#FFFFFF", 50, 10, 0, 0},
		{true, "双语", 23, "#FFFFFF", 82, 50, 0, 0},
		{true, "简中", 26, "#FFFFFF", 50, 91, 0, 0},
		{true, "简中", 21, "#FFFFFF", 16, 14, 0, 10},
	}
}

type Cue struct {
	Start, End                   float64
	Source, Chinese, Traditional string
}

func (cue Cue) Text(language string) string {
	zh := strings.TrimSpace(cue.Chinese)
	src := strings.TrimSpace(cue.Source)
	if (language == "繁中" || language == "繁双语") && cue.Traditional != "" {
		zh = cue.Traditional
	}
	if zh == "" || language == "原文" && src != "" {
		return src
	}
	if (language == "双语" || language == "繁双语") && src != "" && src != zh {
		return zh + "\n" + src
	}
	return zh
}

type Track struct {
	ID       int
	Audio    string
	Title    string
	Duration float64
	Cues     []Cue
}
type Play struct {
	Track *Track
	Start time.Time
}
type Plays [Count]Play

type Card struct {
	Lines          [3]string
	Opacity, Shift float64
	RowOpacity     [3]float64
}
type Cards [Count]Card

func (track *Track) lyrics(index int, elapsed float64, language string) Card {
	cues := track.Cues
	if elapsed < 0 || elapsed >= track.Duration || len(cues) == 0 {
		return Card{}
	}
	if index < 0 {
		return Card{Lines: [3]string{track.Title, cues[0].Text(language)}, Opacity: .76}
	}
	cue := cues[index]
	next := index + 1
	if elapsed >= cue.End && next == len(cues) {
		return Card{}
	}
	card := Card{Opacity: 1}
	card.Lines[1] = cue.Text(language)
	if next < len(cues) {
		card.Lines[2] = cues[next].Text(language)
	}
	if index > 0 {
		card.Lines[0] = cues[index-1].Text(language)
		card.Shift = math.Pow(max(0, 1-(elapsed-cue.Start)/.25), 3)
	}
	if elapsed >= cue.End {
		card.Opacity = .76
	} else if next == len(cues) {
		card.Opacity = min(1, (cue.End-elapsed)/.14)
	}
	return card
}

func (plays Plays) View(now time.Time, styles Styles) Cards {
	var cards Cards
	for kind, play := range plays {
		style := styles[kind]
		if Kind(kind) == Police || play.Track == nil || !style.Enabled {
			continue
		}
		elapsed := now.Sub(play.Start).Seconds() - float64(style.Offset)/1000
		cues := play.Track.Cues
		index := sort.Search(len(cues), func(index int) bool { return cues[index].Start > elapsed }) - 1
		if Kind(kind) == Music {
			cards[kind] = play.Track.lyrics(index, elapsed, style.Language)
			continue
		}
		if index < 0 || elapsed >= cues[index].End {
			continue
		}
		cue := cues[index]
		age := elapsed - cue.Start
		fade := min(.14, (cue.End-cue.Start)/3)
		enter, leave := age/fade, (cue.End-elapsed)/fade
		if index > 0 && cues[index-1].End >= cue.Start-.04 {
			enter = 1
		}
		if index+1 < len(cues) && cues[index+1].Start <= cue.End+.04 {
			leave = 1
		}
		card := Card{Opacity: min(1, enter, leave)}
		card.Lines[1] = cue.Text(style.Language)
		cards[kind] = card
	}
	if cards[Podcast].Lines[1] != "" {
		cards[Radio] = Card{}
	}
	return cards
}
