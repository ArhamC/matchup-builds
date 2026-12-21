// Package api serves the website and its JSON API.
package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ArhamC/matchup-builds/internal/analysis"
	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/store"
)

// cacheFor is how long loaded games are reused before reading the
// database again.
const cacheFor = time.Minute

// Server answers API requests.
type Server struct {
	store    *store.Store
	data     *ddragon.Data
	champion ddragon.Champion
	history  time.Duration
	logger   *slog.Logger

	mu       sync.Mutex
	games    []store.Game
	loadedAt time.Time
}

// New returns a server for the champion's games from the last history.
func New(st *store.Store, data *ddragon.Data, champion ddragon.Champion, history time.Duration, logger *slog.Logger) *Server {
	return &Server{store: st, data: data, champion: champion, history: history, logger: logger}
}

// Handler serves the API, and the website from static.
func (s *Server) Handler(static fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/meta", s.meta)
	mux.HandleFunc("GET /api/build", s.build)
	mux.HandleFunc("GET /api/matchups", s.matchups)
	mux.HandleFunc("GET /api/players", s.players)
	mux.Handle("GET /", http.FileServerFS(static))
	return securityHeaders(mux)
}

// Refresh makes the next request reload games (after a collection run).
func (s *Server) Refresh() {
	s.mu.Lock()
	s.loadedAt = time.Time{}
	s.mu.Unlock()
}

func (s *Server) loadGames(ctx context.Context) ([]store.Game, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.games != nil && time.Since(s.loadedAt) < cacheFor {
		return s.games, nil
	}
	games, err := s.store.Games(ctx, time.Now().Add(-s.history))
	if err != nil {
		return nil, err
	}
	if games == nil {
		games = []store.Game{}
	}
	s.games, s.loadedAt = games, time.Now()
	return games, nil
}

// ---------- handlers ----------

