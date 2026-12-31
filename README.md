# Inspectook — Webhook Inspector & Replay

A self-hosted developer tool for capturing, inspecting, and manually replaying HTTP webhook deliveries.

## Table of contents

- [Overview](#overview)
- [Features](#features)
- [Out-of-Scope](#out-of-scope)
- [How it works](#how-it-works)
- [Architecture](#architecture)
- [Technology stack](#technology-stack)
- [Requirements](#requirements)
- [Quick start](#quick-start)
- [Receive webhooks from the internet](#receive-webhooks-from-the-internet)
- [Capture and inspect a delivery](#capture-and-inspect-a-delivery)
- [Replay a delivery](#replay-a-delivery)
- [Health checks](#health-checks)
- [Testing and development](#testing-and-development)
- [Backup and restore](#backup-and-restore)
- [Security notes](#security-notes)
- [Limitations](#limitations)
- [Project documentation](#project-documentation)

## Overview

When developing an application that consumes webhooks, it is often difficult to inspect the exact HTTP request sent by an external service or reproduce the same event while debugging.

Inspectook provides a local inbox for webhook deliveries:

1. Create a capture endpoint in the dashboard.
2. Point a webhook source or local HTTP client to that endpoint.
3. Inspect the received method, headers, query string, and original request body.
4. Choose a local application destination and manually replay the captured request.
5. Review the response and the history of replay attempts.

The application is designed for one trusted local developer. It runs on the developer's machine using Docker Compose and PostgreSQL. An optional tunnel can expose only the webhook receiver to external webhook providers. No VPS, hosted database, custom domain, or paid API is required by the application.

## Features

- Create, list, and deactivate named capture endpoints.
- Generate unpredictable, tokenized capture URLs.
- Capture `POST`, `PUT`, `PATCH`, and `DELETE` requests.
- Preserve the original request body as bytes for replay.
- Persist deliveries and replay attempts in PostgreSQL.
- Inspect delivery details, headers, body, timestamp, and source delivery identifier.
- Mask known sensitive headers in dashboard/API responses.
- Filter and paginate delivery history.
- Manually replay a delivery to an explicitly permitted local destination.
- Record HTTP status, outcome, duration, and a bounded response body for every replay attempt.
- Run the dashboard, receiver, and PostgreSQL in separate Docker Compose services.
- Receive external webhooks through optional ngrok or Cloudflare Quick Tunnel profiles.
- Keep the dashboard and management API private while exposing only the receiver through a tunnel.

## Out-of-Scope

- Automatic forwarding of captured webhooks to the developer's application.
- Background queues, scheduled retries, or automatic replay.
- Multi-user accounts, teams, and role-based access control.
- Provider-specific webhook signature verification.
- Arbitrary public replay destinations or use as a general-purpose HTTP proxy.
- Production hosting, uptime guarantees, and high-availability deployment.

## How it works

Inspectook is a capture destination, not an inline proxy. The external source sends a request to Inspectook. Inspectook stores it and acknowledges the delivery. The developer then decides whether and where to replay it.

```text
External webhook source
        |
        | HTTPS through an optional tunnel
        v
Public webhook receiver (:8081)
        |
        | Persist original request
        v
     PostgreSQL
        ^
        | Inspect delivery / record replay attempt
        |
Private dashboard (:8080)
        |
        | Manual replay to an approved local destination
        v
Developer application or demo receiver
```

The tunnel does not forward events to the developer's application. It forwards internet traffic to the public receiver only.

## Architecture

The project uses a modular-monolith Go codebase with separate runtime entrypoints:

| Service                | Responsibility                                              | Default exposure                                         |
| ---------------------- | ----------------------------------------------------------- | -------------------------------------------------------- |
| `dashboard`            | Private HTML dashboard, management API, and replay controls | `127.0.0.1:8080`                                         |
| `receiver`             | Public webhook capture routes and minimal health routes     | `127.0.0.1:8081`; tunnel-accessible when enabled         |
| `db`                   | PostgreSQL persistence                                      | Internal Docker network only; port 5432 is not published |
| `migrate`              | One-shot database migration job                             | Internal Docker network only                             |
| `demo-receiver`        | Optional sample target for replay demonstrations            | Replay Docker network only                               |
| `ngrok` / `cloudflare` | Optional tunnel agents                                      | Tunnel/ingress network only                              |

The dashboard and receiver use the same Go application image and share application packages and database schema. They are separate processes to keep the public HTTP surface isolated from endpoint management and replay operations.

### Docker networks

- `backend`: connects the dashboard, receiver, migration job, and PostgreSQL.
- `ingress`: connects the receiver to optional tunnel agents. Tunnel agents are not attached to `backend` or `replay`.
- `replay`: connects the private dashboard to the optional demo receiver. The demo receiver does not need database access.

PostgreSQL is not published to the host. Host-published application ports bind to loopback, not `0.0.0.0`.

## Technology stack

| Area              | Technology                                             |
| ----------------- | ------------------------------------------------------ |
| Language          | Go                                                     |
| HTTP              | Go `net/http`                                          |
| HTML              | `html/template` and small same-origin JavaScript       |
| SQL API           | `database/sql`                                         |
| PostgreSQL driver | pgx `stdlib` adapter                                   |
| Database          | PostgreSQL                                             |
| Migrations        | Versioned SQL migrations using `golang-migrate`        |
| Logging           | `log/slog`                                             |
| Testing           | Go `testing`, `httptest`, PostgreSQL integration tests |
| Containerization  | Docker Engine and Docker Compose                       |
| External ingress  | ngrok Free or Cloudflare Quick Tunnel                  |

The application uses explicit SQL rather than an ORM so query behavior, constraints, and transactions remain visible and learnable.

## Requirements

For the intended Docker-based workflow:

- Linux, macOS, or Windows with a supported Docker environment.
- Docker Engine (or Docker Desktop where applicable).
- Docker Compose v2 plugin.
- Git.
- `curl` for local smoke tests.
- Bash and OpenSSL for the local secret-initialization helper.

A local Go toolchain is only needed when running Go tests or development commands directly on the host. The Docker build uses the Go version pinned in the project Dockerfile.

## Quick start

First-run workflow:

### 1. Clone the repository

```bash
git clone <repository-url>
cd inspectook
```

### 2. Create the local environment file

```bash
cp .env.example .env
chmod 600 .env
```

Do not commit `.env`. It contains local credentials and the endpoint-token encryption key.

### 3. Initialize the endpoint-token encryption key

```bash
./scripts/init-secrets.sh
```

The helper generates 32 random bytes, Base64-encodes them, and stores the value in `.env` as `ENDPOINT_TOKEN_ENCRYPTION_KEY`. It must preserve existing environment entries, avoid printing the key, set restrictive permissions, and refuse to overwrite an existing key.

Docker Compose mounts this value as a read-only secret file for the `dashboard` service only. The Go process reads the file through `ENDPOINT_TOKEN_ENCRYPTION_KEY_FILE`. The public receiver and migration job do not receive this key.

**Back up this key securely and separately from the database.** Do not regenerate it for an existing data volume. Losing the key prevents the dashboard from reconstructing existing capture URLs.

### 4. Start the local stack

```bash
docker compose up --build -d
```

Check service status and logs:

```bash
docker compose ps
docker compose logs -f dashboard receiver db
```

Open the dashboard:

```text
http://127.0.0.1:8080
```

The local webhook receiver is available at:

```text
http://127.0.0.1:8081
```

The database is reachable by application services at `db:5432` inside the Compose `backend` network. It is not published to the host by default.

### 5. Optional: start the demo receiver

The demo receiver is a small sample application used to demonstrate replay. It is not required for capture or inspection.

```bash
docker compose --profile demo up --build -d
```

Its replay origin is:

```text
http://demo-receiver:9000
```

This origin is the default allowed demonstration destination when the demo profile is enabled; it is configured through `REPLAY_ALLOWED_ORIGINS` in `.env.example`.

## Receive webhooks from the internet

External services cannot reach a process bound only to your machine's `localhost`. Start one optional tunnel profile to forward public HTTPS requests to the receiver at `http://receiver:8081` inside the Docker network.

Only one tunnel provider is expected to be active in the normal workflow. The Go application does not call provider APIs or contain provider-specific tunnel logic.

### Option A: ngrok Free (stable assigned development domain)

1. Create an ngrok account and obtain an authentication token.
2. Add the token to the ignored `.env` file:

   ```dotenv
   NGROK_AUTHTOKEN=your_ngrok_auth_token
   ```

3. Start the profile:

   ```bash
   docker compose --profile ngrok up --build -d
   ```

4. Read the public forwarding URL from the tunnel logs:

   ```bash
   docker compose logs -f ngrok
   ```

5. Copy the HTTPS origin (for example, `https://your-name.ngrok-free.app`) into **Settings -> Public Base URL** in the local dashboard.

The ngrok development domain is assigned to the account and can be reused across tunnel restarts, subject to ngrok's free-plan quotas and policies.

Stop the tunnel without stopping the core application:

```bash
docker compose stop ngrok
```

### Option B: Cloudflare Quick Tunnel (no account or custom domain)

Start the profile:

```bash
docker compose --profile cloudflare up --build -d
```

Read the temporary `trycloudflare.com` URL from the tunnel logs:

```bash
docker compose logs -f cloudflare
```

Copy its HTTPS origin into **Settings -> Public Base URL** in the dashboard.

A Quick Tunnel hostname is temporary and may change whenever the tunnel is restarted. Update the Public Base URL setting when that happens.

Stop the tunnel:

```bash
docker compose stop cloudflare
```

### Configure an external webhook provider

After starting a tunnel and setting the Public Base URL:

1. Open **Endpoints** in the dashboard and create a named endpoint.
2. Copy its **Public Capture URL**.
3. Paste that URL into the webhook destination configuration of your external provider (for example, a GitHub repository webhook configured for test events).
4. Send a test event from the provider.
5. Open **Deliveries** in the dashboard and inspect the captured request.

If no Public Base URL is configured, the dashboard displays only the local capture URL.

### Tunnel limitations

- The computer must remain powered on and connected to the internet.
- The receiver and selected tunnel process must remain running.
- Free tunnel plans have quotas and may change their terms or limits.
- Cloudflare Quick Tunnel uses a temporary hostname; ngrok Free uses an account-assigned development domain.
- Tunnel availability is not a production uptime guarantee.

## Capture and inspect a delivery

Create an endpoint in the dashboard and copy its local capture URL. The endpoint URL contains a secret token; treat it like a credential.

Send a local test request:

```bash
curl -i -X POST \
  'http://127.0.0.1:8081/hooks/<endpoint-token>' \
  -H 'Content-Type: application/json' \
  -H 'X-Event-Type: payment.succeeded' \
  -d '{"event":"payment.succeeded","order_id":"ORDER-001","amount":250000}'
```

A successful capture returns `202 Accepted` only after the delivery has been committed to PostgreSQL. The response includes a delivery ID and received timestamp.

Inspectook accepts `POST`, `PUT`, `PATCH`, and `DELETE` on capture endpoints. `GET` is reserved for health/readiness routes. Request bodies are limited to 1 MiB by default; oversized requests receive `413 Payload Too Large` and are not stored.

In the dashboard, open **Deliveries** to inspect the method, request path, query string, timestamp, content type, headers, and body. The original request body is stored as bytes so binary or non-JSON payloads can be retained without normalizing them.

## Replay a delivery

Replay is always manual. It does not automatically forward the incoming webhook to the developer's application.

1. Open a delivery in the dashboard.
2. Enter a destination URL whose origin is explicitly allowlisted.
3. Review the sensitive-header option. Sensitive headers are excluded by default.
4. Start the replay.
5. Inspect the response status, outcome, duration, bounded response body, and replay history.

The default demonstration destination is:

```text
http://demo-receiver:9000
```

The dashboard container can reach that address over the dedicated `replay` Docker network when the demo profile is enabled.

### Replay to an application running on the host

The dashboard runs inside a container, so `localhost` inside that container refers to the dashboard container, not to the developer's host machine.

To replay to a host application, explicitly configure a permitted host-gateway origin and the corresponding `host.docker.internal:host-gateway` mapping for the dashboard service. The host application must listen on an interface reachable from the Docker host gateway; a service bound only to host loopback may not be reachable from the container. Restrict the allowed port, use local test data, and apply host firewall rules carefully. Do not solve connectivity by exposing an application indiscriminately to the network.

### Replay security behavior

- Only exact origins listed in `REPLAY_ALLOWED_ORIGINS` are accepted.
- Destination host resolution is validated, and the HTTP connection is pinned to an approved address to prevent DNS-rebinding/SSRF bypasses.
- Redirects are not followed.
- Environment-configured outbound proxies are not used for replay.
- Request timeout defaults to 5 seconds.
- Stored replay response bodies are limited to 64 KiB.
- Sensitive headers are omitted by default. Explicitly including them is intended only for controlled local testing.

Provider signatures may not validate after replay if the signature is bound to the original URL, timestamp, or request context, even when the original body is preserved.

## Health checks

Both the private dashboard and public receiver expose:

| Endpoint      | Meaning                                                                     | Database dependency |
| ------------- | --------------------------------------------------------------------------- | ------------------- |
| `GET /livez`  | Process is alive and able to serve HTTP                                     | No                  |
| `GET /readyz` | Service has completed startup and can access required PostgreSQL dependency | Yes                 |

Example checks:

```bash
curl -i http://127.0.0.1:8080/livez
curl -i http://127.0.0.1:8080/readyz
curl -i http://127.0.0.1:8081/livez
curl -i http://127.0.0.1:8081/readyz
```

Health responses are intentionally generic and must not disclose credentials, database details, or internal configuration. Docker healthchecks use `/readyz` through a small compiled probe because the minimal non-root runtime image does not include `curl` or a shell.

## Testing and development

With a compatible Go toolchain installed locally:

```bash
gofmt -w .
go test ./...
go test -race ./...
go vet ./...
```

The integration tests require PostgreSQL. They will use the project’s Docker Compose test setup or a dedicated test database; never run destructive tests against a database containing personal webhook data.

Run the migration integration test against a disposable PostgreSQL container with:

```bash
make test-migrations
```

Validate Compose configuration before starting services:

```bash
docker compose config
```

Useful operational commands:

```bash
docker compose ps
docker compose logs -f dashboard receiver db
docker compose restart dashboard receiver
```

Do not run `docker compose down -v` unless you intentionally want to delete the PostgreSQL volume and all captured data.

## Backup and restore

Captured webhook payloads and headers can contain secrets or personal information. Treat backups as sensitive files.

Create a PostgreSQL custom-format backup:

```bash
docker compose exec -T db sh -c \
  'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' \
  > inspectook-backup.dump
```

Restore into the intended database (this command can replace existing objects; use only after confirming the target):

```bash
cat inspectook-backup.dump | \
  docker compose exec -T db sh -c \
  'pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" --clean --if-exists'
```

Back up the endpoint-token encryption key separately. Database backups alone cannot reconstruct capture URLs without the matching key. Protect both backup artifacts and the local `.env` file with restrictive filesystem permissions. Do not commit them to Git.

To stop the stack while retaining persistent database data:

```bash
docker compose down
```

To intentionally remove the database volume and all stored deliveries:

```bash
docker compose down -v
```

The second command is destructive and cannot be undone without a valid backup.

## Security notes

Inspectook is a local development tool, not a hardened public webhook gateway. Use test payloads only.

- The dashboard and management API are private and should remain bound to `127.0.0.1` on the host.
- A tunnel must target only `receiver:8081`. Never point it at the dashboard, management API, PostgreSQL, or demo receiver.
- Anyone who obtains an active capture URL can submit requests to that endpoint. Treat endpoint tokens as secrets.
- The application does not perform provider-specific signature verification. A tokenized URL is not proof that a request genuinely originated from the claimed provider.
- Sensitive headers are masked in the UI/API, but webhook bodies and the database may still contain secrets or personal information.
- The application does not encrypt stored webhook payloads at the application layer. Secure the database volume and backups.
- The endpoint-token encryption key protects recoverable endpoint tokens. It does not encrypt captured webhook data.
- Do not expose PostgreSQL or the management interface to the public internet.
- Replay destinations are restricted to explicit local origins to reduce SSRF risk. Do not disable or weaken these restrictions for convenience.
- Do not use production credentials, real payment details, or customer data in a public development tunnel.

## Limitations

- Single-user local installation; no authentication or team access.
- No automatic forwarding or scheduled retry.
- No provider-specific signature verification.
- No automatic delivery deduplication; each received request is stored separately.
- No automatic retention or purge policy. Developers are responsible for protecting and managing stored payloads.
- Public ingress depends on the local machine, internet connection, tunnel provider, and free-plan quotas.
- A replayed provider signature may be invalid at the destination because the original signature context may not match the replay URL or timestamp.
- No production availability, throughput, or durability SLA beyond the local PostgreSQL persistence behavior.

## Project documentation

The `docs/` directory contains the technical source of truth:

- [Product Specification](docs/product-spec.md) — goals, requirements, scope, and acceptance criteria.
- [Architecture & Technical Design](docs/architecture.md) — Go application structure, Docker topology, service boundaries, networking, and operational design.
- [API & Data Design](docs/api-data-design.md) — domain model, PostgreSQL schema, HTTP contracts, token protection, and replay security policy.

For architecture or behavior changes, update the relevant design document alongside the implementation. Database migrations remain the source of truth for the deployed schema.
