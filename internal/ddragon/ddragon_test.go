package ddragon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

// Trimmed-down copies of the real Data Dragon files.
const itemJSON = `{"data":{
 "1001":{"name":"Boots","into":["3009"],"tags":["Boots"],"gold":{"total":300,"purchasable":true},"maps":{"11":true}},
 "3009":{"name":"Boots of Swiftness","into":["3170"],"tags":["Boots"],"gold":{"total":1000,"purchasable":true},"maps":{"11":true}},
 "3170":{"name":"Swiftmarch","tags":["Boots"],"gold":{"total":1500,"purchasable":false},"maps":{"11":true}},
 "1056":{"name":"Doran's Ring","tags":["Lane"],"gold":{"total":400,"purchasable":true},"maps":{"11":true}},
 "1026":{"name":"Blasting Wand","into":["3116"],"tags":["SpellDamage"],"gold":{"total":850,"purchasable":true},"maps":{"11":true}},
 "3116":{"name":"Rylai's Crystal Scepter","tags":["Health"],"gold":{"total":2600,"purchasable":true},"maps":{"11":true}},
 "3003":{"name":"Archangel's Staff","into":["3040"],"tags":["Mana"],"gold":{"total":2900,"purchasable":true},"maps":{"11":true}},
 "3040":{"name":"Seraph's Embrace","tags":["Mana"],"gold":{"total":2900,"purchasable":false},"maps":{"11":true}},
 "2003":{"name":"Health Potion","tags":["Consumable"],"gold":{"total":50,"purchasable":true},"maps":{"11":true}},
 "223116":{"name":"Rylai's (Arena)","tags":["Health"],"gold":{"total":2600,"purchasable":true},"maps":{"11":false}}
}}`

const runesJSON = `[{"id":8400,"name":"Resolve","icon":"perk-images/Styles/7204_Resolve.png","slots":[
 {"runes":[{"id":8437,"name":"Grasp of the Undying","icon":"grasp.png"}]},
 {"runes":[{"id":8446,"name":"Demolish","icon":"demolish.png"}]}]}]`

const champJSON = `{"data":{
 "Singed":{"id":"Singed","key":"27","name":"Singed","tags":["Tank","Mage"],"info":{"attack":4,"magic":7},"stats":{"attackrange":125}},
 "Darius":{"id":"Darius","key":"122","name":"Darius","tags":["Fighter","Tank"],"info":{"attack":9,"magic":0},"stats":{"attackrange":175}},
 "Jayce":{"id":"Jayce","key":"126","name":"Jayce","tags":["Fighter","Marksman"],"info":{"attack":8,"magic":3},"stats":{"attackrange":125}},
 "Kayle":{"id":"Kayle","key":"10","name":"Kayle","tags":["Fighter","Support"],"info":{"attack":6,"magic":7},"stats":{"attackrange":175}},
 "Ezreal":{"id":"Ezreal","key":"81","name":"Ezreal","tags":["Marksman","Mage"],"info":{"attack":7,"magic":6},"stats":{"attackrange":550}}
}}`

func TestParseItems(t *testing.T) {
	items, err := ParseItems([]byte(itemJSON))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id              int
		completed, boot bool
	}{
		{1001, false, false}, // plain boots aren't a boots choice
		{3009, false, true},
		{1056, false, false}, // starter
		{1026, false, false}, // component
		{3116, true, false},
		{3003, true, false}, // only "upgrades" into an item you can't buy
		{2003, false, false},
		{223116, false, false}, // other game mode
	}
	for _, c := range cases {
		it := items[c.id]
		if it.Completed != c.completed || it.Boots != c.boot {
			t.Errorf("%d %s: completed=%v boots=%v, want %v %v", c.id, it.Name, it.Completed, it.Boots, c.completed, c.boot)
		}
	}
}

func TestParseRunes(t *testing.T) {
	runes, styles, err := ParseRunes([]byte(runesJSON))
	if err != nil {
		t.Fatal(err)
	}
	if styles[8400].Name != "Resolve" {
		t.Errorf("style = %+v", styles[8400])
	}
	if r := runes[8437]; !r.Keystone || r.Style != 8400 {
		t.Errorf("grasp = %+v", r)
	}
	if runes[8446].Keystone {
		t.Error("Demolish is not a keystone")
	}
}

func TestParseChampions(t *testing.T) {
	champs, err := ParseChampions([]byte(champJSON))
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{27: AP, 122: AD, 126: AD, 10: Mixed, 81: Mixed}
	for key, dmg := range want {
		if champs[key].Damage != dmg {
			t.Errorf("%s damage = %s, want %s", champs[key].Name, champs[key].Damage, dmg)
		}
	}
	if champs[122].Ranged || !champs[81].Ranged {
		t.Error("ranged flags wrong")
	}
	d := &Data{Champions: champs}
	if c, ok := d.ChampionByName("darius"); !ok || c.Key != 122 {
		t.Errorf("ChampionByName = %+v, %v", c, ok)
	}
}

func TestLoaderCachesAndFallsBack(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		fetches.Add(1)
		switch r.URL.Path {
		case "/api/versions.json":
			w.Write([]byte(`["16.24.1","16.23.1"]`))
		case "/cdn/16.24.1/data/en_US/item.json":
			w.Write([]byte(itemJSON))
		case "/cdn/16.24.1/data/en_US/runesReforged.json":
			w.Write([]byte(runesJSON))
		case "/cdn/16.24.1/data/en_US/champion.json":
			w.Write([]byte(champJSON))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	l := &Loader{BaseURL: srv.URL, CacheDir: t.TempDir()}
	d, err := l.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d.Version != "16.24.1" || len(d.Versions) != 2 || len(d.Champions) != 5 || !d.Items[3116].Completed {
		t.Fatalf("loaded %+v", d.Version)
	}

	// With the CDN down, the cached copy is used.
	up.Store(false)
	d, err = l.Load(context.Background())
	if err != nil {
		t.Fatalf("offline load: %v", err)
	}
	if d.Version != "16.24.1" || len(d.Versions) != 2 || len(d.Champions) != 5 {
		t.Errorf("offline load got version %q, versions %v", d.Version, d.Versions)
	}
}

func TestRecentPatches(t *testing.T) {
	d := &Data{Version: "16.24.1", Versions: []string{"16.24.1", "16.23.2", "16.23.1", "16.22.1", "16.21.1", "lolpatch_7.20"}}
	if got := d.RecentPatches(3); !slices.Equal(got, []string{"16.24", "16.23", "16.22"}) {
		t.Errorf("got %v", got)
	}
	if got := (&Data{Version: "16.24.1"}).RecentPatches(3); !slices.Equal(got, []string{"16.24"}) {
		t.Errorf("no version list: %v", got)
	}
	if Patch("16.24.846.9498") != "16.24" || ComparePatches("16.9", "16.22") >= 0 {
		t.Error("Patch or ComparePatches wrong")
	}
}

func TestCompareVersions(t *testing.T) {
	if compareVersions("16.9.1", "16.24.1") >= 0 {
		t.Error("16.9.1 should sort before 16.24.1")
	}
}
