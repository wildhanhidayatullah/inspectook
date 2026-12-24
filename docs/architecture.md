# Architecture & Technical Design

|                     |                                                                                      |
| ------------------- | ------------------------------------------------------------------------------------ |
| Product             | Inspectook — Webhook Inspector & Replay                                              |
| Architectural style | Modular monolith codebase with isolated runtime entrypoints                          |
| API style           | Private JSON management API + public webhook capture endpoint                        |
| Database            | PostgreSQL                                                                           |
| UI                  | Server-rendered HTML with small same-origin JavaScript                               |
| Deployment model    | Local, Self-Hosted, Docker Compose                                                   |
| Document status     | Living design                                                                        |
| Last updated        | 21 December 2026                                                                     |
| Related documents   | [`product-spec.md`](./product-spec.md), [`api-data-design.md`](./api-data-design.md) |

## 1. Purpose and Scope

This document describes the technical architecture used to implement the Product Specification. It defines the application components, runtime topology, data flows, Go package responsibilities, Docker networking, PostgreSQL integration, tunnel-provider integration, and operational behavior.

The design deliberately keeps the product small:

- One Go codebase and one PostgreSQL database.
- Server-rendered HTML; no separate frontend build system.
- No message broker, cache, microservice-to-microservice API, or cloud deployment.
- Webhooks are captured and persisted; they are not automatically forwarded.
- Replay is manually initiated from the private dashboard.
- External ingress is optional and uses a separate tunnel sidecar.

The product is a local development tool, not a production webhook gateway with an uptime or throughput SLA.

## 2. Architectural Principles

1. **Understandable Go first.** Prefer the standard library (`net/http`, `context`, `database/sql`, `html/template`, `log/slog`, `testing`) and introduce dependencies only when they solve a clear problem.
2. **One codebase, clear boundaries.** Organize by business capability and infrastructure responsibility. Avoid microservices and generic abstraction layers.
3. **Public and private surfaces are separate.** The public receiver only accepts webhook deliveries. Endpoint administration, settings, the dashboard, and replay controls stay on the private interface.
4. **Persist before acknowledging.** Return a successful capture acknowledgement only after the database transaction commits.
5. **Preserve the original delivery.** Replay attempts are new records; they never mutate the captured request.
6. **Provider-agnostic application.** The Go application knows only its HTTP receiver address. ngrok and Cloudflare are optional network-forwarding containers, not application dependencies.
7. **Local by default.** No tunnel, public domain, VPS, or cloud account is required for local operation. A tunnel profile is enabled only when external webhook delivery is needed.
8. **Bound resource use.** Apply explicit limits to request bodies, replay timeouts, response bodies, server headers, and database connections.
9. **Secure by default for a local development tool.** Keep administration private, treat endpoint URLs as bearer capabilities, constrain replay destinations, and do not log secrets or payload contents.

## 3. System Context

### 3.1 External Actors and Systems

| Actor / system        | Responsibility                                                     | Interaction                                                             |
| --------------------- | ------------------------------------------------------------------ | ----------------------------------------------------------------------- |
| Developer             | Operates the tool and inspects deliveries                          | Browser to private dashboard; local commands to Docker Compose          |
| Webhook source        | Produces events (for example GitHub or a payment test environment) | Sends HTTP request to the public capture URL                            |
| Tunnel provider       | Carries public HTTP traffic to the local receiver                  | Optional ngrok or Cloudflare sidecar forwards to the receiver container |
| Developer application | Application being tested                                           | Receives a manually replayed request                                    |
| Local simulator       | Generates test requests without an external provider               | `curl` or another local HTTP client                                     |

### 3.2 System Context Diagram

```mermaid
flowchart TD
    DEV[Developer] -->|Browser| DASH[Private Dashboard and Management API]
    SRC[External Webhook Source] -->|HTTPS| TUN[Tunnel Provider]
    CURL[Local Simulator] -->|HTTP| RX[Public Webhook Receiver]
    TUN -->|HTTP over Docker network| RX
    RX -->|Persist delivery| DB[(PostgreSQL)]
    DASH -->|Read and manage| DB
    DASH -->|Manual replay| TARGET[Developer Application / Demo Receiver]
    DASH -->|Read replay result| DB
```

The tunnel forwards a request to the receiver; it does not call the developer application. The developer explicitly starts a replay from the dashboard after inspecting a stored delivery.

## 4. Runtime Architecture

### 4.1 Runtime Components

The same Go source tree is built into the application image. Docker Compose runs the relevant entrypoints as separate containers:

| Compose service | Role                                                        | Network access          | Host exposure                         |
| --------------- | ----------------------------------------------------------- | ----------------------- | ------------------------------------- |
| `db`            | PostgreSQL database                                         | `backend`               | None; port 5432 is not published      |
| `migrate`       | One-shot database migration command                         | `backend`               | None; exits after migrations complete |
| `dashboard`     | Private UI and management/replay API                        | `backend` and `replay`  | `127.0.0.1:8080`                      |
| `receiver`      | Public webhook capture HTTP server                          | `backend` and `ingress` | `127.0.0.1:8081` for local testing    |
| `demo-receiver` | Optional sample application that receives replayed requests | `replay` only           | None by default                       |
| `ngrok`         | Optional ngrok tunnel agent                                 | `ingress` only          | No host port                          |
| `cloudflare`    | Optional Cloudflare Quick Tunnel agent                      | `ingress` only          | No host port                          |

