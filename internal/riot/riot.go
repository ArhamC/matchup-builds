// Package riot is a small client for the Riot Games API: looking up players
// by Riot ID and reading their ranked matches and match timelines.
package riot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrNotFound means the player or match doesn't exist.
	ErrNotFound = errors.New("not found")
	// ErrBadKey means the API key is missing, wrong or expired. Development
	// keys expire every 24 hours.
	ErrBadKey = errors.New("Riot API key rejected (development keys expire every 24 hours)")
)

// RankedSolo is the queue id of ranked solo/duo games.
const RankedSolo = 420

// Client talks to the Riot API.
type Client struct {
	key     string
	http    *http.Client
	limiter *Limiter
	logger  *slog.Logger
	// BaseURL returns the address for a routing region such as "europe".
	// Tests point it at a fake server.
	BaseURL func(region string) string
}

// windowMargin pads every limit window. Riot counts windows on its own
// clock, so a request sent exactly as our window ends can still land in
// Riot's previous one and get a 429.
const windowMargin = time.Second

// New returns a client that stays under the given rate limits.
func New(key string, limits []Window, logger *slog.Logger) *Client {
	padded := make([]Window, len(limits))
	for i, w := range limits {
		padded[i] = Window{w.Limit, w.Period + windowMargin}
	}
	return &Client{
		key:     key,
		http:    &http.Client{Timeout: 20 * time.Second},
		limiter: NewLimiter(padded),
		logger:  logger,
		BaseURL: func(region string) string { return "https://" + region + ".api.riotgames.com" },
	}
}

// ---------- regions ----------

// MatchRegion maps a server (platform) like "EUW1" to the routing region
// that holds its match history.
func MatchRegion(platform string) (string, error) {
	switch strings.ToUpper(platform) {
	case "NA1", "BR1", "LA1", "LA2":
		return "americas", nil
	case "EUW1", "EUN1", "TR1", "RU", "ME1":
		return "europe", nil
	case "KR", "JP1":
		return "asia", nil
	case "OC1", "PH2", "SG2", "TH2", "TW2", "VN2":
		return "sea", nil
	}
	return "", fmt.Errorf("unknown server %q", platform)
}

// AccountRegion is like MatchRegion, but accounts have no "sea" region.
func AccountRegion(platform string) (string, error) {
	r, err := MatchRegion(platform)
	if r == "sea" {
		r = "asia"
	}
	return r, err
}

// ---------- API calls ----------

// Account is a Riot account.
type Account struct {
	PUUID    string `json:"puuid"`
	GameName string `json:"gameName"`
	TagLine  string `json:"tagLine"`
}

// AccountByRiotID looks up a player by name and tag (Name#TAG).
func (c *Client) AccountByRiotID(ctx context.Context, region, name, tag string) (Account, error) {
	var a Account
	path := "/riot/account/v1/accounts/by-riot-id/" + url.PathEscape(name) + "/" + url.PathEscape(tag)
	err := c.get(ctx, region, path, &a)
	return a, err
}

// AccountByPUUID finds a player's Riot ID.
func (c *Client) AccountByPUUID(ctx context.Context, region, puuid string) (Account, error) {
	var a Account
	err := c.get(ctx, region, "/riot/account/v1/accounts/by-puuid/"+url.PathEscape(puuid), &a)
	return a, err
}

// LeagueEntry is one player on a ranked ladder.
type LeagueEntry struct {
	PUUID        string `json:"puuid"`
	LeaguePoints int    `json:"leaguePoints"`
	Wins         int    `json:"wins"`
	Losses       int    `json:"losses"`
}

// Ladder tiers with a single league per server.
var LadderTiers = map[string]string{
	"challenger":  "CHALLENGER",
	"grandmaster": "GRANDMASTER",
	"master":      "MASTER",
}

