// Command collect downloads the newest games of the champion's top players
// once and exits. Run it again any time; games already saved are skipped.
//
//	go run ./cmd/collect
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/ArhamC/matchup-builds/internal/collector"
	"github.com/ArhamC/matchup-builds/internal/config"
	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/store"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("collection failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.RiotAPIKey == "" {
		return errors.New("set RIOT_API_KEY (in .env or the environment); get one at https://developer.riotgames.com")
	}

	// Ctrl+C stops cleanly; everything saved so far is kept.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	data, err := (&ddragon.Loader{CacheDir: cfg.CacheDir}).Load(ctx)
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	c, err := collector.New(cfg, data, db, logger)
	if err != nil {
		return err
	}
	logger.Info("collecting", "champion", c.Config.Champion.Name, "players", cfg.MaxPlayers,
		"games_per_player", cfg.GamesPerPlayer, "since", c.Config.Since.Format(time.DateOnly))

	start := time.Now()
	res, err := c.Run(ctx)
	logger.Info("collection finished", "players", res.Players, "new_games", res.NewGames,
		"skipped", res.Skipped, "took", time.Since(start).Round(time.Second))
	return err
}
