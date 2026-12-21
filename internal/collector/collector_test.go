package collector

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/riot"
	"github.com/ArhamC/matchup-builds/internal/store"
)

const singed = 27

var items = map[int]ddragon.Item{
	1001: {ID: 1001, Name: "Boots"},
	1056: {ID: 1056, Name: "Doran's Ring"},
	2003: {ID: 2003, Name: "Health Potion"},
	3340: {ID: 3340, Name: "Stealth Ward", Trinket: true},
	3009: {ID: 3009, Name: "Boots of Swiftness", Boots: true},
	3116: {ID: 3116, Name: "Rylai's", Completed: true},
	2525: {ID: 2525, Name: "Protoplasm Harness", Completed: true},
	6665: {ID: 6665, Name: "Jak'Sho", Completed: true},
	3068: {ID: 3068, Name: "Sunfire", Completed: true},
}

// match builds a ranked game: participant 1 (puuid "me") plays the given
// champion top for team 100 against Darius (122) and four others.
func match(id string, champion int) *riot.Match {
	m := &riot.Match{}
	m.Metadata.MatchID = id
	m.Info.GameCreation = 1_797_000_000_000
	m.Info.GameDuration = 1900
	m.Info.GameVersion = "16.24.846.9498"
	m.Info.QueueID = riot.RankedSolo
	positions := []string{"TOP", "JUNGLE", "MIDDLE", "BOTTOM", "UTILITY"}
	allies := []int{champion, 64, 103, 81, 412}
	enemies := []int{122, 120, 7, 222, 89}
	for i := 0; i < 10; i++ {
		p := riot.Participant{ParticipantID: i + 1, TeamPosition: positions[i%5], PUUID: "other"}
		if i < 5 {
			p.TeamID, p.ChampionID, p.Win = 100, allies[i], true
		} else {
			p.TeamID, p.ChampionID = 200, enemies[i-5]
		}
		m.Info.Participants = append(m.Info.Participants, p)
	}
	me := &m.Info.Participants[0]
	me.PUUID, me.ChampionName = "me", "Singed"
	me.Summoner1ID, me.Summoner2ID = 14, 4
	me.Perks.StatPerks.Offense, me.Perks.StatPerks.Flex, me.Perks.StatPerks.Defense = 5008, 5010, 5011
	me.Perks.Styles = []struct {
		Description string `json:"description"`
		Style       int    `json:"style"`
		Selections  []struct {
			Perk int `json:"perk"`
		} `json:"selections"`
	}{
		{Description: "subStyle", Style: 8300, Selections: []struct {
			Perk int `json:"perk"`
		}{{8304}, {8347}}},
		{Description: "primaryStyle", Style: 8400, Selections: []struct {
			Perk int `json:"perk"`
		}{{8437}, {8446}, {8444}, {8242}}},
	}
	return m
}

func timeline(events ...riot.Event) *riot.Timeline {
	tl := &riot.Timeline{}
	tl.Info.Frames = append(tl.Info.Frames, struct {
		Events []riot.Event `json:"events"`
	}{Events: events})
	return tl
}

func buy(sec int64, item int) riot.Event {
	return riot.Event{Type: "ITEM_PURCHASED", Timestamp: sec * 1000, ParticipantID: 1, ItemID: item}
}

func skill(slot int) riot.Event {
	return riot.Event{Type: "SKILL_LEVEL_UP", ParticipantID: 1, SkillSlot: slot, LevelUpType: "NORMAL"}
}

func fullTimeline() *riot.Timeline {
	events := []riot.Event{
		buy(4, 3340), buy(5, 1056), buy(5, 2003),
		{Type: "ITEM_PURCHASED", Timestamp: 6000, ParticipantID: 2, ItemID: 3116}, // someone else
		buy(300, 1001), buy(500, 3068),
		{Type: "ITEM_UNDO", Timestamp: 505000, ParticipantID: 1, BeforeID: 3068},
		buy(510, 3116), buy(700, 3009), buy(900, 2525), buy(1300, 6665), buy(1500, 3116),
	}
	// Q, E, W, Q, Q, R, Q, E, Q, E, R, E, E, W, W...
	for _, s := range []int{1, 3, 2, 1, 1, 4, 1, 3, 1, 3, 4, 3, 3, 2, 2} {
		events = append(events, skill(s))
	}
	return timeline(events...)
}