`dashboard` and `receiver` use the same Go application image and shared internal packages, but start different server entrypoints. This is a runtime separation for network exposure, not a microservices architecture: they share one codebase, one database, and direct application-layer packages. The `migrate` service also uses the same image and runs once before the long-running application services.

### 4.2 Container and Network Topology

```mermaid
flowchart TB
    Internet((Internet)) --> NG[ngrok profile]
    Internet --> CF[cloudflare profile]

    subgraph INGRESS[Docker network: ingress]
        NG -->|http://receiver:8081| RX[receiver container]
        CF -->|http://receiver:8081| RX
    end

    subgraph BACKEND[Docker network: backend]
        DB[(PostgreSQL :5432)]
        MIG[migrate job]
        DASH[dashboard :8080]
        RX
        MIG --> DB
        DASH --> DB
        RX --> DB
    end

    subgraph REPLAY[Docker network: replay]
        DASH -->|manual replay| DEMO[demo-receiver :9000]
    end

    Browser[Host browser] -->|127.0.0.1:8080| DASH
    Local[Host curl / local tool] -->|127.0.0.1:8081| RX
```

The three networks have distinct purposes:

- `backend` connects `db`, `migrate`, `dashboard`, and `receiver`. It carries database traffic and is not joined by tunnel sidecars.
- `ingress` connects `receiver` to the tunnel sidecars. The tunnel sidecars are **not** attached to `backend` or `replay`, so they cannot directly connect to the dashboard, database, or demo receiver.
- `replay` connects the private `dashboard` to the optional `demo-receiver`. The demo receiver does not need database access and is not attached to `backend` or `ingress`.
- `receiver` is the only application service that joins both `backend` and `ingress`; it exposes only webhook capture and generic health routes.

This network split is an intentional security boundary. Do not attach tunnel services to `backend` or `replay`, do not attach `demo-receiver` to `backend`, and do not change tunnel upstream from `http://receiver:8081` to the dashboard or database.

### 4.3 Host Ports and Container Addresses

| Purpose                      | Host address            | Container address                       |
| ---------------------------- | ----------------------- | --------------------------------------- |
| Dashboard and management API | `http://127.0.0.1:8080` | `http://dashboard:8080` on `backend`    |
| Local webhook capture        | `http://127.0.0.1:8081` | `http://receiver:8081`                  |
| PostgreSQL                   | Not published           | `db:5432` on `backend`                  |
| Demo replay destination      | Not published           | `http://demo-receiver:9000` on `replay` |

Host port mappings must bind explicitly to `127.0.0.1`, not `0.0.0.0`. The PostgreSQL port must not be published. Container-to-container communication uses Compose service DNS names and container ports, not host-published ports or dynamically assigned container IP addresses.

### 4.4 Compose Profiles and Operator Workflow

The default Compose configuration starts only the required local application stack and database. The optional `demo` profile starts the sample replay target; it joins only the `replay` network and does not receive database credentials. Before the first startup, create the endpoint-token encryption secret once:

```bash
./scripts/init-secrets.sh
```

The script adds `ENDPOINT_TOKEN_ENCRYPTION_KEY` (Base64 encoding of 32 random bytes) to the ignored `.env` file, preserving other entries, setting restrictive file permissions, and refusing to replace an existing key. Compose reads that variable as a secret source and mounts it read-only into the dashboard container only. Back it up securely; do not regenerate it for an existing data volume.

Tunnel services are opt-in profiles:

```bash
# Local-only mode
docker compose up --build -d

# ngrok mode (NGROK_AUTHTOKEN is stored in an ignored local .env file)
docker compose --profile ngrok up --build -d
docker compose logs -f ngrok

# Cloudflare Quick Tunnel mode (no Cloudflare account or custom domain)
docker compose --profile cloudflare up --build -d
docker compose logs -f cloudflare
```

Only one tunnel provider is expected in the normal workflow. Enabling both profiles is not required. The public hostname is read from the selected tunnel container's logs, then the developer enters its HTTPS origin in the dashboard's Public Base URL setting. The application composes the public origin with each active endpoint's capture path. The hostname is configuration metadata; it does not alter the receiver's routing or trust arbitrary `Host`/forwarded headers.

Tunnel commands and image tags are pinned in `compose.yaml`; do not use floating `latest` tags.

| Component           | Baseline                                    | Reason                                                                                                                               |
| ------------------- | ------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| Go build image      | `golang:1.27.5-bookworm`                    | Current Go 1.27 patch release at the document date                                                                                   |
| PostgreSQL          | `postgres:18.7`                             | Supported, maintained PostgreSQL 18 branch; PostgreSQL 19 was recently released, so the project deliberately uses the mature 18 line |
| PostgreSQL driver   | `github.com/jackc/pgx/v5` v5.13.0           | Used through the `database/sql` stdlib adapter; review security patches when updating the baseline                                   |
| ngrok agent         | `ngrok/ngrok:3.39.13-debian`                | Versioned official image tag                                                                                                         |
| cloudflared         | `cloudflare/cloudflared:2026.12.0`          | Versioned official image tag                                                                                                         |
| Application runtime | `gcr.io/distroless/static-debian13:nonroot` | Minimal non-root runtime for a statically linked Go binary                                                                           |

Patch image tags are reviewed and updated deliberately when security fixes are released. Image digests can be pinned as an additional reproducibility measure.

Compose startup order:

1. `db` starts and becomes healthy using `pg_isready`.
2. `migrate` waits for healthy `db`, applies pending SQL migrations, then exits successfully.
3. `dashboard` and `receiver` wait for `migrate` to complete successfully, then start their respective HTTP servers.
4. An enabled tunnel sidecar waits for `receiver` to become healthy, then forwards public traffic to `receiver:8081`.

