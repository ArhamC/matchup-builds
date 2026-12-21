package store

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPlayers(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	p, err := s.SavePlayer(ctx, Player{PUUID: "p1", GameName: "Igrek", TagLine: "Fem", Platform: "EUW1", LP: 2000})
	if err != nil || p.ID == 0 {
		t.Fatalf("save: %+v, %v", p, err)
	}
	// Saving again (renamed, more LP) updates the same row.
	again, err := s.SavePlayer(ctx, Player{PUUID: "p1", GameName: "Igrek2", TagLine: "Fem", Platform: "EUW1", LP: 2360, Mastery: 9})
	if err != nil || again.ID != p.ID {
		t.Fatalf("resave: %+v, %v", again, err)
	}
	s.SavePlayer(ctx, Player{PUUID: "p2", GameName: "vem", TagLine: "boy", Platform: "NA1", LP: 2061})

	players, err := s.Players(ctx)
	if err != nil || len(players) != 2 || players[0].LP != 2360 || players[0].RiotID() != "Igrek2#Fem" || players[0].Mastery != 9 {
		t.Fatalf("players: %+v, %v", players, err)
	}
	if got, ok, _ := s.PlayerByPUUID(ctx, "p2"); !ok || got.GameName != "vem" {
		t.Errorf("PlayerByPUUID = %+v, %v", got, ok)
	}
	if _, ok, _ := s.PlayerByPUUID(ctx, "nobody"); ok {
		t.Error("unknown PUUID found")
	}
}

func TestMasteryCache(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if _, ok, _ := s.MasteryChecked(ctx, "p1"); ok {
		t.Error("nothing cached yet")
	}
	c := Checked{Mastery: 1625028, LastPlay: time.UnixMilli(1_797_793_034_000), CheckedAt: time.UnixMilli(1_797_800_000_000)}
	if err := s.SaveMastery(ctx, "p1", c); err != nil {
		t.Fatal(err)
	}
	c.Mastery++
	s.SaveMastery(ctx, "p1", c)
	got, ok, err := s.MasteryChecked(ctx, "p1")
	if err != nil || !ok || got != c {
		t.Errorf("got %+v %v %v, want %+v", got, ok, err, c)
	}
}
func TestGamesRoundTrip(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	p, _ := s.SavePlayer(ctx, Player{PUUID: "p", GameName: "a", TagLine: "b", Platform: "NA1"})

	g := Game{
		MatchID: "NA1_1", PlayerID: p.ID, PlayedAt: time.UnixMilli(1_797_000_000_000), Patch: "16.24",
		Duration: 1800, Position: "TOP", Win: true, LaneOpponent: 122,
		Enemies: []int{122, 64, 103, 81, 412}, PrimaryStyle: 8400, SubStyle: 8300,
		Perks: []int{8437, 8446, 8444, 8242, 8304, 8347}, Shards: []int{5008, 5010, 5011},
		Spells: []int{4, 14}, StartItems: []int{1056, 2003}, Boots: 3009,
		Core: []int{3116, 2525, 6665}, SkillOrder: "Q>E>W",
	}
	if err := s.AddGame(ctx, g); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGame(ctx, g); err != nil {
		t.Fatalf("adding twice should be harmless: %v", err)
	}

	games, err := s.Games(ctx, time.Time{})
	if err != nil || len(games) != 1 {
		t.Fatalf("games: %d, %v", len(games), err)
	}
	if !reflect.DeepEqual(games[0], g) {
		t.Errorf("round trip changed the game:\n got %+v\nwant %+v", games[0], g)
	}
	if games[0].Keystone() != 8437 {
		t.Errorf("keystone = %d", games[0].Keystone())
	}

	if newer, _ := s.Games(ctx, g.PlayedAt.Add(time.Hour)); len(newer) != 0 {
		t.Error("since filter didn't apply")
	}
	if last, _ := s.LastGame(ctx); !last.Equal(g.PlayedAt) {
		t.Errorf("LastGame = %v", last)
	}
}

func TestKnownAndSkip(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if known, _ := s.Known(ctx, "EUW1_9"); known {
		t.Error("new match reported as known")
	}
	if err := s.Skip(ctx, "EUW1_9", "played Gragas"); err != nil {
		t.Fatal(err)
	}
	if known, _ := s.Known(ctx, "EUW1_9"); !known {
		t.Error("skipped match should be known")
	}
}
