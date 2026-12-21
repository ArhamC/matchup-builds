package analysis

import (
	"math"
	"slices"
	"testing"

	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/store"
)

const (
	darius = 122
	teemo  = 17
	rylai  = 3116
	proto  = 2525
	jaksho = 6665
	sunf   = 3068
	grasp  = 8437
	conq   = 8010
)

// game makes a Singed game against a lane opponent with a keystone and
// finished items in buy order.
func game(opp int, win bool, keystone int, core ...int) store.Game {
	return store.Game{
		Win: win, LaneOpponent: opp, Enemies: []int{opp},
		PrimaryStyle: 8400, Perks: []int{keystone, 1, 2, 3, 4, 5}, Shards: []int{5008, 5008, 5011},
		Spells: []int{4, 6}, StartItems: []int{1056, 2003}, Boots: 3009, Core: core, SkillOrder: "Q>E>W",
	}
}

func repeat(n int, g store.Game) []store.Game {
	out := make([]store.Game, n)
	for i := range out {
		out[i] = g
	}
	return out
}

func TestSmallSamplesDontWin(t *testing.T) {
	var games []store.Game
	// Grasp: 12 wins out of 20 (60%). Conqueror: 2 out of 2 (100%).
	games = append(games, repeat(12, game(darius, true, grasp, rylai))...)
	games = append(games, repeat(8, game(darius, false, grasp, rylai))...)
	games = append(games, repeat(2, game(darius, true, conq, rylai))...)

	b := Recommend(games, VsChampion(darius))
	if b.Games != 22 {
		t.Fatalf("games = %d", b.Games)
	}
	if b.Keystones[0].IDs[0] != grasp {
		t.Errorf("best keystone = %d; 2-0 Conqueror shouldn't beat 12-8 Grasp", b.Keystones[0].IDs[0])
	}
	if k := b.Keystones[1]; k.WinRate != 100 || k.Games != 2 || math.Abs(k.PickRate-100*2.0/22) > 1e-9 {
		t.Errorf("conqueror stat = %+v", k)
	}
	if len(b.Runes) != 2 || b.Runes[0].Perks[0] != grasp || b.Runes[0].PrimaryStyle != 8400 {
		t.Errorf("rune pages = %+v", b.Runes)
	}
}

func TestOnlyMatchingGamesCount(t *testing.T) {
	games := []store.Game{game(darius, true, grasp, rylai), game(teemo, false, conq, sunf)}
	b := Recommend(games, VsChampion(teemo))
	if b.Games != 1 || b.Keystones[0].IDs[0] != conq || b.WinRate != 0 {
		t.Errorf("vs Teemo = %+v", b)
	}
	if empty := Recommend(games, VsChampion(1)); empty.Games != 0 || empty.Runes == nil || len(empty.Runes) != 0 || empty.Path == nil {
		t.Errorf("no games should give an empty build: %+v", empty)
	}
}

func TestPathFollowsWhatPlayersBuild(t *testing.T) {
	var games []store.Game
	// Players who start Rylai's go Protoplasm next and win; Jak'Sho is
	// popular second overall only because Sunfire starters always buy it.
	games = append(games, repeat(10, game(darius, true, grasp, rylai, proto, jaksho))...)
	games = append(games, repeat(4, game(darius, false, grasp, rylai, jaksho))...)
	games = append(games, repeat(10, game(darius, false, grasp, sunf, jaksho))...)

	b := Recommend(games, VsChampion(darius))
	var got []int
	for _, s := range b.Path {
		got = append(got, s.Best.IDs[0])
	}
	if !slices.Equal(got, []int{rylai, proto, jaksho}) {
		t.Errorf("path = %v, want Rylai's > Protoplasm > Jak'Sho", got)
	}
	if b.Path[0].Alternatives[0].IDs[0] != sunf {
		t.Errorf("first slot alternatives = %+v", b.Path[0].Alternatives)
	}
	// The path never repeats an item.
	if slices.Contains(got[1:], got[0]) {
		t.Error("item repeated")
	}
}

func TestOtherStats(t *testing.T) {
	b := Recommend(repeat(3, game(darius, true, grasp, rylai)), VsChampion(darius))
	if b.Spells[0].Key != "4,6" || b.Start[0].Key != "1056,2003" || b.Boots[0].IDs[0] != 3009 || b.Skills[0].Key != "Q>E>W" {
		t.Errorf("build = %+v", b)
	}
}

var champs = map[int]ddragon.Champion{
	1:   {Key: 1, Name: "Annie", Tags: []string{"Mage"}, Damage: ddragon.AP, Ranged: true},
	103: {Key: 103, Name: "Ahri", Tags: []string{"Mage", "Assassin"}, Damage: ddragon.AP, Ranged: true},
	99:  {Key: 99, Name: "Lux", Tags: []string{"Mage", "Support"}, Damage: ddragon.AP, Ranged: true},
	54:  {Key: 54, Name: "Malphite", Tags: []string{"Tank", "Mage"}, Damage: ddragon.AP},
	32:  {Key: 32, Name: "Amumu", Tags: []string{"Tank", "Mage"}, Damage: ddragon.AP},
	122: {Key: 122, Name: "Darius", Tags: []string{"Fighter", "Tank"}, Damage: ddragon.AD},
	238: {Key: 238, Name: "Zed", Tags: []string{"Assassin"}, Damage: ddragon.AD},
	22:  {Key: 22, Name: "Ashe", Tags: []string{"Marksman"}, Damage: ddragon.AD, Ranged: true},
}

func TestTraits(t *testing.T) {
	got := Traits([]int{1, 103, 99, 54, 32}, champs)
	if !slices.Equal(got, []string{APHeavy, Tanky}) {
		t.Errorf("mage + tank team = %v", got)
	}
	if got := Traits([]int{122, 238, 22}, champs); len(got) != 0 {
		t.Errorf("mixed team = %v", got)
	}
}

func TestVsTeamPrefersSimilarGames(t *testing.T) {
	same := store.Game{LaneOpponent: 122, Enemies: []int{122, 238, 22, 103, 99}}
	similar := store.Game{LaneOpponent: 54, Enemies: []int{54, 1, 103, 99, 32}} // also AP heavy
	unrelated := store.Game{LaneOpponent: 17, Enemies: []int{17}}

	w := VsTeam(Team{LaneOpponent: 122, Enemies: []int{238, 22, 103, 99}}, champs)
	if !(w(same) > w(similar) && w(similar) > 0 && w(unrelated) == 0) {
		t.Errorf("weights: same=%v similar=%v unrelated=%v", w(same), w(similar), w(unrelated))
	}
}

func TestMatchupsAndComps(t *testing.T) {
	var games []store.Game
	games = append(games, repeat(3, game(darius, true, grasp, rylai))...)
	games = append(games, game(teemo, false, conq, sunf))
	games[0].Enemies = []int{1, 103, 99, 54, 32}

	m := Matchups(games)
	if len(m) != 2 || m[0].Champion != darius || m[0].Games != 3 || m[0].Keystone != grasp || m[0].FirstItem != rylai || m[0].WinRate != 100 {
		t.Errorf("matchups = %+v", m)
	}
	comps := Comps(games, champs)
	if len(comps) != 2 || comps[0].Trait != APHeavy || comps[0].Games != 1 {
		t.Errorf("comps = %+v", comps)
	}
}
