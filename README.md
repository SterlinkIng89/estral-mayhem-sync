# estral-mayhem-sync

Lightweight Windows system tray agent that syncs your ARAM Mayhem (`queueId` `2400`) match history from the local League of Legends client to Estral Insight.

## What It Does

- Detects the local League of Legends client via its lockfile on your machine.
- Listens for completed games over the local client WebSocket API.
- Filters strictly for ARAM Mayhem matches (`queueId` `2400`).
- Queues pending uploads locally in `%APPDATA%\EstralMayhemSync\state.json` and retries transient failures.
- Uploads match records over HTTPS to the Estral Insight API using a device pairing token.
- Runs as a single-instance Windows system tray app with optional launch at sign-in and rotating local logs (`agent.log`).

## Data Sent and Privacy

### What Is Sent

When linking your signed-in Riot account to `POST /api/mayhem/link`, the agent sends **only** public Riot ID data (no credentials):

- `puuid` — Riot account PUUID.
- `gameName` — Riot ID game name.
- `tagLine` — Riot ID tag line.
- `platformId` — Regional platform identifier (for example, `LA1`).

When uploading a match to `POST /api/mayhem/ingest`, the agent sends **only**:

- `platformId` — Regional platform identifier (for example, `LA1`).
- `gameId` — Numeric match ID.
- `match` — The raw match JSON object for ARAM Mayhem (`queueId` `2400`).

During device pairing and authentication, the agent also sends the temporary 8-character pairing code (`code`) when polling `GET /api/mayhem/pair/status`, and the resulting device bearer token (`Authorization: Bearer <token>`) on `POST /api/mayhem/link` and `POST /api/mayhem/ingest` requests.

### What Is Never Sent

- The League client `lockfile` or any of its contents.
- LCU credentials (local port, process ID, password, or basic auth headers).
- Riot account passwords, session cookies, or OAuth/access tokens.
- Matches from any queue other than ARAM Mayhem (`queueId !== 2400`).
- Unrelated local files, environment variables, or system credentials.

See [docs/API.md](docs/API.md) for the full HTTP contract.

## Install from Releases

1. Download `mayhem-sync.exe` and `checksums.txt` from the latest [GitHub Release](https://github.com/SterlinkIng89/estral-mayhem-sync/releases).
2. Verify the SHA-256 checksum in PowerShell before running the binary:

   ```powershell
   $expected = (Get-Content .\checksums.txt).Split(' ', [System.StringSplitOptions]::RemoveEmptyEntries)[0].ToLowerInvariant()
   $actual = (Get-FileHash .\mayhem-sync.exe -Algorithm SHA256).Hash.ToLowerInvariant()
   if ($actual -eq $expected) {
       Write-Output "Checksum OK: $actual"
   } else {
       Write-Error "Checksum mismatch! Expected $expected, got $actual"
   }
   ```

3. Move `mayhem-sync.exe` to a folder of your choice and run it. An icon will appear in the Windows system tray.

## Pairing Your Account

An **Estral account** is required before you can pair the agent.

1. Create or sign in to your Estral account on the Estral Insight website.
2. Launch `mayhem-sync.exe`. On first run (when no token is saved), pairing starts automatically. You can also trigger it at any time from the tray menu by clicking **Pair account**.
3. Your default browser opens `<FRONTEND_URL>/mayhem/pair?code=<code>` with an 8-character pairing code (valid for 10 minutes).
4. Approve the pairing request in the browser while signed in to your Estral account.
5. The agent receives a one-time device bearer token, stores it in `config.json`, links your currently signed-in Riot account (`puuid`, `gameName`, `tagLine`, `platformId`), and begins watching for ARAM Mayhem matches.

To reset or customize your API base URL, edit `apiBase` in `%APPDATA%\EstralMayhemSync\config.json` and restart the agent. Logs are stored in the same directory (`agent.log`) and can be opened from the tray menu.

## Local Development vs Production

| Mode | API Base URL | Local State Directory |
| --- | --- | --- |
| Local development (unreleased local runs / dev flag) | `http://localhost:3001` | `%APPDATA%\EstralMayhemSync-Dev` |
| Production release build | `https://endpoints.estralinsight.com` | `%APPDATA%\EstralMayhemSync` |

- Local development runs target `http://localhost:3001` (with `FRONTEND_URL=http://localhost:5173`) and store config, queue state, and logs in an isolated directory (`%APPDATA%\EstralMayhemSync-Dev`).
- Release builds target `https://endpoints.estralinsight.com` over HTTPS and store data in `%APPDATA%\EstralMayhemSync`.
- Loopback HTTP is allowed only for local development; production uses HTTPS. Both environments share the same database.

## Build from Source

### Prerequisites

- Go `1.26.1` or newer (see [go.mod](go.mod))
- Windows (or cross-compiling to `windows/amd64`)

### Build

```powershell
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
go build -trimpath -ldflags "-H=windowsgui -s -w -X main.version=dev" -o dist/mayhem-sync.exe ./cmd/mayhem-sync
```

### Verify

```powershell
go vet ./...
go test ./...
```

To run with the race detector (matches CI on Windows):

```powershell
$env:CGO_ENABLED = "1"
go test -race ./...
```

## Riot Policy Note

This tool reads **only your own personal match history** from the local League of Legends client on your computer, solely while you are running the client. It does not automate gameplay, modify game files, interact with in-game memory, or provide any competitive advantage.

## Disclaimer

`estral-mayhem-sync` isn't endorsed by Riot Games and doesn't reflect the views or opinions of Riot Games or anyone officially involved in producing or managing Riot Games properties. Riot Games, and all associated properties are trademarks or registered trademarks of Riot Games, Inc.

## Contributing & Security

- Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.
- Report security vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

Licensed under the [MIT License](LICENSE).
