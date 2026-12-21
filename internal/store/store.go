// Package store keeps players and their analysed games in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// Player is a top player whose games we collect.
type Player struct {
	ID       int64
	GameName string
	TagLine  string
	Platform string
	PUUID    string
	Tier     string
	LP       int
	Mastery  int // champion mastery points
}

// RiotID returns "Name#Tag".
func (p Player) RiotID() string { return p.GameName + "#" + p.TagLine }

// Game is one game of the champion, reduced to what the analysis needs.
type Game struct {
	MatchID      string
	PlayerID     int64
	PlayedAt     time.Time
	Patch        string // "16.24"
	Duration     int    // seconds
	Position     string // TOP, JUNGLE, MIDDLE, BOTTOM, UTILITY
	Win          bool
	LaneOpponent int   // champion key of the enemy in the same role, 0 if none
	Enemies      []int // all five enemy champion keys
	PrimaryStyle int
	SubStyle     int
	Perks        []int // keystone first: 4 primary runes, then 2 secondary
	Shards       []int // offense, flex, defense
	Spells       []int // summoner spells, sorted
	StartItems   []int // bought in the first 90 seconds, sorted
	Boots        int   // first boots bought, 0 if none
	Core         []int // finished items in the order they were bought
	SkillOrder   string
}

// Keystone is the first rune of the page.
func (g Game) Keystone() int {
	if len(g.Perks) == 0 {
		return 0
	}
	return g.Perks[0]
}

// Store wraps the database.
type Store struct{ db *sql.DB }

// Open opens (or creates) the database and brings its tables up to date.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

var migrations = []string{
	`CREATE TABLE players (
		id         INTEGER PRIMARY KEY,
		puuid      TEXT NOT NULL UNIQUE,
		game_name  TEXT NOT NULL,
		tag_line   TEXT NOT NULL,
		platform   TEXT NOT NULL,
		tier       TEXT NOT NULL DEFAULT '',
		lp         INTEGER NOT NULL DEFAULT 0,
		mastery    INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE games (
		match_id      TEXT PRIMARY KEY,
		player_id     INTEGER NOT NULL REFERENCES players(id),
		played_at     INTEGER NOT NULL,
		patch         TEXT NOT NULL,
		duration      INTEGER NOT NULL,
		position      TEXT NOT NULL,
		win           INTEGER NOT NULL,
		lane_opponent INTEGER NOT NULL,
		enemies       TEXT NOT NULL,
		primary_style INTEGER NOT NULL,
		sub_style     INTEGER NOT NULL,
		perks         TEXT NOT NULL,
		shards        TEXT NOT NULL,
		spells        TEXT NOT NULL,
		start_items   TEXT NOT NULL,
		boots         INTEGER NOT NULL,
		core          TEXT NOT NULL,
		skill_order   TEXT NOT NULL
	);
	CREATE INDEX games_played_at ON games(played_at);
	-- Matches we looked at but didn't keep (another champion, a remake...),
	-- so we never download them again.
	CREATE TABLE skipped (match_id TEXT PRIMARY KEY, reason TEXT NOT NULL);
	-- Ladder players whose champion mastery we already looked up.
	CREATE TABLE checked (
		puuid      TEXT PRIMARY KEY,
		mastery    INTEGER NOT NULL,
		last_play  INTEGER NOT NULL,
		checked_at INTEGER NOT NULL
	);`,
}

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---------- players ----------

// SavePlayer adds a player or updates their name and rank.
func (s *Store) SavePlayer(ctx context.Context, p Player) (Player, error) {
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO players (puuid, game_name, tag_line, platform, tier, lp, mastery)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (puuid) DO UPDATE SET game_name = excluded.game_name, tag_line = excluded.tag_line,
			platform = excluded.platform, tier = excluded.tier, lp = excluded.lp, mastery = excluded.mastery
		RETURNING id`,
		p.PUUID, p.GameName, p.TagLine, p.Platform, p.Tier, p.LP, p.Mastery).Scan(&p.ID)
	return p, err
}

// PlayerByPUUID returns a saved player.
func (s *Store) PlayerByPUUID(ctx context.Context, puuid string) (Player, bool, error) {
	var p Player
	err := s.db.QueryRowContext(ctx, `SELECT `+playerColumns+` FROM players WHERE puuid = ?`, puuid).
		Scan(&p.ID, &p.PUUID, &p.GameName, &p.TagLine, &p.Platform, &p.Tier, &p.LP, &p.Mastery)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// Players lists every player, highest LP first.
func (s *Store) Players(ctx context.Context) ([]Player, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+playerColumns+` FROM players ORDER BY lp DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Player
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.ID, &p.PUUID, &p.GameName, &p.TagLine, &p.Platform, &p.Tier, &p.LP, &p.Mastery); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const playerColumns = `id, puuid, game_name, tag_line, platform, tier, lp, mastery`

