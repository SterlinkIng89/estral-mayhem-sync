# Estral Mayhem Sync API Contract

This document defines the HTTP contract between the `estral-mayhem-sync` Windows tray agent and the Estral backend.

All endpoints accept and return JSON (`Content-Type: application/json`) over HTTPS.

## Contract Summary

```text
POST /api/mayhem/pair/start  -> 200 { code: string, expiresAt: string (ISO8601), authorizeUrl: string }
GET  /api/mayhem/pair/status?code=XXXX
     -> 200 { status: "pending" }
     |  200 { status: "authorized", token: string }   (token returned once)
     |  410 { status: "expired" }
POST /api/mayhem/ingest  (Authorization: Bearer <token>)
     body: { platformId: string, gameId: number, match: object }
     -> 201 created | 200 duplicate | 401 bad token | 422 queueId !== 2400
```

## Rules and Invariants

- **Pairing code format**: Exactly 8 characters.
- **Pairing code TTL**: 10 minutes from creation (`expiresAt` is an ISO 8601 UTC timestamp).
- **One-time token delivery**: Once a pairing code is authorized, `GET /api/mayhem/pair/status` returns the bearer `token` **exactly once**.
- **Deduplication key**: Matches are uniquely identified and deduplicated by `(platformId, gameId)`.
- **Queue restriction**: Only ARAM Mayhem matches (`queueId === 2400`) are accepted by the ingest endpoint.
- **Data minimization**: The agent only ever sends match JSON (along with `platformId` and `gameId`), never the League client lockfile or LCU credentials.

---

## Endpoints

### 1. Start Pairing

`POST /api/mayhem/pair/start`

Initiates a new device pairing session and returns an 8-character pairing code, its expiration timestamp, and the URL the user opens to authorize the agent.

#### Request

No request body is required.

```http
POST /api/mayhem/pair/start HTTP/1.1
Host: api.example.com
Accept: application/json
```

#### Responses

##### `200 OK`

```json
{
  "code": "AB12CD34",
  "expiresAt": "2026-12-30T22:03:10Z",
  "authorizeUrl": "https://estral.example.com/pair?code=AB12CD34"
}
```

| Field | Type | Description |
| --- | --- | --- |
| `code` | `string` | 8-character pairing code with a 10-minute TTL. |
| `expiresAt` | `string` | Expiration timestamp formatted as ISO 8601. |
| `authorizeUrl` | `string` | URL where the user approves the pairing code. |

---

### 2. Poll Pairing Status

`GET /api/mayhem/pair/status?code=XXXX`

Polls the authorization status of a pairing code issued by `POST /api/mayhem/pair/start`.

#### Request

Query parameter:

| Parameter | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | `string` | Yes | The 8-character pairing code returned by `/api/mayhem/pair/start`. |

```http
GET /api/mayhem/pair/status?code=AB12CD34 HTTP/1.1
Host: api.example.com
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

The user authorized the pairing code. The backend returns the bearer token **once**; subsequent calls must not reissue the same token.

```json
{
  "status": "authorized",
  "token": "<opaque-bearer-token>"
}
```

##### `410 Gone` — Expired

The pairing code has exceeded its 10-minute TTL or is no longer active.

```json
{
  "status": "expired"
}
```

---

### 3. Ingest Match

`POST /api/mayhem/ingest`

Uploads a completed ARAM Mayhem match payload from the agent. Requires a valid bearer token obtained from pairing.

#### Request

Headers:

| Header | Value | Required |
| --- | --- | --- |
| `Authorization` | `Bearer <token>` | Yes |
| `Content-Type` | `application/json` | Yes |

Body:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `platformId` | `string` | Yes | Regional platform identifier (part 1 of dedupe key). |
| `gameId` | `number` | Yes | Match game ID (part 2 of dedupe key). |
| `match` | `object` | Yes | Raw match JSON payload from the local League client. Must have `queueId` equal to `2400`. |

```http
POST /api/mayhem/ingest HTTP/1.1
Host: api.example.com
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
    "participants": []
  }
}
```

#### Responses

##### `201 Created`

The match was newly accepted and stored.

```json
{
  "status": "created",
  "platformId": "LA1",
  "gameId": 1234567890
}
```

##### `200 OK` — Duplicate

A match with the same `(platformId, gameId)` dedupe key was already ingested.

```json
{
  "status": "duplicate",
  "platformId": "LA1",
  "gameId": 1234567890
}
```

##### `401 Unauthorized`

The `Authorization` header is missing, malformed, or contains an invalid/revoked token.

```json
{
  "error": "unauthorized",
  "message": "Invalid or missing bearer token."
}
```

##### `422 Unprocessable Entity`

The match payload does not belong to ARAM Mayhem (`queueId !== 2400`).

```json
{
  "error": "invalid_queue",
  "message": "Only ARAM Mayhem matches (queueId 2400) are accepted."
}
```

---

## Privacy

### What Is Sent

- Pairing code (`code`) when polling `GET /api/mayhem/pair/status`.
- Agent bearer token (`Authorization: Bearer <token>`) on `POST /api/mayhem/ingest`.
- Match identifiers and payload:
  - `platformId`
  - `gameId`
  - `match` (the match JSON object for `queueId === 2400`)

### What Is Never Sent

- The League client `lockfile` or any of its contents.
- LCU credentials (local API port, process ID, password, or basic auth header).
- Riot account passwords, session cookies, or OAuth/access tokens from the League client.
- Matches outside ARAM Mayhem (`queueId !== 2400`).
- Unrelated local files, system environment variables, or credentials from the user's machine.