func TestExtract(t *testing.T) {
	g, reason := Extract(match("EUW1_1", singed), fullTimeline(), "me", singed, items)
	if reason != "" {
		t.Fatalf("skipped: %s", reason)
	}
	want := store.Game{
		MatchID: "EUW1_1", PlayedAt: time.UnixMilli(1_797_000_000_000), Patch: "16.24",
		Duration: 1900, Position: "TOP", Win: true, LaneOpponent: 122,
		Enemies:      []int{7, 89, 120, 122, 222},
		PrimaryStyle: 8400, SubStyle: 8300,
		Perks:      []int{8437, 8446, 8444, 8242, 8304, 8347},
		Shards:     []int{5008, 5010, 5011},
		Spells:     []int{4, 14},
		StartItems: []int{1056, 2003},       // no ward
		Boots:      3009,                    // not plain Boots
		Core:       []int{3116, 2525, 6665}, // Sunfire was undone, Rylai's counted once
		SkillOrder: "Q>E>W",
	}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("got  %+v\nwant %+v", g, want)
	}
}

func TestExtractSkips(t *testing.T) {
	if _, r := Extract(match("x", 122), fullTimeline(), "me", singed, items); r != "played Singed" && r == "" {
		t.Errorf("other champion: reason %q", r)
	}
	if _, r := Extract(match("x", singed), fullTimeline(), "nobody", singed, items); r == "" {
		t.Error("missing player should be skipped")
	}
	m := match("x", singed)
	m.Info.GameDuration = 200
	if _, r := Extract(m, fullTimeline(), "me", singed, items); r != "remake" {
		t.Errorf("short game: reason %q", r)
	}
	m = match("x", singed)
	m.Info.QueueID = 400
	if _, r := Extract(m, fullTimeline(), "me", singed, items); r == "" {
		t.Error("normal draft game should be skipped")
	}
}

func TestSkillOrderShortGame(t *testing.T) {
	// Nothing maxed yet: most points first, ties by which came first.
	if got := SkillOrder(timeline(skill(3), skill(1), skill(3), skill(2)), 1); got != "E>Q>W" {
		t.Errorf("got %s", got)
	}
	if got := SkillOrder(timeline(), 1); got != "" {
		t.Errorf("no skills: %q", got)
	}
}

// ---------- the whole run, with a fake Riot API ----------

type fakeRiot struct {
	matches      map[string]*riot.Match
	masteryCalls int
	checked      []string // PUUIDs in the order their mastery was looked up
	fetched      []string // match ids downloaded
	timelines    int
	badKey       bool
}

func (f *fakeRiot) Ladder(_ context.Context, platform, tier string) ([]riot.LeagueEntry, error) {
	if f.badKey {
		return nil, riot.ErrBadKey
	}
	if platform == "EUW1" && tier == "challenger" {
		return []riot.LeagueEntry{
			{PUUID: "me", LeaguePoints: 1500},
			{PUUID: "tourist", LeaguePoints: 2000}, // played Singed once
			{PUUID: "retired", LeaguePoints: 1800}, // main, but hasn't played in ages
		}, nil
	}
	return nil, nil
}

func (f *fakeRiot) ChampionMastery(_ context.Context, _, puuid string, _ int) (riot.Mastery, error) {
	f.masteryCalls++
	f.checked = append(f.checked, puuid)
	recent := time.Now().Add(-time.Hour).UnixMilli()
	switch puuid {
	case "me":
		return riot.Mastery{ChampionPoints: 1_600_000, LastPlayTime: recent}, nil
	case "tourist":
		return riot.Mastery{ChampionPoints: 3_000, LastPlayTime: recent}, nil
	case "retired":
		return riot.Mastery{ChampionPoints: 2_000_000, LastPlayTime: 1}, nil
	}
	return riot.Mastery{}, nil
}

func (f *fakeRiot) AccountByPUUID(_ context.Context, _, puuid string) (riot.Account, error) {
	return riot.Account{PUUID: puuid, GameName: "Igrek", TagLine: "Fem"}, nil
}

