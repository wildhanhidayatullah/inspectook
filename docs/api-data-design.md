# API & Data Design

|                     |                                                                                |
| ------------------- | ------------------------------------------------------------------------------ |
| Product             | Inspectook — Webhook Inspector & Replay                                        |
| Architectural style | Modular monolith codebase with isolated runtime entrypoints                    |
| API style           | Private JSON management API + public webhook capture endpoint                  |
| Database            | PostgreSQL                                                                     |
| UI                  | Server-rendered HTML with small same-origin JavaScript                         |
| Deployment model    | Local, Self-Hosted, Docker Compose                                             |
| Document status     | Living design                                                                  |
| Last updated        | 25 December 2026                                                               |
| Related documents   | [`product-spec.md`](./product-spec.md), [`architecture.md`](./architecture.md) |

## 1. Purpose and Scope

This document defines the domain model, PostgreSQL schema, indexes and constraints, endpoint-token handling, HTTP routes and payloads, pagination, error behavior, and replay-destination policy.

The design follows the product and architecture documents:

- Single-user, local-first developer tool.
- Go modular monolith with separate private dashboard and public receiver processes.
- PostgreSQL accessed through `database/sql` and the pgx `stdlib` driver.
- Explicit SQL; no ORM.
- Capture, persist, inspect, and manually replay. Incoming deliveries are not automatically forwarded.
- Optional ngrok and Cloudflare Quick Tunnel sidecars forward only to the receiver.
- The public receiver accepts webhook traffic; endpoint management and replay are available only through the private interface.

This is the contract. It deliberately excludes user accounts, team permissions, provider-specific signature verification, automatic forwarding, scheduled retries, arbitrary internet replay destinations, and delivery deletion/retention automation.

## 2. Domain Model

### 2.1 Core Entities

| Entity          | Purpose                                                                       | Lifecycle                                              |
| --------------- | ----------------------------------------------------------------------------- | ------------------------------------------------------ |
| `Endpoint`      | A named capture destination with an unpredictable tokenized URL               | Created, active, then deactivated; history is retained |
| `Delivery`      | One HTTP request received by an active endpoint                               | Immutable after insertion                              |
| `ReplayAttempt` | One developer-initiated attempt to send a delivery to an approved destination | Created as in-progress, then finalized with an outcome |
| `AppSettings`   | Singleton application settings, currently the configured public base URL      | Updated by the local developer                         |

### 2.2 Entity Relationship

```mermaid
erDiagram
    ENDPOINT ||--o{ DELIVERY : receives
    DELIVERY ||--o{ REPLAY_ATTEMPT : has

    ENDPOINT {
        uuid id PK
        varchar name
        bytea token_hash UK
        smallint token_key_version
        bytea token_nonce
        bytea token_ciphertext
        timestamptz created_at
        timestamptz deactivated_at
    }

    DELIVERY {
        uuid id PK
        uuid endpoint_id FK
        timestamptz received_at
        varchar method
        text request_path
        text request_query
        jsonb request_headers
        bytea request_body
        bytea body_sha256
        text content_type
        text source_delivery_id
    }

    REPLAY_ATTEMPT {
        uuid id PK
        uuid delivery_id FK
        text destination_url
        boolean include_sensitive_headers
        text outcome
        smallint response_status_code
        jsonb response_headers
        bytea response_body
        boolean response_body_truncated
        bigint duration_ms
        varchar error_code
        varchar error_message
        timestamptz started_at
        timestamptz completed_at
    }

    APP_SETTINGS {
        smallint singleton_id PK
        text public_base_url
        timestamptz updated_at
    }
```

`AppSettings` is a singleton row rather than a general-purpose key/value store; a check constraint permits only `singleton_id = 1`.

### 2.3 Domain Invariants

1. An endpoint token identifies exactly one endpoint.
2. Only active endpoints accept new deliveries.
3. Deactivation never deletes the endpoint or its deliveries.
4. Every accepted capture is a distinct delivery. Repeated or identical requests are not deduplicated.
5. A delivery's method, request metadata, headers, and body do not change after insertion.
6. A delivery may have zero or many replay attempts.
7. Each replay attempt is a separate record and never overwrites the original delivery or another attempt.
8. Only the private dashboard can create endpoints, deactivate endpoints, change settings, or initiate replay.
9. Public Base URL is presentation/configuration metadata. It is never an authentication factor and is not inferred from inbound `Host` or forwarded headers.
10. The source request path contains the endpoint token. The stored `request_path` must therefore use the redacted route template `/hooks/{token}` rather than persist the actual tokenized path.

## 3. PostgreSQL Schema

### 3.1 Data-Type Decisions

| Data                     | PostgreSQL type                 | Rationale                                                                     |
| ------------------------ | ------------------------------- | ----------------------------------------------------------------------------- |
| Entity identifiers       | `UUID`                          | Stable opaque identifiers for API resources and foreign keys                  |
| Timestamps               | `TIMESTAMPTZ`                   | Store instants consistently; render in the viewer's local timezone            |
| Request/response headers | `JSONB`                         | Header names map to arrays of values; convenient structured storage           |
| Original request body    | `BYTEA`                         | Preserve exact received bytes for faithful replay; body may not be JSON       |
| Replay response body     | `BYTEA`                         | Preserve response bytes up to the configured storage limit                    |
| Token lookup digest      | `BYTEA`                         | Store a one-way SHA-256 digest, not the bearer token in plaintext             |
| Encrypted endpoint token | `BYTEA`                         | Allows the private dashboard to reconstruct capture URLs after restart        |
| Outcome and method       | `TEXT` with `CHECK` constraints | Simple, reviewable values without adding PostgreSQL enum migration complexity |
| Public base URL          | `TEXT`                          | A normalized HTTPS origin configured by the local developer                   |

**Why not store webhook bodies in JSONB?** The body is an opaque HTTP payload, not necessarily JSON. PostgreSQL `JSONB` normalizes JSON representation and does not preserve whitespace or duplicate object keys. `BYTEA` preserves the exact request bytes, which is important for inspection and replay. Headers are structured metadata, so `JSONB` is appropriate there. See the PostgreSQL references at the end of this document.

### 3.2 Initial Schema Migration

Create one initial migration containing the four tables below. Future schema changes should use new forward migrations rather than editing a migration that has already been applied.

Suggested files:

```text
migrations/
├── 000001_initial_schema.up.sql
└── 000001_initial_schema.down.sql
```

#### `endpoints`