// Ladder lists everyone in a top ranked solo tier on a server (platform),
// e.g. Ladder(ctx, "euw1", "grandmaster").
func (c *Client) Ladder(ctx context.Context, platform, tier string) ([]LeagueEntry, error) {
	if _, ok := LadderTiers[tier]; !ok {
		return nil, fmt.Errorf("unknown ladder tier %q", tier)
	}
	var league struct {
		Entries []LeagueEntry `json:"entries"`
	}
	err := c.get(ctx, strings.ToLower(platform), "/lol/league/v4/"+tier+"leagues/by-queue/RANKED_SOLO_5x5", &league)
	return league.Entries, err
}

// Mastery is how much someone has played one champion.
type Mastery struct {
	ChampionPoints int   `json:"championPoints"`
	LastPlayTime   int64 `json:"lastPlayTime"` // ms since epoch
}

// ChampionMastery returns a player's mastery of one champion. A player who
// never played it gets a zero Mastery, not an error.
func (c *Client) ChampionMastery(ctx context.Context, platform, puuid string, champion int) (Mastery, error) {
	var m Mastery
	err := c.get(ctx, strings.ToLower(platform),
		"/lol/champion-mastery/v4/champion-masteries/by-puuid/"+url.PathEscape(puuid)+"/by-champion/"+strconv.Itoa(champion), &m)
	if errors.Is(err, ErrNotFound) {
		return Mastery{}, nil
	}
	return m, err
}

// MatchQuery filters a player's match history.
type MatchQuery struct {
	Queue     int
	StartTime time.Time // only games after this
	Start     int       // offset, for paging
	Count     int       // at most 100
}

// MatchIDs lists a player's match ids, newest first.
func (c *Client) MatchIDs(ctx context.Context, region, puuid string, q MatchQuery) ([]string, error) {
	v := url.Values{}
	if q.Queue != 0 {
		v.Set("queue", strconv.Itoa(q.Queue))
	}
	if !q.StartTime.IsZero() {
		v.Set("startTime", strconv.FormatInt(q.StartTime.Unix(), 10))
	}
	if q.Start > 0 {
		v.Set("start", strconv.Itoa(q.Start))
	}
	if q.Count > 0 {
		v.Set("count", strconv.Itoa(q.Count))
	}
	var ids []string
	err := c.get(ctx, region, "/lol/match/v5/matches/by-puuid/"+url.PathEscape(puuid)+"/ids?"+v.Encode(), &ids)
	return ids, err
}

// Match returns a finished game.
func (c *Client) Match(ctx context.Context, region, id string) (*Match, error) {
	var m Match
	if err := c.get(ctx, region, "/lol/match/v5/matches/"+url.PathEscape(id), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Timeline returns a game's minute-by-minute events (item buys, skill ups).
func (c *Client) Timeline(ctx context.Context, region, id string) (*Timeline, error) {
	var t Timeline
	if err := c.get(ctx, region, "/lol/match/v5/matches/"+url.PathEscape(id)+"/timeline", &t); err != nil {
		return nil, err
	}
	return &t, nil
}

const maxAttempts = 4

// get calls the API, waiting for the rate limiter and retrying when Riot
// says to slow down (429) or has a temporary problem (5xx).
func (c *Client) get(ctx context.Context, region, path string, out any) error {
	if c.key == "" {
		return ErrBadKey
	}
	target := c.BaseURL(region) + path
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-Riot-Token", c.key)
		res, err := c.http.Do(req)
		if err != nil {
			if attempt >= maxAttempts || ctx.Err() != nil {
				return err
			}
			if err := sleep(ctx, backoff); err != nil {
				return err
			}
			backoff *= 2
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()

		switch {
		case res.StatusCode == http.StatusOK:
			if readErr != nil {
				return readErr
			}
			return json.Unmarshal(body, out)
		case res.StatusCode == http.StatusNotFound:
			return ErrNotFound
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return ErrBadKey
		case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
			if attempt >= maxAttempts {
				return fmt.Errorf("GET %s: %s", path, res.Status)
			}
			wait := backoff
			if secs, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && secs > 0 {
				wait = time.Duration(secs) * time.Second
			}
			c.logger.Warn("Riot API asked us to wait", "status", res.StatusCode, "wait", wait)
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			backoff *= 2
		default:
			return fmt.Errorf("GET %s: %s", path, res.Status)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
