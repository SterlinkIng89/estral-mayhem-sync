# Estral Mayhem Sync API Contract (v2)

This document defines the HTTP contract between the `estral-mayhem-sync` Windows tray agent, the Estral Insight website, and the Estral backend.

Base path: `/api/mayhem` (the Adonis route group already uses prefix `api`). All endpoints accept and return JSON (`Content-Type: application/json`) over HTTPS in production (loopback HTTP is allowed in local dev).

## Environments (Local Dev vs Production)

| Environment | Backend API | Frontend Origin (`FRONTEND_URL`) | Agent Local State Directory |
| --- | --- | --- | --- |
| Local development | `http://localhost:3001` | `http://localhost:5173` (Vite) | `%APPDATA%\EstralMayhemSync-Dev` |
| Production release | `https://endpoints.estralinsight.com` | Production web origin | `%APPDATA%\EstralMayhemSync` |

- Local development and production share the same database.
- The desktop agent targets `http://localhost:3001` when running in dev mode (unreleased local runs / dev flag) with isolated local state (`%APPDATA%\EstralMayhemSync-Dev`), and targets `https://endpoints.estralinsight.com` when compiled as a production release build.

## Contract Summary

```text
Device flow (no auth header):
POST /api/mayhem/pair/start
     -> 200 { code: string, expiresAt: string (ISO8601), authorizeUrl: string }
GET  /api/mayhem/pair/status?code=XXXX
     -> 200 { status: "pending" }
     |  200 { status: "authorized", token: string }   (token returned once, then consumed)
     |  410 { status: "expired" }

User authorization (Insight JWT, existing authMiddleware):
POST /api/mayhem/pair/authorize
     body: { code: string }
     -> 200 { status: "authorized" }
     |  404 { error: "unknown_code" }
     |  410 { error: "expired" }

Device endpoints (Authorization: Bearer <device token>):
POST /api/mayhem/link
     body: { puuid: string, gameName: string, tagLine: string, platformId: string }
     -> 200 { status: "linked" | "already_linked", verified: boolean }
     |  409 { error: "account_linked_to_other_user" }
     |  401
POST /api/mayhem/ingest
     body: { platformId: string, gameId: number, match: object }
     -> 201 { status: "created" }
     |  200 { status: "duplicate" }
     |  401
     |  403 { error: "account_not_linked" }
     |  413
     |  422 { error: "invalid_queue" }
     |  429

Web endpoints (Insight JWT):
GET    /api/mayhem/devices
DELETE /api/mayhem/devices/:id
GET    /api/mayhem/accounts
DELETE /api/mayhem/accounts/:id
GET    /api/mayhem/matches
```

## Rules and Invariants

- **Pairing code format**: Exactly 8 characters from `ABCDEFGHJKMNPQRSTUVWXYZ23456789`.
- **Pairing code TTL**: 10 minutes from creation (`expiresAt` is an ISO 8601 UTC timestamp).
- **Authorization URL**: `<FRONTEND_URL>/mayhem/pair?code=<code>`.
- **One-time token delivery**: Once a pairing code is authorized, `GET /api/mayhem/pair/status` returns the bearer `token` **exactly once**, after which the code is consumed.
- **Device token format**: `emt_<43 chars base64url>` (32 random bytes). Only the SHA-256 hash is stored on the backend.
- **Identity model**: One Insight user can own several device tokens and several linked Riot accounts. A `puuid` can be linked to only one Insight user. Linked accounts start as `verified = false`; account verification is handled separately.
- **Deduplication key**: Matches are uniquely identified and deduplicated by `(platformId, gameId)`. If two users or two simultaneous requests submit the same `(platformId, gameId)`, exactly one returns `201`, all others return `200`, and only one match is stored.
- **Ingest ownership**: At least one participant `puuid` in `match.participantIdentities[].player.puuid` must be linked to the token owner; otherwise ingest returns `403 { error: "account_not_linked" }`.
- **Request size limit**: Ingest bodies over 256 KB are rejected with `413`.
- **Queue restriction**: Only ARAM Mayhem matches (`queueId === 2400`) are accepted by the ingest endpoint.
- **Data minimization**: The agent sends only public Riot ID metadata (`puuid`, `gameName`, `tagLine`, `platformId`) when linking and match JSON (`platformId`, `gameId`, `match`) when ingesting, never the League client lockfile or LCU credentials.

---

## Endpoints

### 1. Start Pairing

`POST /api/mayhem/pair/start`