```sql
CREATE TABLE endpoints (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(80) NOT NULL,
    token_hash BYTEA NOT NULL,
    token_key_version SMALLINT NOT NULL DEFAULT 1,
    token_nonce BYTEA NOT NULL,
    token_ciphertext BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deactivated_at TIMESTAMPTZ NULL,

    CONSTRAINT endpoints_name_nonblank
        CHECK (length(btrim(name)) > 0),
    CONSTRAINT endpoints_token_hash_length
        CHECK (octet_length(token_hash) = 32),
    CONSTRAINT endpoints_token_key_version_positive
        CHECK (token_key_version > 0),
    CONSTRAINT endpoints_token_nonce_length
        CHECK (octet_length(token_nonce) = 12),
    CONSTRAINT endpoints_token_ciphertext_length
        CHECK (octet_length(token_ciphertext) = 59)
);

CREATE UNIQUE INDEX endpoints_name_ci_uq
    ON endpoints (lower(name));

CREATE UNIQUE INDEX endpoints_token_hash_uq
    ON endpoints (token_hash);
```

Design notes:

- Endpoint names are trimmed by the application and compared case-insensitively for uniqueness.
- Names remain reserved after deactivation so old and inactive endpoints cannot become ambiguous in the dashboard.
- `deactivated_at IS NULL` means active. There is no separate `is_active` column because it would duplicate the same state.
- Endpoints are deactivated, not physically deleted.
- The application generates the token and both token representations before inserting the row.

#### `deliveries`

```sql
CREATE TABLE deliveries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    endpoint_id UUID NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    method VARCHAR(10) NOT NULL,
    request_path TEXT NOT NULL DEFAULT '/hooks/{token}',
    request_query TEXT NOT NULL DEFAULT '',
    request_headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    request_body BYTEA NOT NULL DEFAULT ''::bytea,
    body_sha256 BYTEA NOT NULL,
    content_type TEXT NULL,
    source_delivery_id VARCHAR(255) NULL,

    CONSTRAINT deliveries_endpoint_fk
        FOREIGN KEY (endpoint_id) REFERENCES endpoints(id) ON DELETE RESTRICT,
    CONSTRAINT deliveries_method_allowed
        CHECK (method IN ('POST', 'PUT', 'PATCH', 'DELETE')),
    CONSTRAINT deliveries_headers_object
        CHECK (jsonb_typeof(request_headers) = 'object'),
    CONSTRAINT deliveries_body_sha256_length
        CHECK (octet_length(body_sha256) = 32)
);

CREATE INDEX deliveries_received_id_idx
    ON deliveries (received_at DESC, id DESC);

CREATE INDEX deliveries_endpoint_received_id_idx
    ON deliveries (endpoint_id, received_at DESC, id DESC);

CREATE INDEX deliveries_method_received_id_idx
    ON deliveries (method, received_at DESC, id DESC);
```

Design notes:

- One row represents one accepted HTTP request, even if the same source event is delivered more than once.
- `request_body` contains the exact bytes read from the request body.
- `body_sha256` is calculated by Go from the exact stored bytes and can detect accidental corruption or an unexpected mismatch. It is not an authenticity mechanism against an attacker who can modify both the body and its digest in the database.
- `request_headers` is a JSON object whose values are arrays of strings, for example `{"Content-Type":["application/json"]}`. This keeps repeated header values.
- Go's `http.Header` representation is parsed metadata; it does not preserve the original wire-level header order or casing. The product must not claim otherwise.
- Hop-by-hop/transport-managed headers are excluded from the stored replayable header map. The receiver records the method and content length/body size separately where needed.
- Sensitive header values are stored as received so a developer can explicitly opt into replaying them. They are masked in dashboard/API output by default.
- `request_path` is deliberately redacted to `/hooks/{token}`. The original raw query string is stored separately in `request_query`; query values can themselves contain secrets and must be treated as sensitive data.
- `source_delivery_id` is optional metadata extracted from common provider headers (for example `X-GitHub-Delivery` or `Webhook-Id`). It is not unique and is never used to deduplicate deliveries.
- Body-size enforcement is performed by the receiver before insertion. The configured application limit defaults to 1 MiB; the limit is not hard-coded into the schema so it can be adjusted within application policy.

#### `replay_attempts`

```sql
CREATE TABLE replay_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    delivery_id UUID NOT NULL,
    destination_url VARCHAR(2048) NOT NULL,
    include_sensitive_headers BOOLEAN NOT NULL DEFAULT FALSE,
    outcome TEXT NOT NULL DEFAULT 'in_progress',
    response_status_code SMALLINT NULL,
    response_headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    response_body BYTEA NOT NULL DEFAULT ''::bytea,
    response_body_truncated BOOLEAN NOT NULL DEFAULT FALSE,
    duration_ms BIGINT NULL,
    error_code VARCHAR(80) NULL,
    error_message VARCHAR(512) NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ NULL,

    CONSTRAINT replay_attempts_delivery_fk
        FOREIGN KEY (delivery_id) REFERENCES deliveries(id) ON DELETE RESTRICT,
    CONSTRAINT replay_attempts_outcome_allowed
        CHECK (outcome IN (
            'in_progress',
            'succeeded',
            'http_error',
            'timeout',
            'transport_error',
            'interrupted'
        )),
    CONSTRAINT replay_attempts_response_status_valid
        CHECK (
            response_status_code IS NULL
            OR response_status_code BETWEEN 100 AND 599
        ),
    CONSTRAINT replay_attempts_duration_nonnegative
        CHECK (duration_ms IS NULL OR duration_ms >= 0),
    CONSTRAINT replay_attempts_headers_object
        CHECK (jsonb_typeof(response_headers) = 'object'),
    CONSTRAINT replay_attempts_completion_consistent
        CHECK (
            (outcome = 'in_progress' AND completed_at IS NULL)
            OR (outcome <> 'in_progress' AND completed_at IS NOT NULL)
        ),
    CONSTRAINT replay_attempts_http_outcome_consistent
        CHECK (
            (outcome = 'succeeded'
                AND response_status_code IS NOT NULL
                AND response_status_code BETWEEN 200 AND 299)
            OR (outcome = 'http_error'
                AND response_status_code IS NOT NULL
                AND (response_status_code < 200 OR response_status_code >= 300))
            OR outcome IN (
                'in_progress', 'timeout', 'transport_error', 'interrupted'
            )
        )
);

CREATE INDEX replay_attempts_delivery_started_id_idx
    ON replay_attempts (delivery_id, started_at DESC, id DESC);
```

Design notes:

- An attempt is inserted with `outcome = 'in_progress'` before the outbound HTTP request starts. It is then updated once with its terminal result.
- If the dashboard process restarts and finds attempts still marked `in_progress`, it marks them `interrupted` with a completion timestamp and a generic error code. The application runs one dashboard process, so startup reconciliation is unambiguous.
- `succeeded` means the target returned a 2xx response. A non-2xx response (including 3xx when redirects are not followed) is `http_error`, not a transport failure.
- `timeout` and `transport_error` represent failures to complete a valid HTTP exchange. A timeout may still include a response status if response headers had already arrived.
- The response body is stored up to 64 KiB by default. If more bytes are received, the stored prefix is retained and `response_body_truncated` is set to `TRUE`.
- Response headers can contain credentials/cookies and are masked in the UI/API just like request headers.
- The original delivery is immutable; replay result data belongs only in this table.
- `destination_url` stores the developer-selected destination. The application rejects URL user information, query strings, fragments, and origins not explicitly allowlisted.

