package collector

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/ArhamC/matchup-builds/internal/config"
	"github.com/ArhamC/matchup-builds/internal/ddragon"
	"github.com/ArhamC/matchup-builds/internal/riot"
	"github.com/ArhamC/matchup-builds/internal/store"
)

// New wires a collector to the real Riot API.
func New(cfg config.Config, data *ddragon.Data, db *store.Store, logger *slog.Logger) (*Collector, error) {
	champ, ok := data.ChampionByName(cfg.Champion)
	if !ok {
		return nil, fmt.Errorf("unknown champion %q", cfg.Champion)
	}
	patches := data.RecentPatches(cfg.Patches)
	return &Collector{
		Riot:   riot.New(cfg.RiotAPIKey, cfg.RateLimits, logger),
		Store:  db,
		Items:  data.Items,
		Logger: logger,
		Config: Config{
			Champion:       champ,
			Platforms:      cfg.Platforms,
			Tiers:          cfg.Tiers,
			MinMastery:     cfg.MinMastery,
			RecheckAfter:   7 * 24 * time.Hour,
			MaxPlayers:     cfg.MaxPlayers,
			GamesPerPlayer: cfg.GamesPerPlayer,
			Since:          time.Now().Add(-cfg.History),
			MinPatch:       patches[len(patches)-1],
		},
	}, nil
}