Initiates a new device pairing session (no auth header) and returns an 8-character pairing code, its expiration timestamp, and the URL the user opens to authorize the agent.

#### Request

No request body is required.

```http
POST /api/mayhem/pair/start HTTP/1.1
Host: endpoints.estralinsight.com
Accept: application/json
```

#### Responses

##### `200 OK`

```json
{
  "code": "AB23CD45",
  "expiresAt": "2026-12-30T22:03:10Z",
  "authorizeUrl": "https://estral.example.com/mayhem/pair?code=AB23CD45"
}
```

| Field | Type | Description |
| --- | --- | --- |
| `code` | `string` | 8-character pairing code from `ABCDEFGHJKMNPQRSTUVWXYZ23456789` with a 10-minute TTL. |
| `expiresAt` | `string` | Expiration timestamp formatted as ISO 8601 UTC. |
| `authorizeUrl` | `string` | `<FRONTEND_URL>/mayhem/pair?code=<code>`, where the signed-in user approves the pairing code. |

---

### 2. Poll Pairing Status

`GET /api/mayhem/pair/status?code=XXXX`

Polls the authorization status of a pairing code issued by `POST /api/mayhem/pair/start` (no auth header).

#### Request

Query parameter:

| Parameter | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | `string` | Yes | The 8-character pairing code returned by `/api/mayhem/pair/start`. |

```http
GET /api/mayhem/pair/status?code=AB23CD45 HTTP/1.1
Host: endpoints.estralinsight.com
Accept: application/json
```

#### Responses

##### `200 OK` — Pending

The code is valid and has not yet been authorized by the user.

```json
{
  "status": "pending"
}
```

##### `200 OK` — Authorized (token returned once)

The user authorized the pairing code. The backend returns the device token (`emt_<43 chars base64url>`) **exactly once**, then consumes the code so subsequent calls cannot reissue the token.

```json
{
  "status": "authorized",
  "token": "<emt_...>"
}
```

##### `410 Gone` — Expired

The pairing code has exceeded its 10-minute TTL or has already been consumed.

```json
{
  "status": "expired"
}
```

---

### 3. Authorize Pairing (Website)

`POST /api/mayhem/pair/authorize`

Called by the Estral Insight website on behalf of a signed-in user to authorize a pending device pairing code. Requires an Insight JWT (existing `authMiddleware`). Idempotent for the same user.

#### Request

Headers:

| Header | Value | Required |
| --- | --- | --- |
| `Authorization` | `Bearer <insight-jwt>` | Yes |
| `Content-Type` | `application/json` | Yes |

Body:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | `string` | Yes | The 8-character pairing code from `authorizeUrl`. |

```http
POST /api/mayhem/pair/authorize HTTP/1.1
Host: endpoints.estralinsight.com
Authorization: Bearer <insight-jwt>
Content-Type: application/json

{
  "code": "AB23CD45"
}
```

#### Responses

##### `200 OK`

The code is authorized for the authenticated user (also returned when the same user authorizes it again).

```json
{
  "status": "authorized"
}
```

##### `404 Not Found`

The provided code does not exist.

```json
{
  "error": "unknown_code"
}
```

##### `410 Gone`

The pairing code has exceeded its 10-minute TTL or is no longer active.

```json
{
  "error": "expired"
}
```

---

### 4. Link Riot Account

`POST /api/mayhem/link`

Links the currently signed-in Riot account to the Insight user that owns the device token. Requires a valid device bearer token. Linked accounts start with `verified: false`; a `puuid` can only be linked to one Insight user.

#### Request

Headers:

| Header | Value | Required |
| --- | --- | --- |
| `Authorization` | `Bearer <token>` | Yes |
| `Content-Type` | `application/json` | Yes |

Body:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `puuid` | `string` | Yes | Riot account PUUID of the signed-in player. |
| `gameName` | `string` | Yes | Riot ID game name. |
| `tagLine` | `string` | Yes | Riot ID tag line. |
| `platformId` | `string` | Yes | Regional platform identifier (for example, `LA1`). |

```http
POST /api/mayhem/link HTTP/1.1
Host: endpoints.estralinsight.com
Authorization: Bearer <token>
Content-Type: application/json

{
  "puuid": "00000000-0000-0000-0000-000000000000",
  "gameName": "PlayerName",
  "tagLine": "LAS",
  "platformId": "LA1"
}
```

#### Responses

##### `200 OK`

The account was linked to the token owner (`"linked"`), or was already linked to the same user (`"already_linked"`).

```json
{
  "status": "linked",
  "verified": false
}
```

