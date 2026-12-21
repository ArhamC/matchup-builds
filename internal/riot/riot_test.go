package riot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New("test-key", []Window{{1000, time.Second}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.BaseURL = func(region string) string { return srv.URL + "/" + region }
	return c
}

func TestAccountByRiotID(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Riot-Token") != "test-key" {
			t.Error("missing API key header")
		}
		// Names with spaces and non-Latin letters must be escaped.
		if r.URL.EscapedPath() != "/europe/riot/account/v1/accounts/by-riot-id/Conq%20and%20Donk/conq" {
			t.Errorf("path = %s", r.URL.EscapedPath())
		}
		w.Write([]byte(`{"puuid":"abc","gameName":"Conq and Donk","tagLine":"conq"}`))
	})
	a, err := c.AccountByRiotID(context.Background(), "europe", "Conq and Donk", "conq")
	if err != nil || a.PUUID != "abc" {
		t.Fatalf("got %+v, %v", a, err)
	}
}

func TestMatchIDsQuery(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("queue") != "420" || q.Get("count") != "100" || q.Get("startTime") != "1700000000" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		w.Write([]byte(`["EUW1_1","EUW1_2"]`))
	})
	ids, err := c.MatchIDs(context.Background(), "europe", "abc", MatchQuery{Queue: RankedSolo, Count: 100, StartTime: start})
	if err != nil || len(ids) != 2 {
		t.Fatalf("got %v, %v", ids, err)
	}
}

func TestLadderAndMastery(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/euw1/lol/league/v4/grandmasterleagues/by-queue/RANKED_SOLO_5x5":
			w.Write([]byte(`{"tier":"GRANDMASTER","entries":[{"puuid":"p1","leaguePoints":900}]}`))
		case "/euw1/lol/champion-mastery/v4/champion-masteries/by-puuid/p1/by-champion/27":
			w.Write([]byte(`{"championId":27,"championPoints":1625028,"lastPlayTime":1797793034000}`))
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	entries, err := c.Ladder(ctx, "EUW1", "grandmaster")
	if err != nil || len(entries) != 1 || entries[0].PUUID != "p1" || entries[0].LeaguePoints != 900 {
		t.Fatalf("ladder = %+v, %v", entries, err)
	}
	if _, err := c.Ladder(ctx, "EUW1", "iron"); err == nil {
		t.Error("expected an error for a tier without a single ladder")
	}
	m, err := c.ChampionMastery(ctx, "EUW1", "p1", 27)
	if err != nil || m.ChampionPoints != 1625028 {
		t.Errorf("mastery = %+v, %v", m, err)
	}
	// Never played: zero, not an error.
	m, err = c.ChampionMastery(ctx, "EUW1", "p2", 27)
	if err != nil || m.ChampionPoints != 0 {
		t.Errorf("unplayed mastery = %+v, %v", m, err)
	}
}

func TestErrors(t *testing.T) {
	status := http.StatusNotFound
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })

	if _, err := c.Match(context.Background(), "europe", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("404: %v", err)
	}
	status = http.StatusForbidden
	if _, err := c.Match(context.Background(), "europe", "x"); !errors.Is(err, ErrBadKey) {
		t.Errorf("403: %v", err)
	}
}

func TestRetriesAfter429(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"metadata":{"matchId":"EUW1_1"}}`))
	})
	start := time.Now()
	m, err := c.Match(context.Background(), "europe", "EUW1_1")
	if err != nil || m.Metadata.MatchID != "EUW1_1" {
		t.Fatalf("got %+v, %v", m, err)
	}
	if calls.Load() != 2 || time.Since(start) < time.Second {
		t.Errorf("calls=%d after %v; want a retry after waiting 1s", calls.Load(), time.Since(start))
	}
}

func TestNoKey(t *testing.T) {
	c := New("", DevKeyLimits, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := c.Match(context.Background(), "europe", "x"); !errors.Is(err, ErrBadKey) {
		t.Errorf("err = %v", err)
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter([]Window{{3, 200 * time.Millisecond}})
	start := time.Now()
	for i := 0; i < 6; i++ {
		if err := l.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// 6 requests at 3 per 200ms needs at least one full wait.
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Errorf("6 requests took %v, limiter didn't wait", d)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 3; i++ {
		l.Wait(context.Background())
	}
	if err := l.Wait(ctx); err == nil {
		t.Error("Wait should stop when the context is cancelled")
	}
}

func TestParseLimits(t *testing.T) {
	w, err := ParseLimits("20:1, 100:120")
	if err != nil || len(w) != 2 || w[1].Limit != 100 || w[1].Period != 2*time.Minute {
		t.Errorf("got %+v, %v", w, err)
	}
	if _, err := ParseLimits("fast"); err == nil {
		t.Error("expected an error")
	}
}

func TestRegions(t *testing.T) {
	for platform, want := range map[string]string{"NA1": "americas", "euw1": "europe", "KR": "asia", "OC1": "sea"} {
		if got, _ := MatchRegion(platform); got != want {
			t.Errorf("MatchRegion(%s) = %s, want %s", platform, got, want)
		}
	}
	if r, _ := AccountRegion("OC1"); r != "asia" {
		t.Errorf("AccountRegion(OC1) = %s", r)
	}
	if _, err := MatchRegion("MOON1"); err == nil {
		t.Error("expected an error for an unknown server")
	}
}
