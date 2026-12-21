// Command server runs the website. If COLLECT_EVERY is set (like "6h") and
// a Riot API key is configured, it also collects new games in the
// background on that schedule.
//
//	go run ./cmd/server
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ArhamC/matchup-builds/internal/api"
	"github.com/ArhamC/matchup-builds/internal/collector"
	"github.com/ArhamC/matchup-builds/internal/config"
	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/riot"
	"github.com/ArhamC/matchup-builds/internal/store"
	"github.com/ArhamC/matchup-builds/web"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	data, err := (&ddragon.Loader{CacheDir: cfg.CacheDir}).Load(ctx)
	if err != nil {
		return err
	}
	champ, ok := data.ChampionByName(cfg.Champion)
	if !ok {
		return fmt.Errorf("unknown champion %q", cfg.Champion)
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	site := api.New(db, data, champ, cfg.Patches, cfg.History, logger)

	if cfg.CollectEvery > 0 && cfg.RiotAPIKey != "" {
		c, err := collector.New(cfg, data, db, logger)
		if err != nil {
			return err
		}
		go collectLoop(ctx, c, cfg, site, logger)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           site.Handler(web.Static()),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	logger.Info("site ready", "url", "http://localhost:"+cfg.Port, "champion", champ.Name, "patch", data.Version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// collectLoop collects now and then every cfg.CollectEvery.
func collectLoop(ctx context.Context, c *collector.Collector, cfg config.Config, site *api.Server, logger *slog.Logger) {
	for {
		c.Config.Since = time.Now().Add(-cfg.History)
		res, err := c.Run(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logger.Error("collection failed", "err", err)
			if errors.Is(err, riot.ErrBadKey) {
				logger.Error("stopping background collection until restart: renew RIOT_API_KEY")
				return
			}
		} else {
			logger.Info("collection finished", "new_games", res.NewGames)
		}
		site.Refresh()

		select {
		case <-ctx.Done():
			return
		case <-time.After(cfg.CollectEvery):
		}
	}
}
