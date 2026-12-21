package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/store"
)

var data = &ddragon.Data{
	Version:  "16.24.1",
	Versions: []string{"16.24.1", "16.23.1", "16.22.1", "16.21.1"},
	Items: map[int]ddragon.Item{
		3116: {ID: 3116, Name: "Rylai's Crystal Scepter", Completed: true},
		3009: {ID: 3009, Name: "Boots of Swiftness", Boots: true},
		1056: {ID: 1056, Name: "Doran's Ring"},
	},
	Runes:  map[int]ddragon.Rune{8437: {ID: 8437, Name: "Grasp of the Undying", Icon: "grasp.png", Keystone: true}},
	Styles: map[int]ddragon.Style{8400: {ID: 8400, Name: "Resolve"}},
	Champions: map[int]ddragon.Champion{
		27:  {Key: 27, ID: "Singed", Name: "Singed"},
		122: {Key: 122, ID: "Darius", Name: "Darius", Tags: []string{"Fighter"}, Damage: ddragon.AD},
		17:  {Key: 17, ID: "Teemo", Name: "Teemo", Tags: []string{"Marksman"}, Damage: ddragon.AP, Ranged: true},
	},
}

func setup(t *testing.T) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	p, _ := st.SavePlayer(ctx, store.Player{PUUID: "p", GameName: "Igrek", TagLine: "Fem", Platform: "EUW1", Tier: "CHALLENGER", LP: 1500, Mastery: 1_600_000})
	for i := 0; i < 6; i++ {
		st.AddGame(ctx, store.Game{
			MatchID: "EUW1_" + string(rune('a'+i)), PlayerID: p.ID, PlayedAt: time.Now().Add(-time.Hour),
			Patch: "16.24", Position: "TOP", Win: i%3 != 0, LaneOpponent: 122, Enemies: []int{122, 17},
			PrimaryStyle: 8400, SubStyle: 8300, Perks: []int{8437, 1, 2, 3, 4, 5}, Shards: []int{5008, 5008, 5011},
			Spells: []int{4, 6}, StartItems: []int{1056}, Boots: 3009, Core: []int{3116}, SkillOrder: "Q>E>W",
		})
	}
	// A game from 16.21, before the last three patches: always ignored.
	st.AddGame(ctx, store.Game{MatchID: "EUW1_old", PlayerID: p.ID, PlayedAt: time.Now().Add(-time.Hour), Patch: "16.21",
		Win: true, LaneOpponent: 122, Core: []int{3116}})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	static := fstest.MapFS{"index.html": {Data: []byte("<h1>hi</h1>")}}
	return New(st, data, data.Champions[27], 3, 30*24*time.Hour, logger).Handler(static)
}

func get(t *testing.T, h http.Handler, path string, out any) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	if out != nil && rec.Code == http.StatusOK {
		if err := json.NewDecoder(rec.Body).Decode(out); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return rec.Code
}

func TestMeta(t *testing.T) {
	h := setup(t)
	var m struct {
		Champion  champJSON      `json:"champion"`
		Games     int            `json:"games"`
		WinRate   float64        `json:"win_rate"`
		Patches   []string       `json:"patches"`
		Champions []champJSON    `json:"champions"`
		Items     map[int]string `json:"items"`
	}
	if code := get(t, h, "/api/meta", &m); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if m.Champion.Name != "Singed" || m.Games != 6 || len(m.Patches) != 1 {
		t.Errorf("meta = %+v", m)
	}
	if len(m.Champions) != 2 || m.Champions[0].Name != "Darius" {
		t.Errorf("champion list should skip Singed and be sorted: %+v", m.Champions)
	}
	if m.Items[3116] != "Rylai's Crystal Scepter" || m.Items[1056] == "" {
		t.Errorf("items = %+v", m.Items)
	}
}

func TestMetaWithNoGames(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := New(st, data, data.Champions[27], 3, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler(fstest.MapFS{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/meta", nil))
	// Lists must be [] rather than null, or the page can't draw.
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"patches":[]`) || strings.Contains(body, `"items":null`) {
		t.Errorf("empty meta: %d %s", rec.Code, body)
	}
}

func TestBuild(t *testing.T) {
	h := setup(t)
	var b struct {
		Games int `json:"games"`
		Path  []struct {
			Best struct {
				IDs []int `json:"ids"`
			} `json:"best"`
		} `json:"path"`
	}
	if code := get(t, h, "/api/build?vs=122", &b); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if b.Games != 6 || len(b.Path) != 1 || b.Path[0].Best.IDs[0] != 3116 {
		t.Errorf("build = %+v", b)
	}
	if code := get(t, h, "/api/build?vs=17", &b); code != http.StatusOK || b.Games != 0 {
		t.Errorf("no games vs Teemo: status %d, %+v", code, b)
	}

	for _, bad := range []string{"/api/build", "/api/build?vs=999", "/api/build?vs=27", "/api/build?vs=abc"} {
		if code := get(t, h, bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, code)
		}
	}
}

func TestMatchupsAndPlayers(t *testing.T) {
	h := setup(t)
	var m []struct {
		Champion int `json:"champion"`
		Games    int `json:"games"`
	}
	if code := get(t, h, "/api/matchups", &m); code != http.StatusOK || len(m) != 1 || m[0].Champion != 122 || m[0].Games != 6 {
		t.Errorf("matchups: status %d, %+v", code, m)
	}

	var players []struct {
		Name  string `json:"name"`
		Games int    `json:"games"`
	}
	if code := get(t, h, "/api/players", &players); code != http.StatusOK || len(players) != 1 || players[0].Name != "Igrek#Fem" || players[0].Games != 6 {
		t.Errorf("players: status %d, %+v", code, players)
	}
}
func TestStaticAndHeaders(t *testing.T) {
	h := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hi") {
		t.Errorf("index: %d %s", rec.Code, rec.Body)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "ddragon.leagueoflegends.com") {
		t.Errorf("CSP = %q", csp)
	}
}