##### `409 Conflict`

The `puuid` is already linked to a different Insight user.

```json
{
  "error": "account_linked_to_other_user"
}
```

##### `401 Unauthorized`

The `Authorization` header is missing, malformed, or contains an invalid/revoked device token.

```json
{
  "error": "unauthorized",
  "message": "Invalid or missing bearer token."
}
```

---

### 5. Ingest Match

`POST /api/mayhem/ingest`

Uploads a completed ARAM Mayhem match payload from the agent. Requires a valid device bearer token obtained from pairing.

#### Request

Headers:

| Header | Value | Required |
| --- | --- | --- |
| `Authorization` | `Bearer <token>` | Yes |
| `Content-Type` | `application/json` | Yes |

Body (maximum size 256 KB):

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `platformId` | `string` | Yes | Regional platform identifier (part 1 of dedupe key). |
| `gameId` | `number` | Yes | Match game ID (part 2 of dedupe key). |
| `match` | `object` | Yes | Raw match JSON payload from the local League client. Must have `queueId` equal to `2400` and include at least one participant `puuid` in `participantIdentities[].player.puuid` linked to the token owner. |

```http
POST /api/mayhem/ingest HTTP/1.1
Host: endpoints.estralinsight.com
Authorization: Bearer <token>
Content-Type: application/json

{
  "platformId": "LA1",
  "gameId": 1234567890,
  "match": {
    "gameId": 1234567890,
    "platformId": "LA1",
    "queueId": 2400,
    "gameMode": "KIWI",
    "gameDuration": 1042,
    "participants": [],
    "participantIdentities": [
      {
        "participantId": 1,
        "player": {
          "puuid": "00000000-0000-0000-0000-000000000000"
        }
      }
    ]
  }
}
```

#### Responses

##### `201 Created`

The match was newly accepted and stored. For concurrent or multi-user submissions of the same `(platformId, gameId)`, exactly one request receives `201` and all others receive `200`.

```json
{
  "status": "created"
}
```

##### `200 OK` — Duplicate

A match with the same `(platformId, gameId)` dedupe key was already ingested.

```json
{
  "status": "duplicate"
}
```

##### `401 Unauthorized`

The `Authorization` header is missing, malformed, or contains an invalid/revoked device token.

```json
{
  "error": "unauthorized",
  "message": "Invalid or missing bearer token."
}
```

##### `403 Forbidden`

No participant `puuid` in `match.participantIdentities[].player.puuid` is linked to the token owner.

```json
{
  "error": "account_not_linked"
}
```

##### `413 Payload Too Large`

The request body exceeds the 256 KB limit.

##### `422 Unprocessable Entity`

The match payload does not belong to ARAM Mayhem (`queueId !== 2400`).

```json
{
  "error": "invalid_queue",
  "message": "Only ARAM Mayhem matches (queueId 2400) are accepted."
}
```

##### `429 Too Many Requests`

The client has exceeded the rate limit for ingest requests.

---

### 6. Web Endpoints (Insight JWT)

These endpoints are used by the Estral Insight web application and require an Insight JWT (`authMiddleware`).

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/api/mayhem/devices` | List device tokens owned by the signed-in user. |
| `DELETE` | `/api/mayhem/devices/:id` | Revoke and delete a device token owned by the user. |
| `GET` | `/api/mayhem/accounts` | List Riot accounts linked to the signed-in user. |
| `DELETE` | `/api/mayhem/accounts/:id` | Unlink a Riot account from the user. |
| `GET` | `/api/mayhem/matches` | List matches ingested for the user. |

---

## Privacy

### What Is Sent

- Pairing code (`code`) when polling `GET /api/mayhem/pair/status`.
- Device bearer token (`Authorization: Bearer <token>`) on `POST /api/mayhem/link` and `POST /api/mayhem/ingest`.
- Signed-in Riot account metadata (public Riot ID data, no credentials) on `POST /api/mayhem/link`:
  - `puuid`
  - `gameName`
  - `tagLine`
  - `platformId`
- Match identifiers and payload on `POST /api/mayhem/ingest`:
  - `platformId`
  - `gameId`
  - `match` (the match JSON object for `queueId === 2400`)

### What Is Never Sent

- The League client `lockfile` or any of its contents.
- LCU credentials (local API port, process ID, password, or basic auth header).
- Riot account passwords, session cookies, or OAuth/access tokens from the League client.
- Matches outside ARAM Mayhem (`queueId !== 2400`).
- Unrelated local files, system environment variables, or credentials from the user's machine.