#### `app_settings`

```sql
CREATE TABLE app_settings (
    singleton_id SMALLINT PRIMARY KEY DEFAULT 1,
    public_base_url TEXT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT app_settings_singleton_only
        CHECK (singleton_id = 1)
);

INSERT INTO app_settings (singleton_id, public_base_url)
VALUES (1, NULL)
ON CONFLICT (singleton_id) DO NOTHING;
```

Design notes:

- The application has one settings row and one setting: `public_base_url`.
- The value is either `NULL` (not configured) or a normalized HTTPS origin such as `https://example.ngrok-free.app`.
- Updating this value changes only the public URLs displayed by the dashboard. It does not change endpoint tokens, receiver routing, or tunnel configuration.
- Tunnel hostnames are copied from the selected tunnel container's logs and entered by the developer. The application does not infer a public hostname from request headers.

### 3.3 Down Migration Order

Foreign keys require reverse dependency order:

```sql
DROP TABLE IF EXISTS replay_attempts;
DROP TABLE IF EXISTS deliveries;
DROP TABLE IF EXISTS endpoints;
DROP TABLE IF EXISTS app_settings;
```

The down migration is destructive. It is intended for disposable development/test databases, not as a rollback substitute for a backup.

### 3.4 Referential Integrity and Deletion Policy

- `deliveries.endpoint_id` references `endpoints.id` with `ON DELETE RESTRICT`.
- `replay_attempts.delivery_id` references `deliveries.id` with `ON DELETE RESTRICT`.
- No delete route is included. Endpoint deactivation preserves data and history.
- There is no automatic retention or purging. Developers can reset all local data only through an explicitly destructive database-volume removal workflow documented in the README. Captured data may contain secrets or personal information.

## 4. Endpoint-Token Design

### 4.1 Token Format and Generation

- Generate 32 cryptographically random bytes using Go's `crypto/rand`.
- Encode the bytes using `base64.RawURLEncoding` for a URL-safe path token.
- Do not derive tokens from endpoint names, timestamps, UUIDs, or sequential values.
- The token is a bearer capability: anyone who knows an active capture URL can submit requests to that endpoint.

### 4.2 Storage and Lookup

The endpoint token is a 32-byte cryptographically random value encoded as a 43-character Base64URL string. The database stores two independent representations:

1. `token_hash`: the 32-byte SHA-256 digest of the exact token string bytes. The public receiver hashes the token segment supplied in the incoming path and performs an indexed lookup. The receiver does not decrypt the token and does not receive the encryption key.
2. `token_nonce`, `token_ciphertext`, and `token_key_version`: the recoverable token encrypted for the private dashboard using AES-256-GCM. The GCM ciphertext includes the 128-bit authentication tag; the 96-bit nonce is stored separately. The encoded token is exactly 43 UTF-8 bytes, so the sealed ciphertext is exactly 59 bytes (43 bytes plus the 16-byte tag). The key version identifies which configured key must decrypt the record.

SHA-256 is appropriate here because the token is generated uniformly from 256 random bits; it is not a human-chosen password. Do not reuse this design for user passwords. Password storage would require a slow password-hashing scheme such as Argon2id.

The receiver's lookup flow is:

1. Parse the token from the single `/hooks/{token}` path segment. Accept only the Base64URL token alphabet and expected length.
2. Calculate `sha256.Sum256([]byte(token))`.
3. Query `endpoints` by the digest and require `deactivated_at IS NULL`.
4. Continue capture without decrypting the token.

The private dashboard decrypts the token only when constructing active endpoint URLs. After decryption, it must recompute the SHA-256 digest and compare it with `token_hash` using a constant-time comparison. A GCM authentication failure or digest mismatch is an integrity error; do not return a URL.

### 4.3 Encryption and Key Management

Cryptographic parameters:

| Parameter              | Value                                                         |
| ---------------------- | ------------------------------------------------------------- |
| Token entropy          | 32 bytes / 256 bits from `crypto/rand`                        |
| URL encoding           | `base64.RawURLEncoding`                                       |
| Lookup digest          | SHA-256, 32 bytes                                             |
| Encryption             | AES-256-GCM                                                   |
| Encryption key         | 32 random bytes                                               |
| GCM nonce              | 12 bytes / 96 bits, freshly generated for each encryption     |
| GCM authentication tag | 16 bytes / 128 bits (included by Go in the sealed ciphertext) |
| Key version            | Currently `1`                                                 |
| AAD                    | `inspectook:endpoint-token:v1`                                |

Implementation requirements:

1. Load a Base64-encoded 32-byte key from `ENDPOINT_TOKEN_ENCRYPTION_KEY_FILE`. In Docker, the dashboard reads `/run/secrets/endpoint_token_encryption_key`; the file is a read-only Compose secret. Trim surrounding whitespace before Base64 decoding and reject any decoded key whose length is not exactly 32 bytes.
2. Construct AES using `aes.NewCipher(key)` and GCM using `cipher.NewGCM(block)`.
3. Allocate a nonce with `aead.NonceSize()` (12 bytes for standard GCM) and fill it using `crypto/rand`. Never intentionally reuse a nonce with the same key. Random nonces have a negligible but non-zero collision probability; this approach is appropriate for very low token-encryption volume. If the number of encryptions per key grows materially, define a strict per-key usage limit and a coordinated key/nonce rotation strategy before scaling.
4. Encrypt the UTF-8 token string with `aead.Seal(nil, nonce, plaintext, []byte("inspectook:endpoint-token:v1"))`. Store the nonce and sealed ciphertext in their dedicated columns.
5. Decrypt with the key selected by `token_key_version` and the same AAD. Currently only supports version `1`; reject unknown versions. GCM authentication errors must fail closed. Verify the resulting token's SHA-256 digest against `token_hash` before using it.
6. The dashboard process is the only application process that receives the encryption-key secret. The public receiver needs only `token_hash`; the migration process needs no encryption key.

One-time local key initialization:

```bash
./scripts/init-secrets.sh
```

The script generates 32 random key bytes, Base64-encodes them, and writes `ENDPOINT_TOKEN_ENCRYPTION_KEY` into the ignored `.env` file. It must preserve unrelated entries, set `.env` permissions to `0600`, avoid printing the key, and refuse to overwrite an existing key. Docker Compose defines an environment-backed secret (`environment: ENDPOINT_TOKEN_ENCRYPTION_KEY`) and grants it only to the `dashboard` service. Use long syntax with `uid: "65532"`, `gid: "65532"`, and `mode: 0o400`; the Go process reads the mounted file at `/run/secrets/endpoint_token_encryption_key` through `ENDPOINT_TOKEN_ENCRYPTION_KEY_FILE`.