type champJSON struct {
	Key  int    `json:"key"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type runeJSON struct {
	Name string `json:"name"`
	Icon string `json:"icon"`
}

// meta is everything the page needs to draw names and icons.
func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	games, err := s.loadGames(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	type resp struct {
		Champion  champJSON             `json:"champion"`
		Version   string                `json:"version"`
		Games     int                   `json:"games"`
		WinRate   float64               `json:"win_rate"`
		Updated   *time.Time            `json:"updated"`
		Patches   []string              `json:"patches"`
		Champions []champJSON           `json:"champions"`
		Items     map[int]string        `json:"items"`
		Runes     map[int]runeJSON      `json:"runes"`
		Shards    map[int]string        `json:"shards"`
		Spells    map[int]ddragon.Spell `json:"spells"`
	}
	out := resp{
		Champion: champJSON{s.champion.Key, s.champion.ID, s.champion.Name},
		Version:  s.data.Version,
		Games:    len(games),
		Patches:  []string{},
		Items:    map[int]string{},
		Runes:    map[int]runeJSON{},
		Shards:   ddragon.Shards,
		Spells:   ddragon.Spells,
	}
	wins := 0
	patches := map[string]bool{}
	for _, g := range games {
		if g.Win {
			wins++
		}
		patches[g.Patch] = true
		if out.Updated == nil || g.PlayedAt.After(*out.Updated) {
			t := g.PlayedAt
			out.Updated = &t
		}
		for _, id := range slices.Concat(g.StartItems, g.Core, []int{g.Boots}) {
			if it, ok := s.data.Items[id]; ok {
				out.Items[id] = it.Name
			}
		}
	}
	if len(games) > 0 {
		out.WinRate = 100 * float64(wins) / float64(len(games))
	}
	for p := range patches {
		out.Patches = append(out.Patches, p)
	}
	slices.Sort(out.Patches)
	for _, c := range s.data.Champions {
		if c.Key != s.champion.Key {
			out.Champions = append(out.Champions, champJSON{c.Key, c.ID, c.Name})
		}
	}
	slices.SortFunc(out.Champions, func(a, b champJSON) int { return strings.Compare(a.Name, b.Name) })
	for id, ru := range s.data.Runes {
		out.Runes[id] = runeJSON{ru.Name, ru.Icon}
	}
	for id, st := range s.data.Styles {
		out.Runes[id] = runeJSON{st.Name, st.Icon}
	}
	writeJSON(w, http.StatusOK, out)
}

// build recommends a build. ?vs=<champion key> is the lane opponent and
// ?team=<keys> the rest of the enemy team; either may be left out, but not
// both.
func (s *Server) build(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var team analysis.Team
	if v := q.Get("vs"); v != "" {
		key, ok := s.champKey(v)
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown champion in vs")
			return
		}
		team.LaneOpponent = key
	}
	if v := q.Get("team"); v != "" {
		for _, part := range strings.Split(v, ",") {
			key, ok := s.champKey(part)
			if !ok {
				writeError(w, http.StatusBadRequest, "unknown champion in team")
				return
			}
			if !slices.Contains(team.Enemies, key) {
				team.Enemies = append(team.Enemies, key)
			}
		}
		if len(team.Enemies) > 5 {
			writeError(w, http.StatusBadRequest, "a team has at most 5 champions")
			return
		}
	}
	if team.LaneOpponent == 0 && len(team.Enemies) == 0 {
		writeError(w, http.StatusBadRequest, "pick a lane opponent or enemy team")
		return
	}

	games, err := s.loadGames(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	type resp struct {
		Mode   string   `json:"mode"` // "matchup" or "team"
		Traits []string `json:"traits"`
		analysis.Build
	}
	out := resp{Mode: "matchup", Traits: []string{}}
	if len(team.Enemies) == 0 {
		out.Build = analysis.Recommend(games, analysis.VsChampion(team.LaneOpponent))
	} else {
		out.Mode = "team"
		all := team.Enemies
		if team.LaneOpponent != 0 && !slices.Contains(all, team.LaneOpponent) {
			all = append(slices.Clone(all), team.LaneOpponent)
		}
		if t := analysis.Traits(all, s.data.Champions); t != nil {
			out.Traits = t
		}
		out.Build = analysis.Recommend(games, analysis.VsTeam(team, s.data.Champions))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) champKey(v string) (int, bool) {
	key, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, false
	}
	_, ok := s.data.Champions[key]
	return key, ok && key != s.champion.Key
}

func (s *Server) matchups(w http.ResponseWriter, r *http.Request) {
	games, err := s.loadGames(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"matchups": nonNil(analysis.Matchups(games)),
		"comps":    nonNil(analysis.Comps(games, s.data.Champions)),
	})
}

func (s *Server) players(w http.ResponseWriter, r *http.Request) {
	players, err := s.store.Players(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	games, err := s.loadGames(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	type stats struct{ games, wins int }
	byPlayer := map[int64]*stats{}
	for _, g := range games {
		st := byPlayer[g.PlayerID]
		if st == nil {
			st = &stats{}
			byPlayer[g.PlayerID] = st
		}
		st.games++
		if g.Win {
			st.wins++
		}
	}
	type row struct {
		Name     string  `json:"name"`
		Platform string  `json:"platform"`
		Tier     string  `json:"tier"`
		LP       int     `json:"lp"`
		Mastery  int     `json:"mastery"`
		Games    int     `json:"games"`
		WinRate  float64 `json:"win_rate"`
	}
	out := []row{}
	for _, p := range players {
		st := byPlayer[p.ID]
		if st == nil {
			continue // no games in the window
		}
		out = append(out, row{p.RiotID(), p.Platform, p.Tier, p.LP, p.Mastery, st.games, 100 * float64(st.wins) / float64(st.games)})
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- helpers ----------

func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.logger.Error("request failed", "err", err)
	writeError(w, http.StatusInternalServerError, "something went wrong")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https://ddragon.leagueoflegends.com; style-src 'self'; script-src 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}
