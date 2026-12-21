// Package ddragon loads League of Legends static game data (items, runes and
// champions) from Riot's Data Dragon CDN and decides which items count as
// finished items or boots, which is what a "build path" is made of.
package ddragon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is Riot's public Data Dragon CDN.
const DefaultBaseURL = "https://ddragon.leagueoflegends.com"

// Item is something you can buy in the shop.
type Item struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Gold      int    `json:"gold"`
	Boots     bool   `json:"boots"`     // tier 2+ boots
	Completed bool   `json:"completed"` // a finished (legendary) item
	Trinket   bool   `json:"trinket"`   // wards, not part of a build
}

// Rune is one rune you can pick, such as Grasp of the Undying.
type Rune struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Icon     string `json:"icon"` // path under /cdn/img/
	Style    int    `json:"style"`
	Keystone bool   `json:"keystone"`
}

// Style is a rune tree, such as Resolve.
type Style struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

// Champion holds what we need to describe an enemy team.
type Champion struct {
	Key    int      `json:"key"`  // numeric id used by the match API (Singed = 27)
	ID     string   `json:"id"`   // image name, e.g. "MonkeyKing"
	Name   string   `json:"name"` // display name, e.g. "Wukong"
	Tags   []string `json:"tags"` // classes, primary first: Fighter, Tank, Mage...
	Damage string   `json:"damage"`
	Ranged bool     `json:"ranged"`
}

// Damage types.
const (
	AP    = "AP"
	AD    = "AD"
	Mixed = "Mixed"
)

// Shards are the small stat runes. Data Dragon doesn't list them.
var Shards = map[int]string{
	5001: "Health Scaling",
	5002: "Armor",
	5003: "Magic Resist",
	5005: "Attack Speed",
	5007: "Ability Haste",
	5008: "Adaptive Force",
	5010: "Move Speed",
	5011: "Health",
	5013: "Tenacity and Slow Resist",
}

// Spell is a summoner spell. Image is its icon under /cdn/<version>/img/spell/.
type Spell struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// Spells are the summoner spells used in ranked games.
var Spells = map[int]Spell{
	1:  {"Cleanse", "SummonerBoost.png"},
	3:  {"Exhaust", "SummonerExhaust.png"},
	4:  {"Flash", "SummonerFlash.png"},
	6:  {"Ghost", "SummonerHaste.png"},
	7:  {"Heal", "SummonerHeal.png"},
	11: {"Smite", "SummonerSmite.png"},
	12: {"Teleport", "SummonerTeleport.png"},
	14: {"Ignite", "SummonerDot.png"},
	21: {"Barrier", "SummonerBarrier.png"},
}

// Data is one patch's worth of static data.
type Data struct {
	Version   string   // newest patch, e.g. "16.24.1"
	Versions  []string // every release, newest first
	Items     map[int]Item
	Runes     map[int]Rune
	Styles    map[int]Style
	Champions map[int]Champion
}

// ChampionByName finds a champion by display name or image id, ignoring case.
func (d *Data) ChampionByName(name string) (Champion, bool) {
	for _, c := range d.Champions {
		if strings.EqualFold(c.Name, name) || strings.EqualFold(c.ID, name) {
			return c, true
		}
	}
	return Champion{}, false
}

// Loader downloads Data Dragon files and keeps a copy on disk, so the app
// still starts when the CDN can't be reached.
type Loader struct {
	BaseURL  string
	CacheDir string
	HTTP     *http.Client
}

// Load fetches the newest patch's data, falling back to the cached copy.
func (l *Loader) Load(ctx context.Context) (*Data, error) {
	if l.BaseURL == "" {
		l.BaseURL = DefaultBaseURL
	}
	if l.HTTP == nil {
		l.HTTP = &http.Client{Timeout: 30 * time.Second}
	}

	versions, err := l.versions(ctx)
	if err != nil {
		return nil, fmt.Errorf("finding the current patch: %w", err)
	}
	version := versions[0]
	d := &Data{Version: version, Versions: versions}
	steps := []struct {
		file  string
		parse func([]byte) error
	}{
		{"item.json", func(b []byte) (err error) { d.Items, err = ParseItems(b); return }},
		{"runesReforged.json", func(b []byte) (err error) { d.Runes, d.Styles, err = ParseRunes(b); return }},
		{"champion.json", func(b []byte) (err error) { d.Champions, err = ParseChampions(b); return }},
	}
	for _, s := range steps {
		raw, err := l.file(ctx, version, s.file)
		if err != nil {
			return nil, err
		}
		if err := s.parse(raw); err != nil {
			return nil, fmt.Errorf("reading %s: %w", s.file, err)
		}
	}
	return d, nil
}