// Checked is a cached champion mastery lookup.
type Checked struct {
	Mastery   int
	LastPlay  time.Time
	CheckedAt time.Time
}

// MasteryChecked returns a cached mastery lookup, if there is one.
func (s *Store) MasteryChecked(ctx context.Context, puuid string) (Checked, bool, error) {
	var c Checked
	var last, at int64
	err := s.db.QueryRowContext(ctx, `SELECT mastery, last_play, checked_at FROM checked WHERE puuid = ?`, puuid).
		Scan(&c.Mastery, &last, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	c.LastPlay, c.CheckedAt = time.UnixMilli(last), time.UnixMilli(at)
	return c, err == nil, err
}

// SaveMastery caches a mastery lookup.
func (s *Store) SaveMastery(ctx context.Context, puuid string, c Checked) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO checked (puuid, mastery, last_play, checked_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (puuid) DO UPDATE SET mastery = excluded.mastery,
			last_play = excluded.last_play, checked_at = excluded.checked_at`,
		puuid, c.Mastery, c.LastPlay.UnixMilli(), c.CheckedAt.UnixMilli())
	return err
}

// ---------- games ----------

// Known reports whether a match was already saved or skipped.
func (s *Store) Known(ctx context.Context, matchID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM games WHERE match_id = ?) + (SELECT COUNT(*) FROM skipped WHERE match_id = ?)`,
		matchID, matchID).Scan(&n)
	return n > 0, err
}

// Skip records a match we don't want, with the reason.
func (s *Store) Skip(ctx context.Context, matchID, reason string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO skipped (match_id, reason) VALUES (?, ?)`, matchID, reason)
	return err
}

// AddGame saves a game. Saving the same match twice is a no-op.
func (s *Store) AddGame(ctx context.Context, g Game) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO games (match_id, player_id, played_at, patch, duration, position, win,
			lane_opponent, enemies, primary_style, sub_style, perks, shards, spells,
			start_items, boots, core, skill_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.MatchID, g.PlayerID, g.PlayedAt.UnixMilli(), g.Patch, g.Duration, g.Position, g.Win,
		g.LaneOpponent, joinInts(g.Enemies), g.PrimaryStyle, g.SubStyle, joinInts(g.Perks),
		joinInts(g.Shards), joinInts(g.Spells), joinInts(g.StartItems), g.Boots,
		joinInts(g.Core), g.SkillOrder)
	return err
}

// Games returns every saved game played after since, newest first.
func (s *Store) Games(ctx context.Context, since time.Time) ([]Game, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT match_id, player_id, played_at, patch, duration, position, win, lane_opponent,
			enemies, primary_style, sub_style, perks, shards, spells, start_items, boots, core, skill_order
		FROM games WHERE played_at >= ? ORDER BY played_at DESC`, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Game
	for rows.Next() {
		var g Game
		var playedAt int64
		var enemies, perks, shards, spells, start, core string
		if err := rows.Scan(&g.MatchID, &g.PlayerID, &playedAt, &g.Patch, &g.Duration, &g.Position,
			&g.Win, &g.LaneOpponent, &enemies, &g.PrimaryStyle, &g.SubStyle, &perks, &shards,
			&spells, &start, &g.Boots, &core, &g.SkillOrder); err != nil {
			return nil, err
		}
		g.PlayedAt = time.UnixMilli(playedAt)
		g.Enemies, g.Perks, g.Shards = splitInts(enemies), splitInts(perks), splitInts(shards)
		g.Spells, g.StartItems, g.Core = splitInts(spells), splitInts(start), splitInts(core)
		out = append(out, g)
	}
	return out, rows.Err()
}

// LastGame returns when the newest saved game was played.
func (s *Store) LastGame(ctx context.Context) (time.Time, error) {
	var ms sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(played_at) FROM games`).Scan(&ms)
	if err != nil || !ms.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(ms.Int64), nil
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

func splitInts(s string) []int {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	return out
}
