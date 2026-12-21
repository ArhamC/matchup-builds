// Package analysis turns saved games into build and rune recommendations:
// against one lane opponent, or against a whole enemy team.
//
// "Best" means the highest win rate after adjusting for sample size: each
// option's record gets Prior extra games at the overall win rate. On top of
// that, options seen in fewer than MinGames games or MinShare of all games
// are "unreliable" and always rank below reliable ones, so an option that
// won its only two games can't beat one that wins 60% of 20.
package analysis

import (
	"slices"
	"strconv"
	"strings"

	"github.com/ArhamC/matchup-builds/internal/store"
)

// Prior is how many average games each option is padded with.
const Prior = 5.0

// MinGames and MinShare decide when an option has been seen enough to be
// recommended.
const (
	MinGames = 3
	MinShare = 0.15
)

// MinPathGames is the fewest games needed to trust a "what comes next"
// item choice; below it the path uses all games instead.
const MinPathGames = 3

// Stat is how one choice (a rune page, an item, spells...) performed.
type Stat struct {
	Key      string  `json:"key"`
	IDs      []int   `json:"ids"`
	Games    int     `json:"games"`    // games it appeared in
	Weight   float64 `json:"weight"`   // the same, weighted by similarity
	WinRate  float64 `json:"win_rate"` // 0-100, weighted
	PickRate float64 `json:"pick_rate"`
	Score    float64 `json:"score"`    // adjusted win rate, used for ranking
	Reliable bool    `json:"reliable"` // seen often enough to recommend
	wins     float64
}

// RunePage is a full rune setup.
type RunePage struct {
	PrimaryStyle int   `json:"primary_style"`
	SubStyle     int   `json:"sub_style"`
	Perks        []int `json:"perks"`
	Shards       []int `json:"shards"`
	Stat
}

// Slot is one step of the build path: the best item and the runners-up.
type Slot struct {
	Best         Stat   `json:"best"`
	Alternatives []Stat `json:"alternatives"`
}

// Build is a full recommendation.
type Build struct {
	Games     int        `json:"games"`
	Weight    float64    `json:"weight"`
	WinRate   float64    `json:"win_rate"`
	Runes     []RunePage `json:"runes"`
	Keystones []Stat     `json:"keystones"`
	Spells    []Stat     `json:"spells"`
	Start     []Stat     `json:"start"`
	Boots     []Stat     `json:"boots"`
	Path      []Slot     `json:"path"`
	Skills    []Stat     `json:"skills"`
}

// Weigher says how much a game should count (0 = not at all).
type Weigher func(store.Game) float64

// Recommend aggregates the games that weigh more than zero.
func Recommend(games []store.Game, weigh Weigher) Build {
	var used []weighted
	// Empty lists, not nil, so an empty build is still a valid shape in JSON.
	b := Build{Runes: []RunePage{}, Keystones: []Stat{}, Spells: []Stat{}, Start: []Stat{},
		Boots: []Stat{}, Path: []Slot{}, Skills: []Stat{}}
	var wins float64
	for _, g := range games {
		w := weigh(g)
		if w <= 0 {
			continue
		}
		used = append(used, weighted{g, w})
		b.Games++
		b.Weight += w
		if g.Win {
			wins += w
		}
	}
	if b.Games == 0 {
		return b
	}
	base := wins / b.Weight
	b.WinRate = 100 * base

	pages := map[string]*RunePage{}
	for _, u := range used {
		key := pageKey(u.g)
		if pages[key] == nil {
			pages[key] = &RunePage{PrimaryStyle: u.g.PrimaryStyle, SubStyle: u.g.SubStyle, Perks: u.g.Perks, Shards: u.g.Shards}
		}
	}
	runeStats := rank(used, base, b.Weight, func(g store.Game) []int { return []int{0} }, func(g store.Game) string { return pageKey(g) })
	for _, s := range runeStats {
		p := pages[s.Key]
		p.Stat = s
		p.Stat.IDs = p.Perks
		b.Runes = append(b.Runes, *p)
	}

	b.Keystones = rank(used, base, b.Weight, func(g store.Game) []int { return nonZero(g.Keystone()) }, nil)
	b.Spells = rank(used, base, b.Weight, func(g store.Game) []int { return g.Spells }, nil)
	b.Start = rank(used, base, b.Weight, func(g store.Game) []int { return g.StartItems }, nil)
	b.Boots = rank(used, base, b.Weight, func(g store.Game) []int { return nonZero(g.Boots) }, nil)
	b.Skills = rank(used, base, b.Weight, func(g store.Game) []int { return []int{0} }, func(g store.Game) string { return g.SkillOrder })
	b.Path = append(b.Path, path(used, base, 3)...)
	return b
}

