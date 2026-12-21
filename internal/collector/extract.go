package collector

import (
	"slices"
	"strings"
	"time"

	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/riot"
	"github.com/ArhamC/matchup-builds/internal/store"
)

// startWindow is how long after the game starts a purchase counts as a
// starting item.
const startWindow = 90 * time.Second

// remake is the shortest game we keep; shorter ones were remade.
const remake = 5 * time.Minute

// Extract reduces a match and its timeline to the champion player's game.
// It returns a reason instead when the game shouldn't be used.
func Extract(m *riot.Match, tl *riot.Timeline, puuid string, champion int, items map[int]ddragon.Item) (store.Game, string) {
	me, ok := Find(m, puuid)
	switch {
	case !ok:
		return store.Game{}, "player not in match"
	case me.ChampionID != champion:
		return store.Game{}, "played " + me.ChampionName
	case m.Info.QueueID != riot.RankedSolo:
		return store.Game{}, "not ranked solo"
	case time.Duration(m.Info.GameDuration)*time.Second < remake || me.GameEndedInEarlySurrender:
		return store.Game{}, "remake"
	}

	g := store.Game{
		MatchID:  m.Metadata.MatchID,
		PlayedAt: time.UnixMilli(m.Info.GameCreation),
		Patch:    patch(m.Info.GameVersion),
		Duration: int(m.Info.GameDuration),
		Position: me.TeamPosition,
		Win:      me.Win,
		Spells:   sorted([]int{me.Summoner1ID, me.Summoner2ID}),
	}
	for _, p := range m.Info.Participants {
		if p.TeamID == me.TeamID {
			continue
		}
		g.Enemies = append(g.Enemies, p.ChampionID)
		if me.TeamPosition != "" && p.TeamPosition == me.TeamPosition {
			g.LaneOpponent = p.ChampionID
		}
	}
	slices.Sort(g.Enemies)

	for _, s := range me.Perks.Styles {
		var perks []int
		for _, sel := range s.Selections {
			perks = append(perks, sel.Perk)
		}
		switch s.Description {
		case "primaryStyle":
			g.PrimaryStyle = s.Style
			g.Perks = append(perks, g.Perks...)
		case "subStyle":
			g.SubStyle = s.Style
			g.Perks = append(g.Perks, perks...)
		}
	}
	sp := me.Perks.StatPerks
	g.Shards = []int{sp.Offense, sp.Flex, sp.Defense}

	purchases := Purchases(tl, me.ParticipantID)
	for _, p := range purchases {
		it := items[p.item]
		switch {
		case p.at < startWindow && !it.Trinket:
			g.StartItems = append(g.StartItems, p.item)
		case it.Boots && g.Boots == 0:
			g.Boots = p.item
		case it.Completed && !slices.Contains(g.Core, p.item):
			g.Core = append(g.Core, p.item)
		}
	}
	slices.Sort(g.StartItems)
	g.SkillOrder = SkillOrder(tl, me.ParticipantID)
	return g, ""
}

// Find returns the participant with the given PUUID.
func Find(m *riot.Match, puuid string) (riot.Participant, bool) {
	for _, p := range m.Info.Participants {
		if p.PUUID == puuid {
			return p, true
		}
	}
	return riot.Participant{}, false
}

type purchase struct {
	item int
	at   time.Duration
}

// Purchases lists what a player bought, in order, without undone purchases.
func Purchases(tl *riot.Timeline, participant int) []purchase {
	var out []purchase
	for _, f := range tl.Info.Frames {
		for _, e := range f.Events {
			if e.ParticipantID != participant {
				continue
			}
			switch e.Type {
			case "ITEM_PURCHASED":
				out = append(out, purchase{e.ItemID, time.Duration(e.Timestamp) * time.Millisecond})
			case "ITEM_UNDO":
				// Undoing a purchase removes the most recent buy of that item.
				for i := len(out) - 1; i >= 0; i-- {
					if out[i].item == e.BeforeID {
						out = slices.Delete(out, i, i+1)
						break
					}
				}
			}
		}
	}
	return out
}

// SkillOrder returns the order the basic abilities were maxed, like "Q>E>W".
// An ability ranks higher the sooner it got its 5th point; in short games
// the one with more points (then the one levelled first) ranks higher.
func SkillOrder(tl *riot.Timeline, participant int) string {
	type skill struct {
		key    string
		points int
		first  int // when it got its first point
		maxed  int // when it got its 5th point
	}
	never := 1 << 30
	skills := []*skill{{"Q", 0, never, never}, {"W", 0, never, never}, {"E", 0, never, never}}
	n := 0
	for _, f := range tl.Info.Frames {
		for _, e := range f.Events {
			if e.Type != "SKILL_LEVEL_UP" || e.ParticipantID != participant || e.SkillSlot < 1 || e.SkillSlot > 3 {
				continue
			}
			if e.LevelUpType != "" && e.LevelUpType != "NORMAL" {
				continue // skips Evolve and similar
			}
			n++
			s := skills[e.SkillSlot-1]
			s.points++
			if s.points == 1 {
				s.first = n
			}
			if s.points == 5 {
				s.maxed = n
			}
		}
	}
	if n == 0 {
		return ""
	}
	slices.SortStableFunc(skills, func(a, b *skill) int {
		if a.maxed != b.maxed {
			return a.maxed - b.maxed
		}
		if a.points != b.points {
			return b.points - a.points
		}
		return a.first - b.first
	})
	keys := make([]string, len(skills))
	for i, s := range skills {
		keys[i] = s.key
	}
	return strings.Join(keys, ">")
}

// patch turns "16.24.846.9498" into "16.24".
func patch(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return version
	}
	return parts[0] + "." + parts[1]
}

func sorted(xs []int) []int {
	slices.Sort(xs)
	return xs
}
