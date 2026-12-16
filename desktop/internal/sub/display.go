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
	ShowRole     bool
	Language     string
	Size         int
	Color        string
	Transparency int
	Left, Top    int
	Offset       int
	ExtraSeconds int
}
type Styles [Count]Style

func Defaults() Styles {
	return Styles{
		Radio:   {Enabled: true, Language: "简中", Size: 26, Color: "#FFFFFF", Left: 50, Top: 10},
		Podcast: {Enabled: true, Language: "简中", Size: 26, Color: "#FFFFFF", Left: 50, Top: 10},
		Music:   {Enabled: true, Language: "双语", Size: 23, Color: "#FFFFFF", Left: 82, Top: 50},
		NPC:     {Enabled: true, Language: "简中", Size: 26, Color: "#FFFFFF", Left: 50, Top: 91},
		Police:  {Enabled: true, ShowRole: true, Language: "简中", Size: 21, Color: "#FFFFFF", Left: 16, Top: 14},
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
	Role     DispatchRole
	Duration float64
	Cues     []Cue
}
type Play struct {
	Track *Track
	Start time.Time
}
type Plays [Count]Play

type Card struct {
	Dispatch       [3]DispatchMessage
	Lines          [3]string
	Role           DispatchRole
	Opacity, Shift float64
	play           Play
	index          int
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
	}
	if next == len(cues) {
		card.Opacity *= min(1, (track.Duration-elapsed)/.14)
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
			if index >= 0 && cards[kind].Opacity > 0 {
				cards[kind].play, cards[kind].index = play, index
			}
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
		card := Card{Opacity: min(1, enter, leave), play: play, index: index}
		card.Lines[1] = cue.Text(style.Language)
		cards[kind] = card
	}
	if cards[Podcast].Lines[1] != "" {
		cards[Radio] = Card{}
	}
	return cards
}

func (plays Plays) NextChange(now time.Time, styles Styles) (time.Duration, bool) {
	var earliest time.Duration
	pending := false
	consider := func(seconds float64) {
		if seconds <= 0 {
			earliest, pending = 0, true
			return
		}
		wait := time.Duration(seconds * float64(time.Second))
		if !pending || wait < earliest {
			earliest, pending = wait, true
		}
	}
	for kind, play := range plays {
		style := styles[kind]
		if Kind(kind) == Police || play.Track == nil || !style.Enabled {
			continue
		}
		cues := play.Track.Cues
		if len(cues) == 0 {
			continue
		}
		elapsed := now.Sub(play.Start).Seconds() - float64(style.Offset)/1000
		index := sort.Search(len(cues), func(index int) bool { return cues[index].Start > elapsed }) - 1
		if Kind(kind) == Music {
			if elapsed < 0 {
				consider(-elapsed)
				continue
			}
			if elapsed >= play.Track.Duration {
				continue
			}
			if index < 0 {
				consider(min(cues[0].Start, play.Track.Duration) - elapsed)
				continue
			}
			cue := cues[index]
			if index > 0 && elapsed < cue.Start+.25 {
				return 0, true
			}
			if index+1 == len(cues) && elapsed >= play.Track.Duration-.14 {
				return 0, true
			}
			if elapsed < cue.End {
				consider(cue.End - elapsed)
			}
			if index+1 < len(cues) && cues[index+1].Start > elapsed {
				consider(cues[index+1].Start - elapsed)
			}
			if index+1 == len(cues) {
				consider(play.Track.Duration - .14 - elapsed)
			}
			continue
		}
		if index < 0 {
			consider(cues[0].Start - elapsed)
			continue
		}
		cue := cues[index]
		if elapsed < cue.End {
			fade := min(.14, (cue.End-cue.Start)/3)
			continuousPrev := index > 0 && cues[index-1].End >= cue.Start-.04
			continuousNext := index+1 < len(cues) && cues[index+1].Start <= cue.End+.04
			if !continuousPrev && fade > 0 && elapsed < cue.Start+fade {
				return 0, true
			}
			leaveStart := cue.End
			if continuousNext {
				leaveStart = min(leaveStart, cues[index+1].Start)
			}
			if !continuousNext && fade > 0 {
				leaveStart = cue.End - fade
			}
			if elapsed >= leaveStart {
				return 0, true
			}
			consider(leaveStart - elapsed)
			continue
		}
		if index+1 < len(cues) {
			consider(cues[index+1].Start - elapsed)
		}
	}
	return earliest, pending
}
