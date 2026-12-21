// Package collector gathers a champion's games from its best players. It
// finds them on the Challenger and Grandmaster ladders of each server,
// keeps those with a lot of mastery on the champion who still play it, and
// saves their recent ranked games on it.
package collector

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/riot"
	"github.com/ArhamC/matchup-builds/internal/store"
)

// RiotAPI is the part of the Riot client the collector uses.
type RiotAPI interface {
	Ladder(ctx context.Context, platform, tier string) ([]riot.LeagueEntry, error)
	ChampionMastery(ctx context.Context, platform, puuid string, champion int) (riot.Mastery, error)
	AccountByPUUID(ctx context.Context, region, puuid string) (riot.Account, error)
	MatchIDs(ctx context.Context, region, puuid string, q riot.MatchQuery) ([]string, error)
	Match(ctx context.Context, region, id string) (*riot.Match, error)
	Timeline(ctx context.Context, region, id string) (*riot.Timeline, error)
}

// Config says what to collect.
type Config struct {
	Champion       ddragon.Champion
	Platforms      []string      // servers to search, e.g. KR, EUW1, NA1
	Tiers          []string      // ladders to search: challenger, grandmaster, master
	MinMastery     int           // mastery points that make someone a main
	MaxPlayers     int           // how many of them to follow (highest LP first)
	GamesPerPlayer int           // newest ranked games to look at per player (max 100)
	Since          time.Time     // ignore games (and players inactive) before this
	MinPatch       string        // ignore games before this patch, e.g. "16.22"
	RecheckAfter   time.Duration // how long a mastery lookup stays valid
}

// Collector runs collections.
type Collector struct {
	Riot   RiotAPI
	Store  *store.Store
	Items  map[int]ddragon.Item
	Logger *slog.Logger
	Config Config
	now    func() time.Time
}

// Result summarises a run.
type Result struct {
	Players  int
	NewGames int
	Skipped  int
}

// Run collects once. It stops early only if the API key is rejected or ctx
// is cancelled; problems with single players or games are logged and skipped.
func (c *Collector) Run(ctx context.Context) (Result, error) {
	var res Result
	players, err := c.FindPlayers(ctx)
	if err != nil {
		return res, err
	}
	c.Logger.Info("found players", "count", len(players))
	for _, p := range players {
		n, skipped, err := c.collectPlayer(ctx, p)
		res.NewGames += n
		res.Skipped += skipped
		if fatal(ctx, err) {
			return res, err
		}
		if err != nil {
			c.Logger.Warn("skipping player", "player", p.RiotID(), "err", err)
			continue
		}
		res.Players++
		if n > 0 {
			c.Logger.Info("collected games", "player", p.RiotID(), "new", n)
		}
	}
	return res, nil
}

// fatal reports errors that should stop the whole run.
func fatal(ctx context.Context, err error) bool {
	return errors.Is(err, riot.ErrBadKey) || (err != nil && ctx.Err() != nil)
}

type candidate struct {
	puuid, platform, tier string
	lp, mastery           int
}

// FindPlayers searches the ladders for the champion's mains, saves them
// with their current Riot ID, and returns the best MaxPlayers of them.
func (c *Collector) FindPlayers(ctx context.Context) ([]store.Player, error) {
	var found []candidate
	for _, platform := range c.Config.Platforms {
		for _, tier := range c.Config.Tiers {
			entries, err := c.Riot.Ladder(ctx, platform, tier)
			if fatal(ctx, err) {
				return nil, err
			}
			if err != nil {
				c.Logger.Warn("skipping ladder", "server", platform, "tier", tier, "err", err)
				continue
			}
			// Best players first, so a run cut short (Ctrl+C, an expired
			// key) has still covered the people who matter most. The
			// Master ladder alone has ~10,000 players per server.
			slices.SortFunc(entries, func(a, b riot.LeagueEntry) int { return b.LeaguePoints - a.LeaguePoints })
			before := len(found)
			for _, e := range entries {
				m, err := c.mastery(ctx, platform, e.PUUID)
				if fatal(ctx, err) {
					return nil, err
				}
				if err != nil {
					c.Logger.Warn("mastery lookup failed", "err", err)
					continue
				}
				if m.Mastery >= c.Config.MinMastery && !m.LastPlay.Before(c.Config.Since) {
					found = append(found, candidate{e.PUUID, platform, riot.LadderTiers[tier], e.LeaguePoints, m.Mastery})
				}
			}
			c.Logger.Info("searched ladder", "server", platform, "tier", tier,
				"players", len(entries), "mains", len(found)-before)
		}
	}

	slices.SortFunc(found, func(a, b candidate) int { return b.lp - a.lp })
	if len(found) > c.Config.MaxPlayers {
		found = found[:c.Config.MaxPlayers]
	}

	var players []store.Player
	for _, f := range found {
		p, err := c.savePlayer(ctx, f)
		if fatal(ctx, err) {
			return nil, err
		}
		if err != nil {
			c.Logger.Warn("skipping player", "puuid", f.puuid, "err", err)
			continue
		}
		players = append(players, p)
	}
	if len(players) == 0 {
		return nil, errors.New("no mains of this champion found on the ladders; try lowering MIN_MASTERY")
	}
	return players, nil
}