Do not define this as a file-backed Compose secret for the non-root distroless dashboard. For file sources, Compose uses a bind mount and does not implement UID/GID/mode remapping; the default file ownership and permissions can prevent the non-root process from reading the key. The environment-backed secret source supports these mount attributes. The secret value is mounted as a file and is not passed as an application environment variable. This deployment choice targets Docker Compose, not Swarm `docker stack deploy`. The `.env` source remains plaintext on the host and must stay mode `0600`; Compose secret mounting does not protect it from host/root/Docker-daemon administrators.

Back up the key separately from the PostgreSQL volume. Anyone with both the database and this key can recover active endpoint tokens. Never log tokens, keys, nonces, ciphertext, or complete tokenized URLs. Currently, the application does not encrypt webhook payloads or delivery headers at the application layer; treat database files and backups as sensitive.

### 4.4 Key-Loss Behavior

If the encryption key is lost, the receiver can still validate a known existing token through `token_hash`, but the dashboard cannot reconstruct that endpoint's capture URL. Recovery procedure is to deactivate the affected endpoint and create a new one after restoring the correct key if available. Key rotation is not included now.

### 4.5 Endpoint Lifecycle

| Operation                 | Behavior                                                                                           |
| ------------------------- | -------------------------------------------------------------------------------------------------- |
| Create                    | Generate token, hash and encrypt it, insert active endpoint, return local/public URLs to dashboard |
| List                      | Return endpoint metadata and active endpoint URLs; never return token storage fields               |
| Capture                   | Hash presented token, find matching active endpoint, persist delivery                              |
| Deactivate                | Set `deactivated_at`; retain endpoint and delivery history                                         |
| Unknown/deactivated token | Return the same generic 404 response to avoid revealing endpoint state                             |
| Rotate token              | Currently not supported; future extension                                                          |

## 5. Capture Request Contract

### 5.1 Public Receiver Route

Health endpoint semantics:

- `/livez` returns `200 OK` with `{"status":"alive"}` when the process can serve HTTP; it does not query PostgreSQL.
- `/readyz` returns `200 OK` with `{"status":"ready"}` only when startup is complete and PostgreSQL responds to a bounded ping. Otherwise it returns `503 Service Unavailable` with `{"status":"not_ready"}`.
- Both health responses are deliberately generic and contain no internal configuration or dependency details.

| Method   | Path             | Purpose                                         |
| -------- | ---------------- | ----------------------------------------------- |
| `POST`   | `/hooks/{token}` | Capture a typical webhook delivery              |
| `PUT`    | `/hooks/{token}` | Capture a webhook delivery using PUT            |
| `PATCH`  | `/hooks/{token}` | Capture a webhook delivery using PATCH          |
| `DELETE` | `/hooks/{token}` | Capture a webhook delivery using DELETE         |
| `GET`    | `/livez`         | Liveness check; process-only, no database query |
| `GET`    | `/readyz`        | Readiness check; returns only a generic status  |

`GET` is intentionally not accepted as a capture method. The receiver supports common webhook mutation methods; a future setting can add additional methods if a real use case requires it.

The public receiver does not expose endpoint creation, endpoint listing, delivery inspection, settings, or replay routes.

### 5.2 Request Behavior

Example:

```http
POST /hooks/7o9j...URL_SAFE_TOKEN...Q HTTP/1.1
Content-Type: application/json
X-Event-Type: payment.succeeded
X-Webhook-Id: evt_01H...

{"event":"payment.succeeded","order_id":"ORDER-001"}
```

Rules:

- Accept arbitrary content types; do not require or parse JSON to capture a request.
- Read at most the configured body limit (default 1 MiB). Use `http.MaxBytesReader` or an equivalent bounded read.
- Reject an unsupported method with `405 Method Not Allowed` and an `Allow` header listing supported methods.
- Reject unknown or deactivated token with `404 Not Found`.
- Reject a body exceeding the limit with `413 Payload Too Large` and do not persist it.
- Preserve exact request body bytes in `BYTEA`.
- Store multi-value end-to-end headers as `JSONB` arrays. Exclude hop-by-hop and transport-managed headers (`Connection`, `Keep-Alive`, `Proxy-Authenticate`, `Proxy-Authorization`, `TE`, `Trailer`, `Transfer-Encoding`, `Upgrade`, `Proxy-Connection`, `Host`, and `Content-Length`).
- Store the raw query string separately. It may contain secrets; mask it in logs and treat it as sensitive stored data.
- Store `request_path` as the redacted route template `/hooks/{token}`, not the actual path with bearer token.
- Calculate SHA-256 from the exact body bytes before persistence.
- Optionally extract a source delivery identifier from common headers such as `X-GitHub-Delivery`, `Webhook-Id`, or `X-Webhook-Id`. This is metadata only; do not deduplicate on it.
- Insert and commit the delivery before returning a successful acknowledgement.

### 5.3 Capture Success Response

Return `202 Accepted` only after the database transaction commits.

```http
HTTP/1.1 202 Accepted
Content-Type: application/json
Cache-Control: no-store

{
  "delivery_id": "b51e95db-c0ab-4bd3-9fb3-4ef246dd920a",
  "status": "captured",
  "received_at": "2026-12-11T13:00:00Z"
}
```

The response confirms durable capture, not downstream processing. Inspectook does not forward the event to the developer's application automatically.

### 5.4 Capture Error Responses

All public receiver errors use `application/problem+json` with a stable, non-sensitive error code.

| Condition                           | HTTP status | Code                     | Notes                                 |
| ----------------------------------- | ----------: | ------------------------ | ------------------------------------- |
| Unknown or inactive token           |         404 | `endpoint_not_found`     | Same response for both cases          |
| Unsupported method                  |         405 | `method_not_allowed`     | Include `Allow` header                |
| Body too large                      |         413 | `request_body_too_large` | Do not persist a delivery             |
| Database unavailable/insert failure |         503 | `storage_unavailable`    | Do not acknowledge successful capture |
| Unexpected internal error           |         500 | `internal_error`         | Do not expose SQL or stack details    |

Example:

```json
{
  "type": "about:blank",
  "title": "Service Unavailable",
  "status": 503,
  "detail": "The delivery could not be stored. Retry later.",
  "code": "storage_unavailable"
}
```

A source may retry after a non-2xx response according to its own retry policy. If it does, each received retry is stored as a separate delivery.

## 6. Private Management API Contract

### 6.1 General Rules