// versions returns every release, newest first. It's saved on disk so it
// can be read when the CDN is down.
func (l *Loader) versions(ctx context.Context) ([]string, error) {
	var cache string
	if l.CacheDir != "" {
		cache = filepath.Join(l.CacheDir, "versions.json")
	}
	raw, err := l.get(ctx, l.BaseURL+"/api/versions.json")
	if err == nil && cache != "" {
		if mkErr := os.MkdirAll(l.CacheDir, 0o755); mkErr == nil {
			_ = os.WriteFile(cache, raw, 0o644)
		}
	}
	if err != nil && cache != "" {
		raw, err = os.ReadFile(cache)
	}
	if err != nil {
		// Older caches have no versions.json: fall back to the newest
		// patch folder.
		if v, cerr := l.cachedVersion(); cerr == nil {
			return []string{v}, nil
		}
		return nil, err
	}
	var versions []string
	if err := json.Unmarshal(raw, &versions); err != nil || len(versions) == 0 {
		return nil, errors.New("unexpected versions.json")
	}
	return versions, nil
}

// Patch turns a version like "16.24.1" or "16.24.846.9498" into "16.24".
func Patch(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return version
	}
	return parts[0] + "." + parts[1]
}

// ComparePatches orders patches numerically: "16.9" comes before "16.24".
func ComparePatches(a, b string) int { return compareVersions(a, b) }

// RecentPatches returns the newest n patches, newest first, e.g.
// ["16.24", "16.23", "16.22"].
func (d *Data) RecentPatches(n int) []string {
	versions := d.Versions
	if len(versions) == 0 {
		versions = []string{d.Version}
	}
	var out []string
	for _, v := range versions {
		p := Patch(v)
		if strings.HasPrefix(v, "lolpatch") || (len(out) > 0 && out[len(out)-1] == p) {
			continue
		}
		out = append(out, p)
		if len(out) == n {
			break
		}
	}
	return out
}

// cachedVersion returns the newest patch saved on disk.
func (l *Loader) cachedVersion() (string, error) {
	if l.CacheDir == "" {
		return "", errors.New("no cache")
	}
	entries, err := os.ReadDir(l.CacheDir)
	if err != nil {
		return "", err
	}
	var versions []string
	for _, e := range entries {
		if e.IsDir() {
			versions = append(versions, e.Name())
		}
	}
	if len(versions) == 0 {
		return "", errors.New("no cached patch")
	}
	slices.SortFunc(versions, compareVersions)
	return versions[len(versions)-1], nil
}

// compareVersions orders "16.9.1" before "16.24.1".
func compareVersions(a, b string) int {
	pa, pb := splitVersion(a), splitVersion(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] - pb[i]
		}
	}
	return len(pa) - len(pb)
}

func splitVersion(v string) []int {
	var out []int
	n := 0
	for i := 0; i <= len(v); i++ {
		if i == len(v) || v[i] == '.' {
			out = append(out, n)
			n = 0
			continue
		}
		n = n*10 + int(v[i]-'0')
	}
	return out
}

// file returns one data file, from the cache if we already have it.
func (l *Loader) file(ctx context.Context, version, name string) ([]byte, error) {
	var path string
	if l.CacheDir != "" {
		path = filepath.Join(l.CacheDir, version, name)
		if raw, err := os.ReadFile(path); err == nil {
			return raw, nil
		}
	}
	raw, err := l.get(ctx, fmt.Sprintf("%s/cdn/%s/data/en_US/%s", l.BaseURL, version, name))
	if err != nil {
		return nil, err
	}
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			_ = os.WriteFile(path, raw, 0o644)
		}
	}
	return raw, nil
}