// mastery looks up champion mastery, using a recent cached answer if any.
func (c *Collector) mastery(ctx context.Context, platform, puuid string) (store.Checked, error) {
	now := c.clock()
	if cached, ok, err := c.Store.MasteryChecked(ctx, puuid); err != nil || (ok && now.Sub(cached.CheckedAt) < c.Config.RecheckAfter) {
		return cached, err
	}
	m, err := c.Riot.ChampionMastery(ctx, platform, puuid, c.Config.Champion.Key)
	if err != nil {
		return store.Checked{}, err
	}
	checked := store.Checked{Mastery: m.ChampionPoints, LastPlay: time.UnixMilli(m.LastPlayTime), CheckedAt: now}
	return checked, c.Store.SaveMastery(ctx, puuid, checked)
}

// savePlayer stores a main with their Riot ID (looked up once).
func (c *Collector) savePlayer(ctx context.Context, f candidate) (store.Player, error) {
	p, known, err := c.Store.PlayerByPUUID(ctx, f.puuid)
	if err != nil {
		return p, err
	}
	if !known {
		region, err := riot.AccountRegion(f.platform)
		if err != nil {
			return p, err
		}
		acct, err := c.Riot.AccountByPUUID(ctx, region, f.puuid)
		if err != nil {
			return p, err
		}
		p = store.Player{PUUID: f.puuid, GameName: acct.GameName, TagLine: acct.TagLine}
	}
	p.Platform, p.Tier, p.LP, p.Mastery = f.platform, f.tier, f.lp, f.mastery
	return c.Store.SavePlayer(ctx, p)
}

func (c *Collector) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Collector) collectPlayer(ctx context.Context, p store.Player) (added, skipped int, err error) {
	region, err := riot.MatchRegion(p.Platform)
	if err != nil {
		return 0, 0, err
	}
	ids, err := c.Riot.MatchIDs(ctx, region, p.PUUID, riot.MatchQuery{
		Queue: riot.RankedSolo, StartTime: c.Config.Since, Count: c.Config.GamesPerPlayer,
	})
	if err != nil {
		return 0, 0, err
	}
	// Match ids come newest first: once a game is too old, the rest are too.
	for _, id := range ids {
		known, err := c.Store.Known(ctx, id)
		if err != nil {
			return added, skipped, err
		}
		if known {
			continue
		}
		ok, err := c.collectMatch(ctx, region, id, p)
		if errors.Is(err, errOldPatch) {
			break
		}
		if fatal(ctx, err) {
			return added, skipped, err
		}
		if err != nil {
			c.Logger.Warn("skipping match", "match", id, "err", err)
			continue
		}
		if ok {
			added++
		} else {
			skipped++
		}
	}
	return added, skipped, nil
}

// errOldPatch means a game is from before the patches we keep.
var errOldPatch = errors.New("game is from an older patch")

// collectMatch saves one match if the player was on the champion.
func (c *Collector) collectMatch(ctx context.Context, region, id string, p store.Player) (bool, error) {
	m, err := c.Riot.Match(ctx, region, id)
	if err != nil {
		return false, err
	}
	if c.Config.MinPatch != "" && ddragon.ComparePatches(ddragon.Patch(m.Info.GameVersion), c.Config.MinPatch) < 0 {
		// Remember it so it's never downloaded again. Later runs pass it
		// and stop at the next older game, which costs one call per player.
		if err := c.Store.Skip(ctx, id, "old patch"); err != nil {
			return false, err
		}
		return false, errOldPatch
	}
	// Check the champion before paying for the (large) timeline request.
	if me, ok := Find(m, p.PUUID); !ok || me.ChampionID != c.Config.Champion.Key {
		reason := "player not in match"
		if ok {
			reason = "played " + me.ChampionName
		}
		return false, c.Store.Skip(ctx, id, reason)
	}
	tl, err := c.Riot.Timeline(ctx, region, id)
	if err != nil {
		return false, err
	}
	g, reason := Extract(m, tl, p.PUUID, c.Config.Champion.Key, c.Items)
	if reason != "" {
		return false, c.Store.Skip(ctx, id, reason)
	}
	g.PlayerID = p.ID
	return true, c.Store.AddGame(ctx, g)
}
