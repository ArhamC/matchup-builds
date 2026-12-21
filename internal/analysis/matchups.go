package analysis

import (
	"slices"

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
