// Package config reads settings from environment variables, plus a local
// .env file (which git ignores) so the API key never goes into the repo.
package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ArhamC/matchup-builds/internal/riot"
)

// Config holds every setting.
type Config struct {
	RiotAPIKey     string
	Champion       string        // CHAMPION, default Singed
	DBPath         string        // DB_PATH
	CacheDir       string        // DATA_DIR/ddragon
	Platforms      []string      // PLATFORMS: servers to search
	Tiers          []string      // LADDER_TIERS: challenger, grandmaster, master
	MinMastery     int           // MIN_MASTERY: mastery points that make a main
	MaxPlayers     int           // MAX_PLAYERS
	GamesPerPlayer int           // GAMES_PER_PLAYER
	Patches        int           // PATCHES: use games from the newest this many patches
	History        time.Duration // HISTORY_DAYS: never look further back than this
	RateLimits     []riot.Window // RIOT_RATE_LIMITS
	Port           string        // PORT
	CollectEvery   time.Duration // COLLECT_EVERY, 0 = server never collects
}

// Load reads .env (if present) and the environment. Real environment
// variables win over the file.
func Load() (Config, error) {
	loadDotEnv(".env")

	dataDir := get("DATA_DIR", "data")
	c := Config{
		RiotAPIKey: strings.TrimSpace(os.Getenv("RIOT_API_KEY")),
		Champion:   get("CHAMPION", "Singed"),
		DBPath:     get("DB_PATH", dataDir+"/builds.db"),
		CacheDir:   dataDir + "/ddragon",
		Port:       get("PORT", "8080"),
	}
	var err error
	c.Platforms = list(get("PLATFORMS", "KR,EUW1,NA1"))
	c.Tiers = list(strings.ToLower(get("LADDER_TIERS", "challenger,grandmaster,master")))
	for _, tier := range c.Tiers {
		if _, ok := riot.LadderTiers[tier]; !ok {
			return c, fmt.Errorf("LADDER_TIERS: unknown tier %q", tier)
		}
	}
	for _, p := range c.Platforms {
		if _, err := riot.MatchRegion(p); err != nil {
			return c, fmt.Errorf("PLATFORMS: %w", err)
		}
	}
	if c.MinMastery, err = getInt("MIN_MASTERY", 250000); err != nil {
		return c, err
	}
	if c.MaxPlayers, err = getInt("MAX_PLAYERS", 100); err != nil {
		return c, err
	}
	if c.GamesPerPlayer, err = getInt("GAMES_PER_PLAYER", 30); err != nil {
		return c, err
	}
	if c.GamesPerPlayer > 100 {
		c.GamesPerPlayer = 100 // the API's maximum
	}
	if c.Patches, err = getInt("PATCHES", 3); err != nil {
		return c, err
	}
	if c.Patches < 1 {
		c.Patches = 1
	}
	days, err := getInt("HISTORY_DAYS", 60)
	if err != nil {
		return c, err
	}
	c.History = time.Duration(days) * 24 * time.Hour
	if c.RateLimits, err = riot.ParseLimits(get("RIOT_RATE_LIMITS", "20:1,100:120")); err != nil {
		return c, err
	}
	if c.CollectEvery, err = time.ParseDuration(get("COLLECT_EVERY", "0")); err != nil {
		return c, fmt.Errorf("COLLECT_EVERY: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return c, err
	}
	return c, nil
}

func list(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func get(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func getInt(key string, def int) (int, error) {
	v := get(key, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a whole number, got %q", key, v)
	}
	return n, nil
}

// loadDotEnv sets KEY=value lines from a file, without overriding variables
// that are already set. Lines starting with # are comments.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, set := os.LookupEnv(key); !set {
			os.Setenv(key, value)
		}
	}
}