- Base URL: `http://127.0.0.1:8080` from the host.
- All management routes are private and are not exposed through the tunnel.
- API prefix: `/api/v1`.
- Request and response payloads use JSON and `Content-Type: application/json` unless otherwise noted.
- Timestamps use RFC 3339 UTC format.
- Resource IDs are UUID strings.
- Do not enable cross-origin resource sharing (CORS). The dashboard uses same-origin requests.
- For browser-originated state-changing requests, validate the `Origin` header against the local dashboard origin and reject cross-origin requests. The UI must not load external scripts or assets.
- Apply a small JSON request limit (32 KiB is sufficient).
- Return `Cache-Control: no-store` for responses containing endpoint capture URLs or other capability data.
- The application is a trusted single-user local tool, not a multi-user authenticated service. Any process able to access the local management port may operate the tool.

### 6.2 HTML Page Routes

The private server serves these server-rendered pages. Page data is loaded through the private JSON API using small same-origin JavaScript.

| Method | Path                       | Result                                          |
| ------ | -------------------------- | ----------------------------------------------- |
| `GET`  | `/`                        | Redirect to `/deliveries`                       |
| `GET`  | `/endpoints`               | Endpoint list and create/deactivate controls    |
| `GET`  | `/deliveries`              | Paginated delivery inbox                        |
| `GET`  | `/deliveries/{deliveryID}` | Delivery details and replay history             |
| `GET`  | `/settings`                | Public Base URL configuration                   |
| `GET`  | `/livez`                   | Liveness check; process-only, no database query |
| `GET`  | `/readyz`                  | Database-backed readiness check                 |

### 6.3 Endpoint Management

#### List Endpoints

```http
GET /api/v1/endpoints
```

Response `200 OK`:

```json
{
  "items": [
    {
      "id": "b51e95db-c0ab-4bd3-9fb3-4ef246dd920a",
      "name": "Payment Events",
      "status": "active",
      "created_at": "2026-12-11T13:00:00Z",
      "deactivated_at": null,
      "local_capture_url": "http://127.0.0.1:8081/hooks/URL_SAFE_TOKEN",
      "public_capture_url": null
    }
  ]
}
```

- Return active and inactive endpoint metadata.
- For inactive endpoints, return `null` for local and public capture URLs.
- Decrypt active endpoint tokens only in the private dashboard process when constructing URLs.
- Never return `token_hash`, `token_key_version`, `token_nonce`, or `token_ciphertext`.

#### Create Endpoint

```http
POST /api/v1/endpoints
Content-Type: application/json

{
  "name": "Payment Events"
}
```

Response `201 Created`:

```json
{
  "id": "b51e95db-c0ab-4bd3-9fb3-4ef246dd920a",
  "name": "Payment Events",
  "status": "active",
  "created_at": "2026-12-11T13:00:00Z",
  "local_capture_url": "http://127.0.0.1:8081/hooks/URL_SAFE_TOKEN",
  "public_capture_url": null
}
```

Validation:

- Trim leading/trailing whitespace.
- Require 1–80 characters after trimming.
- Reject duplicate names case-insensitively with `409 Conflict`.
- Generate the token server-side; clients cannot choose their own token.
- Return the capture URL only from the private interface and set `Cache-Control: no-store`.

#### Deactivate Endpoint

```http
POST /api/v1/endpoints/{endpointID}/deactivate
```

Response `200 OK`:

```json
{
  "id": "b51e95db-c0ab-4bd3-9fb3-4ef246dd920a",
  "status": "inactive",
  "deactivated_at": "2026-12-11T13:30:00Z"
}
```

Deactivation is idempotent: deactivating an already inactive endpoint returns its current inactive state. Historical deliveries and replay attempts remain available.

### 6.4 Delivery Listing and Inspection

#### List Deliveries

```http
GET /api/v1/deliveries?limit=20&endpoint_id={uuid}&method=POST&cursor={opaque}
```

Query parameters:

| Parameter     | Required | Rules                                                         |
| ------------- | -------- | ------------------------------------------------------------- |
| `limit`       | No       | Default `20`; minimum `1`; maximum `100`                      |
| `endpoint_id` | No       | Valid UUID; filters to one endpoint                           |
| `method`      | No       | One of `POST`, `PUT`, `PATCH`, `DELETE`                       |
| `cursor`      | No       | Opaque keyset-pagination cursor returned by the previous page |

Sort order is newest first by `(received_at DESC, id DESC)`. The cursor contains the last row's timestamp and UUID, encoded as URL-safe Base64. Use keyset pagination rather than `OFFSET` so new incoming deliveries do not cause rows to shift between pages.

Response `200 OK`:

```json
{
  "items": [
    {
      "id": "d4b7e27f-40d4-4b98-902e-bd7ca8cbb2e4",
      "endpoint_id": "b51e95db-c0ab-4bd3-9fb3-4ef246dd920a",
      "endpoint_name": "Payment Events",
      "method": "POST",
      "content_type": "application/json",
      "body_size_bytes": 82,
      "source_delivery_id": "evt_123456",
      "received_at": "2026-12-11T13:02:00Z"
    }
  ],
  "next_cursor": "eyJyZWNlaXZlZF9hdCI6Ii4uLiIsImlkIjoiLi4uIn0"
}
```

The list response does not include request bodies or full headers. This keeps list responses bounded.

#### Get Delivery Detail

```http
GET /api/v1/deliveries/{deliveryID}
```

Response `200 OK`:

```json
{
  "id": "d4b7e27f-40d4-4b98-902e-bd7ca8cbb2e4",
  "endpoint": {
    "id": "b51e95db-c0ab-4bd3-9fb3-4ef246dd920a",
    "name": "Payment Events"
  },
  "received_at": "2026-12-11T13:02:00Z",
  "method": "POST",
  "request_path": "/hooks/{token}",
  "request_query": "source=checkout",
  "content_type": "application/json",
  "source_delivery_id": "evt_123456",
  "request_headers": {
    "Content-Type": ["application/json"],
    "X-Event-Type": ["payment.succeeded"],
    "Authorization": ["[REDACTED]"]
  },
  "request_body": {
    "encoding": "base64",
    "data": "eyJldmVudCI6InBheW1lbnQuc3VjY2VlZGVkIn0="
  },
  "body_size_bytes": 41,
  "body_sha256": "0123456789abcdef..."
}
```

Rules:

- The body is Base64-encoded in the JSON API so binary and non-UTF-8 bodies can be represented without data loss.
- The dashboard may render valid JSON in a formatted viewer; otherwise render bounded text or a Base64/hex indicator. Always HTML-escape displayed payloads. Never inject the body as HTML.
- Mask sensitive header values in API output. The storage layer retains the original values for the explicitly opted-in replay path.
- The body itself is not automatically redacted. The UI must warn that webhook payloads may contain credentials or personal data.
- Return `404 Not Found` for an unknown delivery ID.

### 6.5 Manual Replay

#### Start a Replay Attempt

```http
POST /api/v1/deliveries/{deliveryID}/replay-attempts
Content-Type: application/json

{
  "destination_url": "http://demo-receiver:9000/webhooks/payment",
  "include_sensitive_headers": false
}
```

Validation and behavior:

- `destination_url` must be an absolute URL whose normalized origin exactly matches an entry in `REPLAY_ALLOWED_ORIGINS`.
- Allowed schemes are `http` and `https`, but only for explicitly configured origins.
- Reject URL user information, query strings, fragments, invalid ports, and URLs longer than 2,048 characters.
- A destination path is allowed. The user supplies the target path; the capture route path and query are not automatically forwarded.
- The original HTTP method and raw request body are replayed.
- Preserve allowed end-to-end headers, including `Content-Type`, but strip hop-by-hop and transport-managed headers such as `Host`, `Content-Length`, `Connection`, and `Transfer-Encoding` so Go can construct a valid outbound request.
- Exclude sensitive headers by default. `include_sensitive_headers: true` is an explicit opt-in for local debugging and must trigger a warning in the UI. Examples include `Authorization`, `Cookie`, `X-Api-Key`, `Stripe-Signature`, and `X-Hub-Signature-256`.
- Do not follow redirects. A 3xx response is recorded as `http_error`.
- Use a 5-second default timeout, configurable within a conservative upper bound.
- Store no more than 64 KiB of the target response body per attempt. Set `response_body_truncated` when additional bytes exist.
- Do not use an environment-configured outbound HTTP proxy; replay connects directly to a validated destination.

Response `201 Created` means the replay-attempt resource was created and its result was recorded. It does **not** mean the destination returned a 2xx response.

```json
{
  "id": "c2a8be7a-c111-4b63-825c-168c49cd2f50",
  "delivery_id": "d4b7e27f-40d4-4b98-902e-bd7ca8cbb2e4",
  "destination_url": "http://demo-receiver:9000/webhooks/payment",
  "include_sensitive_headers": false,
  "outcome": "succeeded",
  "response_status_code": 200,
  "response_headers": {
    "Content-Type": ["application/json"],
    "Set-Cookie": ["[REDACTED]"]
  },
  "response_body": {
    "encoding": "base64",
    "data": "eyJzdGF0dXMiOiJvayJ9"
  },
  "response_body_truncated": false,
  "duration_ms": 37,
  "error_code": null,
  "error_message": null,
  "started_at": "2026-12-11T13:05:00Z",
  "completed_at": "2026-12-11T13:05:00.037Z"
}
```

The replay HTTP handler is synchronous: it waits for the bounded outbound request, stores the terminal result, and returns the attempt. There is no queue or background retry worker.

#### Replay Outcomes

| Outcome           | Meaning                                                                                                     |
| ----------------- | ----------------------------------------------------------------------------------------------------------- |
| `succeeded`       | Target returned a 2xx HTTP response and response handling completed                                         |
| `http_error`      | Target returned a non-2xx HTTP response, including 3xx because redirects are not followed                   |
| `timeout`         | The outbound operation exceeded its deadline; a response status may exist if headers arrived before timeout |
| `transport_error` | DNS, connection, TLS, or other transport failure not classified as timeout                                  |
| `interrupted`     | Dashboard process stopped before the attempt could be finalized                                             |
| `in_progress`     | Attempt has been inserted but the outbound operation has not yet been finalized                             |

Transport errors and target HTTP errors are not interchangeable. A target `500` is an HTTP response and must be recorded as `http_error`, not `transport_error`.

#### List Replay Attempts

```http
GET /api/v1/deliveries/{deliveryID}/replay-attempts
```

Response `200 OK`:

```json
{
  "items": [
    {
      "id": "c2a8be7a-c111-4b63-825c-168c49cd2f50",
      "outcome": "succeeded",
      "response_status_code": 200,
      "destination_url": "http://demo-receiver:9000/webhooks/payment",
      "duration_ms": 37,
      "started_at": "2026-12-11T13:05:00Z",
      "completed_at": "2026-12-11T13:05:00.037Z"
    }
  ]
}
```

Attempts are ordered newest first by `(started_at DESC, id DESC)`. A request for an unknown delivery returns `404 Not Found`.

### 6.6 Public Base URL Setting

#### Read Settings

```http
GET /api/v1/settings
```

Response `200 OK`:

```json
{
  "public_base_url": "https://example.ngrok-free.app",
  "local_receiver_base_url": "http://127.0.0.1:8081"
}
```

#### Update the Public Base URL

```http
PUT /api/v1/settings/public-base-url
Content-Type: application/json

{
  "public_base_url": "https://example.ngrok-free.app"
}
```

To clear the setting, send `null`:

```json
{
  "public_base_url": null
}
```

Validation:

- Value must be an absolute HTTPS URL with a hostname.
- Reject username/password, query, fragment, and non-root path components.
- Normalize scheme and hostname casing and remove the trailing slash.
- Reject control characters and invalid ports.
- Do not infer or overwrite the setting from inbound `Host`, `Forwarded`, `X-Forwarded-Host`, or tunnel-specific headers.

Response `200 OK`:

```json
{
  "public_base_url": "https://example.ngrok-free.app",
  "updated_at": "2026-12-11T13:10:00Z"
}
```

If no public base URL is configured, endpoint responses include the local capture URL and `public_capture_url: null`.

### 6.7 Common Error Format and Status Codes

Use a consistent RFC 9457-style JSON problem response with a stable extension field `code`:

```json
{
  "type": "about:blank",
  "title": "Validation failed",
  "status": 422,
  "detail": "The destination origin is not in the configured allowlist.",
  "code": "replay_destination_not_allowed"
}
```

|                      Status | Use                                                                                      |
| --------------------------: | ---------------------------------------------------------------------------------------- |
|           `400 Bad Request` | Malformed JSON, invalid UUID, malformed query/cursor, or invalid request shape           |
|             `404 Not Found` | Unknown endpoint, delivery, or replay resource; unknown public token                     |
|    `405 Method Not Allowed` | Unsupported HTTP method; include `Allow` when applicable                                 |
|              `409 Conflict` | Duplicate endpoint name or a state conflict                                              |
|     `413 Payload Too Large` | Incoming webhook or private JSON request exceeds its configured limit                    |
| `422 Unprocessable Content` | Well-formed input fails a domain/security validation, such as a disallowed replay origin |
| `500 Internal Server Error` | Unexpected internal failure; never return SQL/stack details                              |
|   `503 Service Unavailable` | PostgreSQL or a required dependency is unavailable                                       |

Errors must not echo endpoint tokens, credentials, full sensitive query strings, database errors, stack traces, or untrusted payload contents.

## 7. Replay Destination Policy and SSRF Protection

Replay is an outbound HTTP client controlled through the private dashboard. A public receiver plus unrestricted replay would create an attractive SSRF primitive. The application therefore uses a strict origin allowlist and connection-time address validation.

### 7.1 Allowed Origins Configuration

Use an explicit environment variable read by the dashboard process:

```dotenv
REPLAY_ALLOWED_ORIGINS=http://demo-receiver:9000
```

To opt into a developer application running on the Docker host:

```dotenv
REPLAY_ALLOWED_ORIGINS=http://demo-receiver:9000,http://host.docker.internal:9000
```

On Linux, add the Docker host gateway mapping to the dashboard service:

```yaml
extra_hosts:
  - "host.docker.internal:host-gateway"
```

The dashboard container must call `host.docker.internal`, not `localhost`, to reach a service running on the host. Inside a container, `localhost` refers to that same container.

### 7.2 Validation Algorithm

For every replay request:

1. Parse the destination URL and require `http` or `https`.
2. Reject user information, query, fragment, opaque URL forms, invalid ports, and overlong values.
3. Normalize scheme, hostname (lowercase ASCII), and effective port.
4. Require an exact match with a configured allowed origin. Do not use wildcard, substring, or suffix matching.
5. Resolve all A/AAAA results for the approved hostname.
6. Reject the destination if any usable resolved address is not explicitly permitted by the local-destination policy. At minimum reject loopback, link-local, multicast, unspecified, metadata-service, and public addresses. Only explicitly expected private/local unicast destinations are allowed.
7. Pin the outbound connection to an address that passed validation. Do not perform a second unchecked DNS resolution between validation and connection.
8. Preserve the original hostname for the HTTP `Host` value and TLS certificate/SNI validation while dialing the validated IP.
9. Disable redirects and environment proxy use. Re-apply the same policy to every connection attempt.
10. Apply the request timeout and response-body limit.

This policy follows the core SSRF prevention principle of exact allowlisting plus validation of the address actually used for the connection. See the OWASP SSRF Prevention Cheat Sheet in References.

### 7.3 Restrictions

- Default destination: `http://demo-receiver:9000`, configured through `REPLAY_ALLOWED_ORIGINS` in `.env.example` when the Compose `demo` profile is enabled. Developers must explicitly add any host application origin they want to replay to.
- The developer may explicitly add a host application origin to `REPLAY_ALLOWED_ORIGINS`.
- No arbitrary public hostname or internet destination is accepted.
- No redirect following.
- No user-supplied custom proxy.
- Replay initiation is never registered on the public receiver.
- The tunnel sidecar cannot reach the dashboard, PostgreSQL, or demo receiver directly because it is attached only to the ingress network.

A future release may offer a more user-friendly destination registry in the dashboard. It must preserve the same exact-origin and connection-time validation rules.

## 8. Header and Payload Handling

### 8.1 Header Representation

- Store headers as a JSON object of `string -> array of string`.
- Preserve multiple values for a header.
- Exclude hop-by-hop and transport-managed headers from the replayable map, including fields nominated by the incoming `Connection` header.
- Go's HTTP library canonicalizes header names; exact original wire casing/order is not preserved.
- Do not trust forwarding headers as proof of the original client address or source identity.

### 8.2 Sensitive-Header Masking

Mask these known header names in dashboard/API output, case-insensitively:

- `Authorization`
- `Proxy-Authorization`
- `Cookie`
- `Set-Cookie`
- `X-Api-Key`
- `X-Auth-Token`
- `X-Access-Token`
- `X-Webhook-Secret`
- `X-Webhook-Signature`
- `Webhook-Signature`
- `Stripe-Signature`
- `X-Hub-Signature`
- `X-Hub-Signature-256`

The list should be centralized in one Go package so request and response views behave consistently. It is a practical default list, not a guarantee that every custom secret header is recognized.

### 8.3 Replay Header Policy

Always remove hop-by-hop and transport-managed headers, including:

- `Connection`
- `Keep-Alive`
- `Proxy-Authenticate`
- `Proxy-Authorization`
- `TE`
- `Trailer`
- `Transfer-Encoding`
- `Upgrade`
- `Proxy-Connection`
- `Host`
- `Content-Length`
- Any additional header field named by a token in the incoming `Connection` header.

By default, also omit known sensitive headers. If `include_sensitive_headers` is true, include those sensitive end-to-end headers but still remove hop-by-hop/transport-managed headers. The UI must warn that provider signatures are often bound to an original URL, timestamp, secret, and body; replaying a signature to another URL may not validate.

### 8.4 Body Rendering

- Always persist original request body as bytes.
- JSON body: render a formatted view only after confirming it is valid JSON; retain the stored bytes unchanged.
- Text body: display as escaped text with bounded output.
- Binary/unknown body: show byte length and SHA-256; offer Base64 representation.
- Do not execute HTML, SVG, scripts, or other active content from a payload.
- Response body follows the same safe rendering rules and the 64 KiB storage cap.

## 9. Go Implementation Mapping

This section defines the ownership of data/API behavior without prescribing every Go type prematurely.

| Concern                                                          | Go implementation location                                                      |
| ---------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| Endpoint entity and validation                                   | `internal/endpoint`                                                             |
| Token generation, hashing, AEAD encryption                       | `internal/endpoint` or a focused token helper in that package                   |
| Delivery entity and capture rules                                | `internal/delivery`                                                             |
| Replay entity, header filtering, origin policy, resolver pinning | `internal/replay`                                                               |
| Public base URL validation/settings                              | `internal/settings`                                                             |
| Private JSON API handlers                                        | `internal/transport/http/private`                                               |
| Public receiver handler                                          | `internal/transport/http/public`                                                |
| SQL repositories and row mapping                                 | `internal/platform/postgres`                                                    |
| DTO and JSON request/response contracts                          | Near the relevant transport package; do not expose persistence structs directly |

### 9.1 Repository Boundaries

Use small interfaces that represent application needs, for example:

- `EndpointRepository`: create, list, deactivate, and find active endpoint by token hash.
- `DeliveryRepository`: insert delivery, find by ID, and list with filters/cursor.
- `ReplayAttemptRepository`: create in-progress attempt, complete attempt, list attempts, and reconcile interrupted attempts.
- `SettingsRepository`: get and update Public Base URL.

Do not create a generic repository abstraction for all tables. Use explicit SQL and explicit methods so database behavior remains visible for learning.

### 9.2 Transaction Boundaries

| Operation              | Transaction behavior                                                                                        |
| ---------------------- | ----------------------------------------------------------------------------------------------------------- |
| Create endpoint        | Insert endpoint row once after token generation/hash/encryption                                             |
| Deactivate endpoint    | Single update setting `deactivated_at` only when currently active; return current state if already inactive |
| Capture delivery       | Insert delivery; commit; only then return `202 Accepted`                                                    |
| Start replay           | Insert `in_progress` attempt and commit before outbound HTTP request                                        |
| Finish replay          | Update that attempt with outcome/response fields in one transaction                                         |
| Update Public Base URL | Update singleton settings row in one transaction                                                            |

Never hold a PostgreSQL transaction open while waiting for an outbound replay HTTP request. Persist the `in_progress` row first, close the transaction, perform the network call, then update the attempt.

## 10. Index and Query Strategy