type weighted struct {
	g store.Game
	w float64
}

// rank groups games by a choice and orders the choices best first. ids
// returns a game's choice; games where it's empty are left out. key, if
// set, groups by something other than the ids.
func rank(used []weighted, base, total float64, ids func(store.Game) []int, key func(store.Game) string) []Stat {
	stats := map[string]*Stat{}
	for _, u := range used {
		choice := ids(u.g)
		if len(choice) == 0 {
			continue
		}
		k := joinInts(choice)
		if key != nil {
			k = key(u.g)
			if k == "" {
				continue
			}
		}
		s := stats[k]
		if s == nil {
			s = &Stat{Key: k, IDs: choice}
			stats[k] = s
		}
		s.Games++
		s.Weight += u.w
		if u.g.Win {
			s.wins += u.w
		}
	}
	out := make([]Stat, 0, len(stats))
	for _, s := range stats {
		s.WinRate = 100 * s.wins / s.Weight
		s.PickRate = 100 * s.Weight / total
		s.Score = 100 * (s.wins + Prior*base) / (s.Weight + Prior)
		s.Reliable = s.Games >= MinGames && s.Weight >= MinShare*total
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b Stat) int {
		switch {
		case a.Reliable != b.Reliable:
			if a.Reliable {
				return -1
			}
			return 1
		case a.Score != b.Score:
			return cmpDesc(a.Score, b.Score)
		case a.Weight != b.Weight:
			return cmpDesc(a.Weight, b.Weight)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

// path picks finished items one slot at a time. Each slot's choice is made
// among games that started the same way, so the path is something players
// actually build, not just three individually popular items.
func path(used []weighted, base float64, slots int) []Slot {
	var chosen []int
	var out []Slot
	for slot := 0; slot < slots; slot++ {
		// Games that followed the path so far and got this far.
		var same []weighted
		var any []weighted
		for _, u := range used {
			if len(u.g.Core) <= slot {
				continue
			}
			any = append(any, u)
			if slices.Equal(u.g.Core[:slot], chosen) {
				same = append(same, u)
			}
		}
		pool := same
		if len(pool) < MinPathGames {
			pool = any // too few games went this exact way
		}
		if len(pool) == 0 {
			break
		}
		total := 0.0
		for _, u := range pool {
			total += u.w
		}
		options := rank(pool, base, total, func(g store.Game) []int {
			if it := g.Core[slot]; !slices.Contains(chosen, it) {
				return []int{it}
			}
			return nil
		}, nil)
		if len(options) == 0 {
			break
		}
		alts := options[1:]
		if len(alts) > 3 {
			alts = alts[:3]
		}
		out = append(out, Slot{Best: options[0], Alternatives: alts})
		chosen = append(chosen, options[0].IDs[0])
	}
	return out
}

func pageKey(g store.Game) string {
	if len(g.Perks) == 0 {
		return ""
	}
	return strconv.Itoa(g.PrimaryStyle) + "/" + strconv.Itoa(g.SubStyle) + ":" + joinInts(g.Perks) + ":" + joinInts(g.Shards)
}

func nonZero(id int) []int {
	if id == 0 {
		return nil
	}
	return []int{id}
}

func cmpDesc(a, b float64) int {
	if a > b {
		return -1
	}
	return 1
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}