`depends_on` without a health condition is not sufficient to prove that PostgreSQL is ready to accept SQL connections. The application must also handle a database connection failure after startup; startup ordering alone is not runtime resilience.

## 5. Go Application Architecture

### 5.1 Architectural Style

Use a **modular monolith** organized around product capabilities. The dashboard and receiver are separate runtime entrypoints, but they call shared Go services and repositories. There are no internal HTTP calls between the two Go processes; both access the same application services through the shared codebase and PostgreSQL.

Use constructor-based dependency injection in `cmd` entrypoints. Define interfaces at meaningful boundaries (for example, a service's repository dependency or replay HTTP transport), not for every concrete type. Avoid a service locator, reflection-based dependency injection, or an elaborate generic repository framework.

### 5.2 Main Application Components

| Component               | Responsibility                                                                                                                            |
| ----------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| Configuration           | Parse and validate environment variables; provide typed application settings                                                              |
| Endpoint                | Create, list, deactivate, and look up capture endpoints; generate and protect endpoint tokens                                             |
| Delivery capture        | Validate incoming method and endpoint token; enforce request limits; capture metadata and raw body; persist delivery                      |
| Delivery inspection     | Paginate and filter stored deliveries; prepare safe values for HTML rendering                                                             |
| Replay                  | Validate destination; construct outbound request; apply header policy, timeout, redirect, and response-size rules; persist attempt result |
| Public HTTP transport   | Expose only tokenized webhook capture routes and minimal receiver health/readiness routes                                                 |
| Private HTTP transport  | Expose dashboard pages, endpoint management, delivery inspection, replay actions, public URL setting, and private health/readiness routes |
| PostgreSQL repositories | Execute explicit parameterized SQL using `database/sql`                                                                                   |
| Migration runner        | Apply versioned SQL migrations before application services start                                                                          |
| Web presentation        | Render HTML templates and local static assets; no frontend framework                                                                      |
| Logging                 | Structured operational logs using `log/slog`; never log tokens, credentials, raw payloads, or sensitive header values                     |

### 5.3 Go Source Layout

```text
inspectook/
├── cmd/
│   ├── dashboard/              # Private HTTP server entrypoint
│   ├── receiver/               # Public webhook receiver entrypoint
│   ├── migrate/                # One-shot migration entrypoint
│   └── demo-receiver/          # Optional replay target fixture
│
├── internal/
│   ├── config/                 # Environment configuration and validation
│   ├── endpoint/               # Endpoint model, service, repository contract
│   ├── delivery/               # Capture and inspection logic
│   ├── replay/                 # Replay service, destination policy, HTTP client
│   ├── settings/               # Public Base URL and local app settings
│   ├── transport/
│   │   └── http/
│   │       ├── private/        # Dashboard and management handlers/middleware
│   │       └── public/         # Public capture handler/middleware
│   ├── platform/
│   │   ├── postgres/           # database/sql setup and SQL repositories
│   │   └── logging/            # slog setup and redaction helpers
│   └── web/                    # Embedded HTML templates and static assets
│
├── migrations/                 # Versioned SQL up/down files and embed package
├── tests/                      # Integration and end-to-end test helpers
├── scripts/                    # One-time local secret initialization and developer helpers
├── Dockerfile
├── compose.yaml
├── .dockerignore
├── .env.example
├── Makefile
├── go.mod
└── README.md
```

The public and private HTTP handlers remain separate. Keep business rules in services, not in `main.go` or HTTP handlers.

### 5.4 HTTP Server Separation

The two servers have different route sets and different exposure policies:

| Server          | Listener | Route responsibility                                                                                          | Exposure                                                                                             |
| --------------- | -------- | ------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| Private server  | `:8080`  | Dashboard, endpoint management, delivery listing/detail, replay, Public Base URL setting, `/livez`, `/readyz` | Published to host loopback only; on `backend` network only                                           |
| Public receiver | `:8081`  | Tokenized webhook capture endpoint and minimal health/readiness endpoint                                      | Published to host loopback for local testing; additionally reachable by tunnel sidecars on `ingress` |

The public receiver must not register dashboard, endpoint creation/deactivation, settings, or replay routes. The private server must not be configured as the origin for a tunnel. The exact HTTP paths and JSON/form contracts are defined in `api-data-design.md`.

Health route contract for both servers:

- `GET /livez` returns `200 OK` when the HTTP process is alive and able to serve requests. It must not query PostgreSQL or other dependencies.
- `GET /readyz` returns `200 OK` only after startup is complete and PostgreSQL responds to a bounded `PingContext`; otherwise it returns `503 Service Unavailable`. The response is generic and does not reveal dependency details.
- The same paths are registered separately on each server. The public receiver exposes no management routes. Its health responses remain intentionally minimal even though the tunnel can make the receiver reachable from the internet.
- Docker container health status should use `/readyz`. Because the final runtime image is distroless and has no shell or curl, include a small compiled HTTP probe executable in the image rather than assuming `curl` or `wget` exists.

Server protections:

- Configure `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, and `MaxHeaderBytes` explicitly.
- Apply a request-body limit of 1 MiB to public capture routes before reading the complete body; private JSON API requests are limited to 32 KiB.
- Reject unsupported methods with `405 Method Not Allowed` and oversized bodies with `413 Payload Too Large`.
- Use request contexts for database operations and outbound requests.
- Use separate muxes for private and public handlers; do not mount one router under the other.
- Provide health and readiness checks that do not expose database credentials or configuration.

### 5.5 Startup and Graceful Shutdown

**Migration process**

1. Load database configuration.
2. Connect to PostgreSQL and verify readiness.
3. Run embedded, versioned SQL migrations using `golang-migrate` and its `io/fs` source support.
4. Exit with code `0` on success and non-zero on failure.

The Compose `migrate` service is a one-shot job. The dashboard and receiver start only after it completes successfully. This avoids two long-running application containers racing to apply schema changes. The application runs a single migration job per `docker compose up`; multi-instance deployment is out of scope.

**Dashboard and receiver processes**

1. Load and validate environment configuration.
2. Open the PostgreSQL connection pool through `database/sql` with the pgx v5 `stdlib` driver.
3. Set bounded pool limits and verify the database with `PingContext`.
4. Construct repositories, services, handlers, templates, and HTTP servers.
5. Start the relevant server and expose health/readiness endpoints.
6. On `SIGINT` or `SIGTERM`, stop accepting new requests with `http.Server.Shutdown`, wait for in-flight requests within a bounded shutdown context, and close the database pool.

Do not use `log.Fatal` from worker goroutines or request handlers. Propagate errors to the process entrypoint so shutdown remains controlled.

## 6. Data Flow and Request Lifecycle

### 6.1 Capture Flow

```mermaid
sequenceDiagram
    participant Source as Webhook source / curl
    participant Tunnel as Optional tunnel
    participant Receiver as Public receiver
    participant DB as PostgreSQL
    participant User as Developer

    Source->>Tunnel: HTTPS POST /hooks/{token}
    Tunnel->>Receiver: HTTP request to receiver:8081
    Receiver->>Receiver: Validate method, token, headers, body size
    Receiver->>DB: Insert delivery (raw body + metadata)
    DB-->>Receiver: Commit successful
    Receiver-->>Tunnel: 202 Accepted
    Tunnel-->>Source: 202 Accepted
    User->>DB: List / inspect deliveries via dashboard service
    DB-->>User: Stored delivery data
```

Capture rules:

1. Resolve the endpoint token and confirm the endpoint is active.
2. Enforce method policy and the 1 MiB request-body limit before persistence.
3. Preserve the original request body as bytes (`BYTEA` in PostgreSQL). Preserve parsed HTTP headers as a multi-value representation; Go's `http.Header` representation does not preserve original header wire order or casing.
4. Record method, request path and query, content type, received timestamp in UTC, and selected request metadata. Do not log the body or secrets.
5. Insert the delivery and commit before returning `202 Accepted`.
6. If persistence fails, return a non-2xx response (for example `503 Service Unavailable`) so a webhook provider can apply its own retry policy.
7. Treat each request as a separate delivery. Store source delivery identifiers such as `X-GitHub-Delivery` as metadata when present, but do not deduplicate automatically.

The application does not verify provider-specific webhook signatures. The capture endpoint's unpredictable token is a capability URL, not proof that a request genuinely came from the claimed provider. Signature verification is a future extension.

### 6.2 Inspection Flow

1. The developer opens the private dashboard on `127.0.0.1:8080`.
2. The dashboard requests a bounded, paginated delivery list from PostgreSQL.
3. The developer opens a delivery detail page.
4. The UI displays the method, path/query, timestamp, content type, parsed headers, and body.
5. Known sensitive header values are masked. Raw body display is bounded and rendered as text; never inject payload content as HTML.

### 6.3 Manual Replay Flow

```mermaid
sequenceDiagram
    participant User as Developer
    participant Dashboard as Private dashboard
    participant Service as Replay service
    participant DB as PostgreSQL
    participant Target as Approved local app

    User->>Dashboard: Submit delivery ID + destination
    Dashboard->>Service: Start manual replay
    Service->>DB: Load original delivery
    Service->>Service: Validate destination and replay headers
    Service->>Target: Send same method + original body
    Target-->>Service: HTTP response or timeout
    Service->>DB: Insert a new replay_attempt
    DB-->>Service: Commit
    Service-->>Dashboard: Replay result
    Dashboard-->>User: Display outcome and duration
```

Replay rules:

- Replay is synchronous and manually initiated; no queue, scheduler, automatic retry, or forwarding worker is included.
- Use the captured HTTP method and byte-identical request body.
- Copy allowed end-to-end headers, while removing hop-by-hop and transport-managed headers (`Connection`, headers nominated by `Connection`, `Host`, `Content-Length`, `Transfer-Encoding`, and other hop-by-hop fields).
- Exclude known secret-bearing headers by default (`Authorization`, `Cookie`, API-key headers, and provider signature headers). An explicit, warned option may include them for local testing.
- Set a 5-second outbound timeout by default. Do not follow redirects; record the 3xx response as returned.
- Read at most 64 KiB of response body and mark the stored response as truncated if it exceeds the limit.
- Record every attempt independently, including timeout and transport-error outcomes. Do not overwrite the captured delivery or earlier attempts.

### 6.4 Replay Destination Policy and SSRF Defense

A public webhook receiver makes the local application an internet-reachable entrypoint while a tunnel is active. The dashboard's replay function also performs outbound HTTP requests based on a user-supplied destination. This creates an SSRF risk if arbitrary URLs are accepted.

Policy:

- Accept only `http` or `https` destinations that match an explicit local destination allowlist.
- Ship the demo destination (`demo-receiver:9000`) as the default permitted target.
- Support a developer's host application only through an explicit opt-in configuration such as `host.docker.internal` mapped to the Docker host gateway, with allowed ports configured deliberately. Do not assume `localhost` inside the dashboard container means the developer host; it means the dashboard container itself.
- Reject userinfo, unsupported schemes, arbitrary public hostnames, IP literals outside allowed ranges, link-local/multicast/unspecified/metadata destinations, and destinations outside the configured host/port policy.
- Resolve and validate the destination before connecting; the HTTP transport must connect to the validated address rather than resolving an unchecked hostname again.
- Disable redirects so a permitted destination cannot redirect the replay client to a disallowed destination.
- Never expose replay initiation on the public receiver.

The exact allowlist configuration and validation algorithm are specified in `api-data-design.md` §7 and tested explicitly. Do not weaken the default policy merely to make arbitrary replay destinations convenient.

## 7. PostgreSQL and Persistence Architecture

### 7.1 Database Choice

Use PostgreSQL 18 (baseline patch 18.7 at the date of this document). This is a supported major version with a mature maintenance line. The application uses relational tables for endpoint metadata, delivery metadata, replay attempts, and application settings. Raw request and response payloads are stored as byte-oriented values; structured metadata can use `JSONB` where appropriate.

The logical entities are:

- **Endpoint:** named capture endpoint, token lookup/encryption material, active/deactivated state, creation metadata.
- **Delivery:** one received HTTP request, including method, path/query, headers, raw body, content type, received time, and optional source delivery identifier.
- **ReplayAttempt:** one manually initiated attempt against a destination, with outcome, response metadata, duration, and bounded response body.
- **AppSetting:** local Public Base URL and small application-level settings.

Exact columns, types, foreign keys, indexes, and constraints belong in `api-data-design.md`.

### 7.2 Go Database Access

- Use `database/sql` as the application-facing API.
- Use `github.com/jackc/pgx/v5/stdlib` as the PostgreSQL driver.
- Write parameterized SQL explicitly; do not use an ORM.
- Always pass request or operation contexts to `QueryContext`, `QueryRowContext`, and `ExecContext`.
- Close `Rows` and check `Rows.Err()`; check `RowsAffected()` where it affects behavior.
- Configure bounded pool settings (initial guidance: max 10 open, max 5 idle connections, finite connection lifetime); tune only if measurements show a need.
- Do not share a transaction across independent HTTP requests.

### 7.3 Migrations

Use versioned SQL migration files and `golang-migrate` with an embedded `io/fs` source. Keep schema changes reviewable as SQL, and keep migration files in source control. The one-shot Compose migration service applies migrations before the dashboard and receiver start. Rollback migrations should be present where practical, but a down migration must not be treated as a substitute for a backup.

### 7.4 Persistence and Backup

- Mount PostgreSQL's data directory on a named Docker volume.
- Ordinary `docker compose down` retains the named volume; `docker compose down -v` removes it and must be documented as destructive.
- Never store database files in the container writable layer.
- Provide a simple `pg_dump` backup and `pg_restore`/`psql` restore procedure in the README.
- Captured webhook data may contain secrets or personal information. Treat the entire local database and backups as sensitive. Current behavior does not encrypt payloads at rest.

## 8. Tunnel-Provider Integration

### 8.1 Provider-Agnostic Boundary

The Go application does not call Cloudflare or ngrok APIs and does not parse provider configuration. It only listens on the public receiver port. A provider-specific tunnel agent runs as a separate Compose service and forwards requests to the same origin:

```text
http://receiver:8081
```

This is the stable integration contract. A future tunnel provider can be added as another Compose profile without changing Go business logic, provided it can forward HTTP traffic to the receiver over the Docker network.

### 8.2 First-Class Profiles

| Profile      | Image baseline                     | Command/origin                                      | Credentials                               | Public hostname behavior                           |
| ------------ | ---------------------------------- | --------------------------------------------------- | ----------------------------------------- | -------------------------------------------------- |
| `ngrok`      | `ngrok/ngrok:3.39.13-debian`       | `http receiver:8081`                                | `NGROK_AUTHTOKEN` in local ignored `.env` | Uses the account-assigned free development domain  |
| `cloudflare` | `cloudflare/cloudflared:2026.12.0` | `tunnel --no-autoupdate --url http://receiver:8081` | None for Quick Tunnel                     | Generates a temporary `trycloudflare.com` hostname |

The tunnel container joins only the `ingress` network. It must not mount application source, the database volume, or `.env` as a file. Pass only the ngrok token required by the ngrok profile; Cloudflare Quick Tunnel does not need a credential.

### 8.3 Public Base URL Setting

The developer manually copies the HTTPS origin from tunnel logs and enters it in the private dashboard. The application stores the normalized origin and renders:

```text
Public Base URL: https://example.ngrok-free.app
Capture URL:     https://example.ngrok-free.app/hooks/{endpoint-token}
Local URL:       http://127.0.0.1:8081/hooks/{endpoint-token}
```

Validation rules:

- Require an absolute `https` URL for public base URLs.
- Reject username/password, query, fragment, and non-root path components.
- Normalize trailing slash and host casing.
- Do not derive this value from the incoming `Host`, `Forwarded`, or `X-Forwarded-Host` headers.
- If not configured, show only the local capture URL.
- Updating the value changes displayed links only; it does not rotate endpoint tokens or restart services.

The public base URL is not used as an authentication or authorization control.

### 8.4 Tunnel Limitations and Failure Behavior

- ngrok Free requires the developer to create an account and provide an authtoken. Its free plan has monthly request and data-transfer quotas and browser interstitial behavior; webhook clients such as GitHub use machine-to-machine requests, but users must still verify provider compatibility and their account limits.
- Cloudflare Quick Tunnel requires no account or custom domain but uses a temporary hostname. When restarted, the developer may need to update the Public Base URL setting.
- A tunnel does not keep the local tool available when the machine sleeps, shuts down, loses network access, or stops the tunnel process.
- Local capture and replay remain available without any tunnel.
- The README must advise using test payloads only and treating a public capture URL as a secret capability URL.

## 9. Configuration and Secrets

Configuration is environment-based, with variable names and validation behavior defined in `.env.example` and startup validation. The configuration groups are:

| Group               | Examples                                                                                                                                                                 | Handling                                                                                                                          |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------- |
| Database            | database host, port, name, user, password / `DATABASE_URL`                                                                                                               | Loaded by app and migration process; not logged                                                                                   |
| Application         | log level, server ports, body/response limits                                                                                                                            | Safe defaults; validate at startup                                                                                                |
| Endpoint protection | Compose secret `endpoint_token_encryption_key`, sourced from `.env` variable `ENDPOINT_TOKEN_ENCRYPTION_KEY` and mounted at `/run/secrets/endpoint_token_encryption_key` | Base64-encoded 32-byte AES key; mounted read-only with dashboard UID/GID; never passed to the Go process environment or committed |
| Replay policy       | allowed hostnames, allowed ports, host-gateway opt-in                                                                                                                    | Conservative default; never allow arbitrary public destinations                                                                   |
| Public URL          | public base URL                                                                                                                                                          | Stored/updated through the private dashboard; HTTPS only                                                                          |
| ngrok               | `NGROK_AUTHTOKEN`                                                                                                                                                        | Only passed to the ngrok profile; stored in ignored local `.env`                                                                  |

Commit `.env.example` with placeholders only. Add `.env`, database dumps, local logs, and generated data files to `.gitignore`. Do not pass Cloudflare or ngrok credentials into the Go application container.

Endpoint-token cryptography and key handling:

- Generate a 256-bit token from 32 bytes returned by `crypto/rand`, then encode it with `base64.RawURLEncoding` for use as a path segment.
- Store `SHA-256(token-string)` as a 32-byte lookup digest. The receiver hashes the presented path token and performs the lookup; it does not need the encryption key.
- The dashboard stores token ciphertext using AES-256-GCM so it can reconstruct active capture URLs after restart. Use the Go standard library (`crypto/aes`, `crypto/cipher`, `crypto/rand`).
- Use a 32-byte AES key, a fresh cryptographically random 96-bit nonce per encryption, and GCM's 128-bit authentication tag. Store the nonce separately. Never intentionally reuse a nonce with the same key. Random 96-bit nonces are suitable for low token-creation volume; reassess the per-key encryption volume and rotation policy before materially scaling.
- Include a fixed purpose/version string as GCM additional authenticated data (AAD). After decryption, verify that the SHA-256 digest of the recovered token matches the stored lookup digest. Fail closed if authentication or digest verification fails.
- Store `token_key_version = 1`. The schema is version-aware, but automated key rotation and multi-key migration are out of scope. Changing or losing the key without retaining the old key makes existing ciphertext unrecoverable.
- Generate the local key once using `scripts/init-secrets.sh`. The script stores its Base64 value in the ignored `.env` file with mode `0600`, preserving unrelated entries and refusing to overwrite an existing key. Define the top-level Compose secret with `environment: ENDPOINT_TOKEN_ENCRYPTION_KEY`, then grant it only to `dashboard` using long syntax with `target: endpoint_token_encryption_key`, `uid: "65532"`, `gid: "65532"`, and `mode: 0o400`. This environment-sourced secret is mounted at `/run/secrets/endpoint_token_encryption_key`; it is not injected into the Go process environment. The receiver and migration containers must not receive it. The dashboard reads the mounted file, trims surrounding whitespace, Base64-decodes it, and rejects any decoded value that is not exactly 32 bytes. The `.env` file remains plaintext on the host and must be protected with mode `0600`; Compose secret mounting does not protect it from the host user, root, or Docker daemon administrators. Do not use a file-backed Compose secret for this non-root runtime: Docker Compose implements file secrets with a bind mount and ignores UID/GID/mode remapping for that source type. Environment-backed secrets are a Docker Compose feature; Swarm `docker stack deploy` is outside this project's deployment target.
- Back up the key separately from PostgreSQL. Never log the token, key, nonce, ciphertext, or full tokenized URL.

## 10. Observability, Reliability, and Testing

### 10.1 Logging

Use `log/slog` with structured fields such as service name, operation, endpoint ID, delivery ID, replay attempt ID, status code, and duration. Do not log raw request/response bodies, endpoint tokens, database passwords, authorization headers, cookies, API keys, signature values, or full destination URLs if they may contain credentials/query secrets.

Each runtime entrypoint should log startup configuration without secret values, readiness transitions, request outcome, and shutdown. Avoid logging every header at info level.

### 10.2 Health and Readiness

The dashboard and receiver expose the same minimal health contract on their own listeners:

| Route         | Meaning                                                                        | Dependency checks                   | Expected response                                                          |
| ------------- | ------------------------------------------------------------------------------ | ----------------------------------- | -------------------------------------------------------------------------- |
| `GET /livez`  | Liveness: the process can serve HTTP                                           | None; must not depend on PostgreSQL | `200 OK` with `{"status":"alive"}`                                         |
| `GET /readyz` | Readiness: the service has completed startup and can perform its required work | Bounded PostgreSQL `PingContext`    | `200 OK` with `{"status":"ready"}`, or `503` with `{"status":"not_ready"}` |

Do not make liveness fail solely because PostgreSQL is unavailable. Otherwise a temporary database outage can cause needless container restarts and amplify the incident. Readiness is dependency-aware and is the correct endpoint for Docker Compose service health and tunnel startup dependency.

The public receiver's `/livez` and `/readyz` responses must remain generic: no database host, credentials, schema version, stack trace, or detailed internal diagnostics. The private dashboard may expose the same generic status contract; detailed diagnostics belong in local logs.

The final runtime image is distroless and has no shell, curl, or wget. Compose healthchecks must therefore invoke a small compiled Go probe executable included in the image. Do not write a healthcheck that silently assumes common shell utilities are present.

- PostgreSQL container healthcheck: use `pg_isready` with the configured database/user.
- Dashboard readiness: verify startup is complete and PostgreSQL is reachable.
- Receiver readiness: verify startup is complete and PostgreSQL is reachable.
- Tunnel sidecars: container process state/logs are useful diagnostics, but an end-to-end external request is the definitive proof that public ingress works.

### 10.3 Test Layers

| Test type               | What to verify                                                                                        | Tools                                                          |
| ----------------------- | ----------------------------------------------------------------------------------------------------- | -------------------------------------------------------------- |
| Unit                    | Token generation/validation, header policy, destination policy, URL validation, request-size behavior | `testing`                                                      |
| HTTP handler            | Public capture statuses, private handler behavior, method/body validation                             | `net/http/httptest`                                            |
| Repository integration  | SQL persistence, pagination, constraints, migrations                                                  | Test PostgreSQL container / Compose test profile               |
| Application integration | Capture -> inspect -> replay -> persist attempt                                                       | Go integration tests against PostgreSQL and demo receiver      |
| Concurrency             | Simultaneous deliveries do not lose committed records or create races                                 | goroutines, `testing`, `go test -race`                         |
| External smoke test     | Actual webhook from outside the local network reaches the receiver through ngrok and Cloudflare       | Manual verification; do not require provider credentials in CI |
| Deployment test         | Clean checkout can start local, ngrok, and Cloudflare modes using documented steps                    | Docker Compose and README checklist                            |

Tests must cover database unavailable during capture, unknown/deactivated endpoint, oversized body, unsupported method, repeated delivery, replay timeout, replay redirect, disallowed destination, truncated response, and tunnel stopped while local mode remains healthy.

## 11. Docker Image and Compose Implementation Guidance

### 11.1 Application Dockerfile

Use a multi-stage build:

1. Builder stage based on the pinned Go image. Download modules before copying the full source to improve build caching.
2. Run formatting/static checks and compile the dashboard, receiver, and migration entrypoints (or one executable with explicit subcommands).
3. Copy only built binaries and required embedded assets into a minimal non-root runtime image.
4. Run the application as a non-root user; do not ship the Go compiler or source tree in the runtime image.
5. Use `.dockerignore` to exclude `.git`, `.env`, local database dumps, generated data, and irrelevant local files.

### 11.2 Compose Implementation Constraints

- Required services: `db`, `migrate`, `dashboard`, and `receiver`.
- Optional service: `demo-receiver` under a `demo` profile if it is not always useful.
- Optional tunnel profiles: `ngrok` and `cloudflare`.
- Networks: `backend`, `ingress`, and `replay` as described in Section 4.2.
- Volume: named PostgreSQL data volume.
- Secret: `endpoint_token_encryption_key` sourced from the `.env` variable `ENDPOINT_TOKEN_ENCRYPTION_KEY`; use the long service syntax to set the mounted file owner/mode and grant it only to `dashboard`.
- Health dependencies: `db` healthy before migrations; migrations completed successfully before dashboard/receiver; receiver healthy before tunnel sidecars.
- Do not publish PostgreSQL or tunnel agent ports.
- Bind host-published dashboard and receiver ports to `127.0.0.1`.
- Do not use `network_mode: host` for the application or tunnel containers.
- Do not use privileged containers or mount the Docker socket.
- Use restart policies that are suitable for a local service, while keeping the one-shot migration job from restarting indefinitely.

## 12. Key Architecture Decisions

| Decision                    | Chosen approach                                                                | Rationale                                                                                                             |
| --------------------------- | ------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------- |
| Application shape           | One Go codebase, modular monolith                                              | Keeps business logic cohesive and understandable                                                                      |
| Runtime separation          | Dashboard and receiver as separate entrypoints/containers using the same image | Allows a tunnel network that cannot reach the dashboard or database                                                   |
| HTTP framework              | Standard `net/http`                                                            | Teaches HTTP fundamentals and avoids unnecessary framework behavior                                                   |
| Database                    | PostgreSQL 18                                                                  | Client-server relational database, concurrent workload support, and production-relevant SQL practice                  |
| Database API                | `database/sql` + pgx v5 stdlib driver                                          | Uses Go's standard SQL abstraction with a PostgreSQL-native driver                                                    |
| SQL mapping                 | Explicit SQL, no ORM                                                           | Makes queries, constraints, and transactions visible for learning                                                     |
| Migrations                  | Versioned SQL with `golang-migrate`, embedded source, one-shot Compose job     | Reproducible schema changes before application startup                                                                |
| Frontend                    | `html/template` and small static assets                                        | Keeps the project focused on Go/backend fundamentals                                                                  |
| Public ingress              | Optional tunnel sidecars                                                       | Supports external webhook sources without a VPS, domain, or provider-specific app code                                |
| First-class tunnel profiles | ngrok Free and Cloudflare Quick Tunnel                                         | Provides a stable assigned dev domain option and a no-account quick option                                            |
| Capture acknowledgment      | Persist then `202 Accepted`                                                    | Avoids claiming successful capture before durable storage                                                             |
| Endpoint-token protection   | SHA-256 lookup digest + AES-256-GCM recoverable ciphertext                     | Supports lookup without encryption-key access in receiver while allowing private dashboard to reconstruct active URLs |
| Replay                      | Manual synchronous HTTP request with strict allowlist                          | Keeps behavior understandable and reduces background-processing scope                                                 |

## 13. API and Data Design Traceability

The following contracts are specified in `api-data-design.md`:

- Exact entity fields, SQL types, indexes, foreign keys, uniqueness rules, and migration names.
- Exact private and public HTTP routes, methods, request/response payloads, validation rules, and error format.
- Endpoint token storage fields and deactivation behavior.
- The complete sensitive-header list and replay opt-in semantics.
- Destination allowlist representation, host-gateway opt-in, DNS/IP validation, and permitted ports.
- Public Base URL setting persistence and how endpoint URLs are rendered.
- Delivery pagination/filter parameters and data retention/deletion behavior.

## 14. Extension Points

The architecture keeps a small set of stable seams so the project can grow without changing its core shape:

- **Tunnel providers:** The integration contract is `http://receiver:8081` (Section 8.1). Adding a provider means adding a Compose profile that forwards to that address and setting the Public Base URL in the dashboard; no Go business logic changes.
- **Capture methods and headers:** Method policy, header filtering, and body limits live in `internal/delivery` and `internal/transport/http/public`. Additional methods or header rules stay within those components and the corresponding constraints in `api-data-design.md`.
- **Database schema:** Schema evolution uses sequential versioned migrations (Section 7.3). New migrations extend the initial schema rather than rewriting applied files.
- **Token key versioning:** `token_key_version`, `token_nonce`, and `token_ciphertext` are version-aware while `token_hash` remains the receiver's lookup key (Section 9). Key rotation and token rotation can be introduced without changing the capture route or receiver lookup flow.
- **Replay destinations:** Adding a destination means configuring an exact origin in `REPLAY_ALLOWED_ORIGINS` under the same resolved-IP validation and connection pinning (Section 6.4); a future dashboard destination registry must preserve those rules.
- **Private/public boundary:** New management, settings, or replay features belong only on the private server. The public receiver stays limited to capture and generic health routes (Section 5.4).

## 15. References

- [Go release history](https://go.dev/doc/devel/release) — Go 1.27.5 release information.
- [Go `net/http`](https://pkg.go.dev/net/http) — HTTP server, handler, client, and graceful shutdown APIs.
- [Go `crypto/aes`](https://pkg.go.dev/crypto/aes), [Go `crypto/cipher`](https://pkg.go.dev/crypto/cipher), and [NIST SP 800-38D](https://csrc.nist.gov/pubs/sp/800/38/d/final) — AES-GCM authenticated encryption and nonce requirements.
- [NIST FIPS 180-4](https://csrc.nist.gov/pubs/fips/180-4/upd1/final) — SHA-256 hash standard.
- [pgx `stdlib`](https://pkg.go.dev/github.com/jackc/pgx/v5/stdlib) — PostgreSQL driver compatibility with `database/sql`.
- [pgx changelog](https://github.com/jackc/pgx/blob/master/CHANGELOG.md) — release and security-fix history for the selected v5.13.0 baseline.
- [golang-migrate](https://github.com/golang-migrate/migrate) — versioned migrations, PostgreSQL driver, and `io/fs` migration source.
- [PostgreSQL versioning policy](https://www.postgresql.org/support/versioning/) — supported major versions and current minor releases.
- [PostgreSQL concurrency control](https://www.postgresql.org/docs/18/mvcc.html) — MVCC and transaction concurrency.
- [PostgreSQL `pg_dump`](https://www.postgresql.org/docs/18/app-pgdump.html) — logical backup and restore workflow.
- [Docker Compose networking](https://docs.docker.com/compose/how-tos/networking/) — service-name discovery and container networking.
- [Docker Compose startup order](https://docs.docker.com/compose/how-tos/startup-order/) — healthchecks and `service_healthy` / `service_completed_successfully` dependencies.
- [Docker Compose profiles](https://docs.docker.com/compose/how-tos/profiles/) — optional tunnel services.
- [Docker Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/) and [Compose secret specification](https://docs.docker.com/reference/compose-file/services/#secrets) — service-scoped secret mounts and environment-backed secret permissions.
- [Docker volumes](https://docs.docker.com/engine/storage/volumes/) — persistent database storage.
- [Docker multi-stage builds](https://docs.docker.com/build/building/multi-stage/) — separate build and runtime images.
- [ngrok Docker image](https://ngrok.com/download/docker) and [ngrok Free Plan limits](https://ngrok.com/docs/pricing-limits/free-plan-limits).
- [Cloudflare Quick Tunnels](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/) and [cloudflared releases](https://github.com/cloudflare/cloudflared/releases).
- [OWASP SSRF Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html).

---

**Document maintenance:** Keep this document aligned with `product-spec.md`. Exact API routes and relational schema belong in `api-data-design.md`. Update the version baseline deliberately when dependency or container image patches are adopted.