| Query                                | Index                                     |
| ------------------------------------ | ----------------------------------------- |
| Lookup endpoint by token hash        | Unique `endpoints_token_hash_uq`          |
| List endpoints by name               | `endpoints_name_ci_uq`                    |
| Global delivery inbox (newest first) | `deliveries_received_id_idx`              |
| Deliveries for one endpoint          | `deliveries_endpoint_received_id_idx`     |
| Deliveries filtered by method        | `deliveries_method_received_id_idx`       |
| Replay history for a delivery        | `replay_attempts_delivery_started_id_idx` |

Query constraints:

- Use keyset pagination for deliveries; do not use an unbounded query or `OFFSET` pagination for an actively growing inbox.
- Default page size is 20; maximum is 100.
- Always include a deterministic tie-breaker (`id`) in sort order and cursor predicate.
- Delivery list queries select metadata only; load body and full headers only for detail view.
- Avoid a GIN index on headers/body because no header/body search feature is in scope. Add indexes only when a measured query requires them.
- Use parameterized SQL for every value supplied by a request.

## 11. API and Data Acceptance Criteria

The API/Data Design specifies these testable behaviors:

### Endpoint and Token

- Create endpoint with a valid name and receive a tokenized local capture URL.
- Duplicate names are rejected case-insensitively.
- Token is generated from 32 random bytes, stored as a SHA-256 lookup digest plus AES-256-GCM ciphertext, and never logged.
- Each encrypted token row stores key version `1`, a 12-byte nonce, and exactly 59 bytes of GCM ciphertext (43-byte encoded token plus 16-byte authentication tag); decryption verifies both the GCM tag and the lookup digest.
- Only the dashboard receives the encryption-key Docker secret; receiver and migration processes operate without it.
- Wrong-key decryption, modified nonce/ciphertext, unsupported key version, and post-decryption digest mismatch all fail closed and never return a capture URL.
- The one-time secret initializer preserves an existing key and refuses to overwrite it.
- Receiver resolves an active endpoint using the token hash without decrypting the token.
- Endpoint listing can reconstruct active URLs through the private dashboard after restart, provided the encryption key is present.
- Deactivation rejects new requests but preserves existing deliveries.

### Capture and Inspection

- `POST`, `PUT`, `PATCH`, and `DELETE` requests to an active tokenized path are accepted.
- Unknown and deactivated tokens receive the same generic 404 response.
- Unsupported methods return 405 with `Allow`.
- Requests over the configured body limit return 413 and are not stored.
- Raw request body bytes and SHA-256 are persisted correctly.
- Header values with multiple values are preserved as arrays; sensitive values are masked in API/UI output.
- Tokenized request path is not stored or logged in plaintext.
- Database insert failure returns non-2xx; `202` is returned only after commit.
- Two identical incoming requests create two distinct deliveries.

### Listing and Pagination

- Delivery list supports endpoint and method filters.
- Default page size is 20 and maximum is 100.
- Keyset pagination returns no duplicate or skipped rows when new deliveries arrive between page requests.
- List results do not include request bodies.

### Replay

- Replay preserves method and raw body.
- Destination must match an exact configured origin and pass resolved-IP validation.
- `localhost` inside the dashboard container is not treated as the host machine.
- Hop-by-hop headers are removed; sensitive headers are excluded by default.
- Explicit sensitive-header opt-in works and displays a warning.
- Redirects are not followed.
- Timeout and response-size limits are enforced.
- 2xx and non-2xx target responses are classified separately from timeout/transport failures.
- Attempt row is inserted before the outbound call and finalized afterward.
- Restart recovery marks unfinished attempts as interrupted.
- Replaying the same delivery again creates a new attempt and does not modify the delivery.

### Settings and Private/Public Separation

- Public Base URL accepts only normalized HTTPS origins and can be cleared.
- Capture URLs are composed from the configured public origin and endpoint token.
- The application does not trust inbound Host/forwarded headers to set its public origin.
- Public receiver routes expose no endpoint management, delivery inspection, settings, or replay functionality.
- Dashboard and management API remain bound to host loopback and are not tunnel targets.
- Both dashboard and receiver return `200` from `/livez` without querying PostgreSQL; `/readyz` returns `200` only when PostgreSQL is reachable and `503` otherwise.

## 12. Out-of-Scope Data/API Features

The following features are intentionally out-of-scope:

- Authentication, multiple users, organizations, and role-based access control.
- Per-provider signature verification and signature secret management.
- Automatic forwarding, replay scheduling, retry workers, and background queues.
- Arbitrary public replay destinations or proxy support.
- Delivery deletion, retention policies, archival, and automatic database cleanup.
- Search within request bodies or JSONB header indexing.
- Custom endpoint paths or user-defined HTTP methods.
- Endpoint token rotation UI.
- WebSocket/SSE live delivery streaming.
- Public REST management API.

## 13. References

- [PostgreSQL data types](https://www.postgresql.org/docs/current/datatype.html) — UUID, `BYTEA`, and `TIMESTAMPTZ` types.
- [PostgreSQL JSON types](https://www.postgresql.org/docs/current/datatype-json.html) — `JSON` versus `JSONB` behavior and indexing.
- [PostgreSQL constraints](https://www.postgresql.org/docs/current/ddl-constraints.html) — primary keys, unique constraints, checks, and foreign keys.
- [PostgreSQL indexes](https://www.postgresql.org/docs/current/indexes.html) — index design and query performance.
- [Go `database/sql`](https://pkg.go.dev/database/sql) — database handles, queries, rows, and transactions.
- [pgx `stdlib`](https://pkg.go.dev/github.com/jackc/pgx/v5/stdlib) — using pgx through `database/sql`.
- [Go `net/http`](https://pkg.go.dev/net/http) — HTTP request/response handling and body limits.
- [Go `crypto/rand`](https://pkg.go.dev/crypto/rand) — cryptographically secure random token generation.
- [Go `crypto/aes`](https://pkg.go.dev/crypto/aes), [Go `crypto/cipher`](https://pkg.go.dev/crypto/cipher), and [Go `crypto/subtle`](https://pkg.go.dev/crypto/subtle) — AES-GCM authenticated encryption and constant-time digest comparison.
- [NIST FIPS 180-4](https://csrc.nist.gov/pubs/fips/180-4/upd1/final) — SHA-256 standard.
- [NIST SP 800-38D](https://csrc.nist.gov/pubs/sp/800/38/d/final) — GCM mode and IV/nonce requirements.
- [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) — distinction between password hashing and high-entropy random token lookup.
- [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) — problem details for HTTP APIs.
- [OWASP SSRF Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html) — allowlisting, DNS resolution validation, and connection-time enforcement.

---

**Document maintenance:** Keep this document aligned with `product-spec.md` and `architecture.md`. When an API route, field, constraint, or security rule changes, update this document and its tests together. SQL migration files are the source of truth for the schema actually deployed.
