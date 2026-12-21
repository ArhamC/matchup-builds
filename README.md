# Matchup Builds

The best runes and build path for a League of Legends champion against
every lane opponent, worked out from the ranked games of the champion's
best one-tricks. Built for **Singed**, works for any
champion.

Pick your lane opponent and the site shows the rune page, 3-item build
path, starting items, boots, summoner spells and skill order that won the
most for top Singed players in that matchup.

![Go](https://img.shields.io/badge/Go-1.27-00ADD8) ![SQLite](https://img.shields.io/badge/SQLite-pure%20Go-003B57)

## How it works

```
Riot API                    collector                 SQLite            website
─────────                   ─────────                 ──────            ───────
Challenger/GM ladders  ──▶  find the champion's  ──▶  players     ──▶  /api/build?vs=Darius
champion mastery            mains (mastery,           games            /api/matchups
match history               recently active)          (runes, items    champion picker,
match + timeline       ──▶  extract each game    ──▶   in buy order,   build cards,
                            they played on it          opponent...)    matchup table
```

1. **Find the players.** The collector reads the Challenger,
   Grandmaster and Master ladders of each server (KR, EUW and NA by
   default) and keeps
   players with at least 250,000 mastery points on the champion who played
   it recently.
2. **Collect their games.** For each player it pulls ranked solo games on
   the champion from the current patch and the two before it (Riot's patch
   list decides which those are, so the window moves with each new patch). From the match it takes runes, summoner spells
   and the lane opponent. From the match timeline it takes
   items in the order they were bought (undone purchases removed) and the
   order abilities were maxed.
3. **Recommend.** For a matchup, games against that lane opponent are
   grouped by each choice (rune page, first item, boots...). Each option's
   win rate is adjusted for sample size, and options seen in under 3 games
   or under 15% of games rank below the rest, so a 2–0 fluke can't beat a
   12–8 staple.
4. **Build path.** Items are picked one slot at a time among games that
   started the same way, so the path is something players actually build.

### Rate limits

A free development key allows 20 requests a second and 100 every 2
minutes. The client paces itself under both limits and honours
`Retry-After` on a 429. Mastery lookups and already-seen matches are
cached in the database (mastery for 7 days), so only the first run is slow:
checking ~33,000 ladder players takes about 11 hours on a development key,
highest LP first, plus a couple of hours for games. Later runs only fetch
new games. Set `LADDER_TIERS=challenger,grandmaster` for a ~2 hour run.

## Run it

You need Go 1.27+ and a Riot API key.

1. Get a free development key at <https://developer.riotgames.com>. Sign
   in, and the key is on the dashboard. Development keys expire every 24
   hours; regenerate the key there when that happens.
2. Put it in a `.env` file in this folder. Git ignores it:

   ```
   RIOT_API_KEY=RGAPI-...
   ```

3. Collect games, then start the site:

   ```sh
   go run ./cmd/collect
   go run ./cmd/server
   ```

4. Open <http://localhost:8080>.

Running the collector again only fetches what's new. Stopping it with
Ctrl+C keeps everything saved so far.

## Configuration

Settings come from environment variables or `.env`.

| Variable           | Default                  | Description                                         |
|--------------------|--------------------------|-----------------------------------------------------|
| `RIOT_API_KEY`     | (none)                   | Riot API key (needed to collect)                    |
| `CHAMPION`         | `Singed`                 | Champion to analyse                                 |
| `PLATFORMS`        | `KR,EUW1,NA1`            | Servers to search for players                       |
| `LADDER_TIERS`     | `challenger,grandmaster,master` | Ladders to search (Master is ~10,000 players per server) |
| `MIN_MASTERY`      | `250000`                 | Mastery points that make someone a main             |
| `MAX_PLAYERS`      | `100`                    | Most players to follow, highest LP first            |
| `GAMES_PER_PLAYER` | `30`                     | Newest ranked games checked per player (max 100)    |
| `PATCHES`          | `3`                      | Use games from the current patch and the ones before it (3 = current + last two) |
| `HISTORY_DAYS`     | `60`                     | Never look further back than this many days         |
| `RIOT_RATE_LIMITS` | `20:1,100:120`           | Requests:seconds windows (raise for a production key) |
| `COLLECT_EVERY`    | `0` (off)                | Make the server collect on a schedule, like `6h`    |
| `DATA_DIR`         | `data`                   | Where the database and Data Dragon cache go         |
| `PORT`             | `8080`                   | Website port                                        |

## API

| Method | Path                               | Description                                   |
|--------|------------------------------------|-----------------------------------------------|
| `GET`  | `/api/meta`                        | Champion, patch, game count, names and icons  |
| `GET`  | `/api/build?vs=122`                | Best build against a lane opponent (by champion key) |
| `GET`  | `/api/matchups`                    | Every lane matchup                            |
| `GET`  | `/api/players`                     | The players the data comes from               |
| `GET`  | `/healthz`                         | Health check                                  |

## Project layout

```
cmd/collect/          one-off collection run
cmd/server/           website (and optional scheduled collection)
internal/riot/        Riot API client and rate limiter
internal/ddragon/     items, runes and champions from Data Dragon
internal/collector/   finds players, turns matches + timelines into games
internal/analysis/    recommendations and the matchup table
internal/store/       SQLite storage
internal/api/         JSON API
web/static/           the page (plain HTML, CSS, JavaScript)
```

## Tests

```sh
go test ./...
```

The tests use fake Riot and Data Dragon servers, so they need no API key.

## Where the idea came from

[onetricks.gg](https://www.onetricks.gg/champions/ranking/Singed) ranks
the best one-tricks, and its per-matchup builds are a paid feature. This
project doesn't scrape it: the site's `/api/` is closed to bots in
robots.txt and its pages sit behind bot protection. Instead it works the
same kind of answer out from Riot's official API.

---

Matchup Builds isn't endorsed by Riot Games and doesn't reflect the views
or opinions of Riot Games or anyone officially involved in producing or
managing Riot Games properties. Riot Games, and all associated properties
are trademarks or registered trademarks of Riot Games, Inc.
