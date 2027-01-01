# LCU Match History Notes (ARAM Mayhem)

Notes from capturing real League Client Update (LCU) responses for ARAM Mayhem (queue `2400`) on patch `16.24.846.9498`.

## Endpoints Captured

1. **Matchlist**: `GET /lol-match-history/v1/products/lol/{puuid}/matches?begIndex=0&endIndex=50`
   - Saved (redacted, trimmed to 3 representative games) as `../testdata/mayhem_matchlist.json`.
   - **Important**: Each entry in `games.games[]` only includes **1** element in `participants[]` and `participantIdentities[]` (the querying player only). Full 10-player data requires calling the game detail endpoint below.
   - `games.games[]` in the live capture contained both queue `2400` (`gameMode: "KIWI"`) and queue `720` (`gameMode: "ARAM"`).

2. **Game Detail**: `GET /lol-match-history/v1/games/{gameId}`
   - Saved (redacted) as `../testdata/mayhem_game.json` (real game `1772974944`, duration `1189` seconds, 10 participants, up to 5 augments populated).

## `queueId` Field Locations

| Endpoint | JSON Path | Observed Value (Mayhem) | Other Observed Value |
| --- | --- | --- | --- |
| Matchlist | `games.games[].queueId` | `2400` | `720` (ARAM Clash) |
| Game Detail | `queueId` | `2400` | — |

Additional mode metadata at the same level as `queueId`:

- `gameMode`: `"KIWI"` for queue `2400` (do **not** filter by `gameMode == "ARAM"`; always filter by `queueId == 2400`).
- `gameType`: `"MATCHED_GAME"`
- `mapId`: `12`
- `endOfGameResult`: `"GameComplete"`
- `gameModeMutators`: array of strings, observed values included `["mapskin_map12_bloom"]`, `["mapskin_ha_bilgewater"]`, and `[]`.

## Augment Field Paths

Augments are stored as integer IDs directly on each participant's `stats` object (6 fixed slots). Unused slots have value `0`.

| Endpoint | JSON Paths | Type | Unused Value |
| --- | --- | --- | --- |
| Game Detail | `participants[].stats.playerAugment1` .. `participants[].stats.playerAugment6` | `number` (integer ID) | `0` |
| Matchlist | `games.games[].participants[].stats.playerAugment1` .. `games.games[].participants[].stats.playerAugment6` | `number` (integer ID) | `0` |

### Observations from Real Games

- In game `1772974944` (`1189s`), 8 of 10 participants had 5 augments populated (`playerAugment1`–`playerAugment5` non-zero, `playerAugment6 == 0`) and 2 participants had 4 augments populated (`playerAugment5 == 0`, `playerAugment6 == 0`).
- In shorter game `1773154764` (`516s`), only `playerAugment1` and `playerAugment2` were non-zero.
- Example observed augment IDs from game `1772974944`: `1005`, `1048`, `1238`, `1315`, `1420`, `2009`, `2123`, `3078`, `3121`.
- No augment names, descriptions, or nested augment objects are returned by these LCU endpoints — only numeric IDs.

## Redactions Applied to Fixtures

All personal and account identifiers were replaced in both fixture files:

- `accountId`, `currentAccountId`, and `summonerId` → `0`
- `puuid` → deterministic synthetic UUIDs (`00000000-0000-0000-0000-000000000001`, etc.)
- `gameName` → `"Player1"`, `"Player2"`, ...
- `summonerName` and `matchHistoryUri` → `""`
- `tagLine` → `"REDACT"`
- `platformId` and `currentPlatformId` → `"REGION"`

`testdata/mayhem_matchlist.json` was trimmed from 20 games to 3 representative entries (two queue `2400` games — one short with 2 augments and one full matching `mayhem_game.json` — plus one queue `720` game for queue-filter testing), with `gameCount`, `gameIndexBegin`, and `gameIndexEnd` updated accordingly.

No credentials, lockfile contents, or real player names are stored in the repository.
