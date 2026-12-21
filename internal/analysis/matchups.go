package analysis

import (
	"slices"

	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/store"
)

// VsChampion counts only games against that lane opponent.
func VsChampion(champion int) Weigher {
	return func(g store.Game) float64 {
		if g.LaneOpponent == champion {
			return 1
		}
		return 0
	}
}

// Team describes an enemy team to plan against.
type Team struct {
	LaneOpponent int   // 0 if unknown
	Enemies      []int // up to five champions, may include the lane opponent
}

// VsTeam weighs every game by how much its enemy team looks like t:
// facing the same lane opponent counts most, then each shared enemy, then
// each shared trait (AP heavy, tanky...). Squaring makes close matches
// count far more than loose ones.
func VsTeam(t Team, champs map[int]ddragon.Champion) Weigher {
	enemies := t.Enemies
	if t.LaneOpponent != 0 && !slices.Contains(enemies, t.LaneOpponent) {
		enemies = append(slices.Clone(enemies), t.LaneOpponent)
	}
	traits := Traits(enemies, champs)
	return func(g store.Game) float64 {
		score := 0.0
		if t.LaneOpponent != 0 && g.LaneOpponent == t.LaneOpponent {
			score += 2
		}
		for _, e := range enemies {
			if slices.Contains(g.Enemies, e) {
				score++
			}
		}
		for _, tr := range Traits(g.Enemies, champs) {
			if slices.Contains(traits, tr) {
				score += 0.5
			}
		}
		if score < 1 {
			return 0
		}
		return score * score
	}
}

// Comp traits.
const (
	APHeavy     = "AP heavy"
	ADHeavy     = "AD heavy"
	Tanky       = "Tanky"
	Assassins   = "Assassins"
	Bruisers    = "Bruisers"
	RangedHeavy = "Ranged heavy"
)

// AllTraits lists every trait, in display order.
var AllTraits = []string{APHeavy, ADHeavy, Tanky, Bruisers, Assassins, RangedHeavy}

// Traits describes an enemy team from Data Dragon's champion info.
func Traits(enemies []int, champs map[int]ddragon.Champion) []string {
	var ap, ad, tanks, assassins, fighters, ranged int
	for _, e := range enemies {
		c, ok := champs[e]
		if !ok {
			continue
		}
		switch c.Damage {
		case ddragon.AP:
			ap++
		case ddragon.AD:
			ad++
		}
		if len(c.Tags) > 0 {
			switch c.Tags[0] {
			case "Tank":
				tanks++
			case "Fighter":
				fighters++
			}
		}
		if slices.Contains(c.Tags, "Assassin") {
			assassins++
		}
		if c.Ranged {
			ranged++
		}
	}
	var out []string
	if ap >= 3 {
		out = append(out, APHeavy)
	}
	if ad >= 4 {
		out = append(out, ADHeavy)
	}
	if tanks >= 2 {
		out = append(out, Tanky)
	}
	if fighters >= 3 {
		out = append(out, Bruisers)
	}
	if assassins >= 2 {
		out = append(out, Assassins)
	}
	if ranged >= 4 {
		out = append(out, RangedHeavy)
	}
	return out
}

// WithTrait counts only games whose enemy team has the trait.
func WithTrait(trait string, champs map[int]ddragon.Champion) Weigher {
	return func(g store.Game) float64 {
		if slices.Contains(Traits(g.Enemies, champs), trait) {
			return 1
		}
		return 0
	}
}

// Matchup is one row of the matchup table.
type Matchup struct {
	Champion  int     `json:"champion"`
	Games     int     `json:"games"`
	WinRate   float64 `json:"win_rate"`
	Keystone  int     `json:"keystone"`   // best keystone
	FirstItem int     `json:"first_item"` // best first item
}

// Matchups summarises every lane opponent, most played first.
func Matchups(games []store.Game) []Matchup {
	byChamp := map[int]bool{}
	for _, g := range games {
		if g.LaneOpponent != 0 {
			byChamp[g.LaneOpponent] = true
		}
	}
	var out []Matchup
	for champ := range byChamp {
		b := Recommend(games, VsChampion(champ))
		m := Matchup{Champion: champ, Games: b.Games, WinRate: b.WinRate}
		if len(b.Keystones) > 0 {
			m.Keystone = b.Keystones[0].IDs[0]
		}
		if len(b.Path) > 0 {
			m.FirstItem = b.Path[0].Best.IDs[0]
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Matchup) int {
		if a.Games != b.Games {
			return b.Games - a.Games
		}
		return a.Champion - b.Champion
	})
	return out
}

// CompRow is one row of the team comp table.
type CompRow struct {
	Trait     string  `json:"trait"`
	Games     int     `json:"games"`
	WinRate   float64 `json:"win_rate"`
	Keystone  int     `json:"keystone"`
	FirstItem int     `json:"first_item"`
}

// Comps summarises games by enemy team trait.
func Comps(games []store.Game, champs map[int]ddragon.Champion) []CompRow {
	var out []CompRow
	for _, trait := range AllTraits {
		b := Recommend(games, WithTrait(trait, champs))
		if b.Games == 0 {
			continue
		}
		row := CompRow{Trait: trait, Games: b.Games, WinRate: b.WinRate}
		if len(b.Keystones) > 0 {
			row.Keystone = b.Keystones[0].IDs[0]
		}
		if len(b.Path) > 0 {
			row.FirstItem = b.Path[0].Best.IDs[0]
		}
		out = append(out, row)
	}
	return out
}