func (f *fakeRiot) MatchIDs(context.Context, string, string, riot.MatchQuery) ([]string, error) {
	return []string{"EUW1_1", "EUW1_2", "EUW1_3"}, nil
}

func (f *fakeRiot) Match(_ context.Context, _, id string) (*riot.Match, error) {
	f.fetched = append(f.fetched, id)
	if m, ok := f.matches[id]; ok {
		return m, nil
	}
	return nil, riot.ErrNotFound
}

func (f *fakeRiot) Timeline(context.Context, string, string) (*riot.Timeline, error) {
	f.timelines++
	return fullTimeline(), nil
}

func newCollector(t *testing.T, r *fakeRiot) *Collector {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Collector{
		Riot: r, Store: st, Items: items,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: Config{
			Champion:  ddragon.Champion{Key: singed, ID: "Singed"},
			Platforms: []string{"EUW1", "KR"}, Tiers: []string{"challenger", "grandmaster"},
			MinMastery: 250_000, MaxPlayers: 10, GamesPerPlayer: 20,
			Since: time.Now().Add(-30 * 24 * time.Hour), RecheckAfter: 7 * 24 * time.Hour,
		},
	}
}

func TestRun(t *testing.T) {
	r := &fakeRiot{matches: map[string]*riot.Match{
		"EUW1_1": match("EUW1_1", singed),
		"EUW1_2": match("EUW1_2", 79), // played Gragas
		// EUW1_3 is missing: logged and skipped
	}}
	c := newCollector(t, r)

	res, err := c.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Players != 1 || res.NewGames != 1 || res.Skipped != 1 {
		t.Errorf("result = %+v (only the active main should be followed)", res)
	}
	if r.timelines != 1 {
		t.Errorf("fetched %d timelines; the Gragas game shouldn't need one", r.timelines)
	}
	if !slices.Equal(r.checked, []string{"tourist", "retired", "me"}) {
		t.Errorf("checked %v; want highest LP first", r.checked)
	}
	players, _ := c.Store.Players(context.Background())
	if len(players) != 1 || players[0].RiotID() != "Igrek#Fem" || players[0].Tier != "CHALLENGER" || players[0].Mastery != 1_600_000 {
		t.Errorf("players = %+v", players)
	}

	// A second run reuses the mastery lookups and downloads nothing new.
	r.timelines, r.masteryCalls = 0, 0
	res, _ = c.Run(context.Background())
	if res.NewGames != 0 || res.Skipped != 0 || r.timelines != 0 || r.masteryCalls != 0 {
		t.Errorf("second run = %+v, timelines %d, mastery calls %d", res, r.timelines, r.masteryCalls)
	}

	games, _ := c.Store.Games(context.Background(), time.Time{})
	if len(games) != 1 || games[0].PlayerID != players[0].ID {
		t.Errorf("saved %+v", games)
	}
}

func TestRunStopsAtOlderPatches(t *testing.T) {
	old := match("EUW1_2", singed)
	old.Info.GameVersion = "16.21.500.1"
	r := &fakeRiot{matches: map[string]*riot.Match{
		"EUW1_1": match("EUW1_1", singed), // 16.24
		"EUW1_2": old,
		"EUW1_3": match("EUW1_3", singed), // never reached: ids are newest first
	}}
	c := newCollector(t, r)
	c.Config.MinPatch = "16.22"

	res, err := c.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.NewGames != 1 || !slices.Equal(r.fetched, []string{"EUW1_1", "EUW1_2"}) {
		t.Errorf("result %+v, fetched %v", res, r.fetched)
	}
}

func TestRunStopsOnBadKey(t *testing.T) {
	c := newCollector(t, &fakeRiot{badKey: true})
	if _, err := c.Run(context.Background()); !errors.Is(err, riot.ErrBadKey) {
		t.Errorf("err = %v", err)
	}
}

func TestRunWithNoMains(t *testing.T) {
	c := newCollector(t, &fakeRiot{})
	c.Config.MinMastery = 10_000_000
	if _, err := c.Run(context.Background()); err == nil {
		t.Error("expected an error when nobody qualifies")
	}
}