func (l *Loader) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := l.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}

// ---------- parsing ----------

type rawItem struct {
	Name string   `json:"name"`
	Into []string `json:"into"`
	Tags []string `json:"tags"`
	Gold struct {
		Total       int  `json:"total"`
		Purchasable bool `json:"purchasable"`
	} `json:"gold"`
	Maps map[string]bool `json:"maps"`
}

// summonersRift is the map id of normal 5v5 games.
const summonersRift = "11"

// ParseItems reads item.json and marks finished items and boots.
func ParseItems(raw []byte) (map[int]Item, error) {
	var doc struct {
		Data map[string]rawItem `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	items := make(map[int]Item, len(doc.Data))
	for key, r := range doc.Data {
		id, err := strconv.Atoi(key)
		if err != nil {
			continue
		}
		boots := slices.Contains(r.Tags, "Boots") && id != 1001 // 1001 = plain Boots
		items[id] = Item{
			ID:      id,
			Name:    r.Name,
			Gold:    r.Gold.Total,
			Boots:   boots,
			Trinket: slices.Contains(r.Tags, "Trinket"),
			Completed: !boots &&
				r.Gold.Purchasable &&
				r.Maps[summonersRift] &&
				r.Gold.Total >= 2000 &&
				!slices.Contains(r.Tags, "Consumable") &&
				!slices.Contains(r.Tags, "Trinket") &&
				!buildsIntoShopItem(r.Into, doc.Data),
		}
	}
	return items, nil
}

// buildsIntoShopItem reports whether an item is a component of something you
// can buy. Items that only "upgrade" by themselves (like Tear items) are
// still finished items.
func buildsIntoShopItem(into []string, all map[string]rawItem) bool {
	for _, id := range into {
		if next, ok := all[id]; ok && next.Gold.Purchasable && next.Maps[summonersRift] {
			return true
		}
	}
	return false
}

// ParseRunes reads runesReforged.json.
func ParseRunes(raw []byte) (map[int]Rune, map[int]Style, error) {
	var doc []struct {
		ID    int    `json:"id"`
		Name  string `json:"name"`
		Icon  string `json:"icon"`
		Slots []struct {
			Runes []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
				Icon string `json:"icon"`
			} `json:"runes"`
		} `json:"slots"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, err
	}
	runes := map[int]Rune{}
	styles := map[int]Style{}
	for _, s := range doc {
		styles[s.ID] = Style{ID: s.ID, Name: s.Name, Icon: s.Icon}
		for slot, sl := range s.Slots {
			for _, r := range sl.Runes {
				runes[r.ID] = Rune{ID: r.ID, Name: r.Name, Icon: r.Icon, Style: s.ID, Keystone: slot == 0}
			}
		}
	}
	return runes, styles, nil
}

// ParseChampions reads champion.json.
func ParseChampions(raw []byte) (map[int]Champion, error) {
	var doc struct {
		Data map[string]struct {
			ID   string   `json:"id"`
			Key  string   `json:"key"`
			Name string   `json:"name"`
			Tags []string `json:"tags"`
			Info struct {
				Attack int `json:"attack"`
				Magic  int `json:"magic"`
			} `json:"info"`
			Stats struct {
				AttackRange float64 `json:"attackrange"`
			} `json:"stats"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	champs := make(map[int]Champion, len(doc.Data))
	for _, c := range doc.Data {
		key, err := strconv.Atoi(c.Key)
		if err != nil {
			continue
		}
		damage := Mixed
		switch {
		case c.Info.Magic >= c.Info.Attack+2:
			damage = AP
		case c.Info.Attack >= c.Info.Magic+2:
			damage = AD
		}
		champs[key] = Champion{
			Key:    key,
			ID:     c.ID,
			Name:   c.Name,
			Tags:   c.Tags,
			Damage: damage,
			Ranged: c.Stats.AttackRange >= 300,
		}
	}
	return champs, nil
}
