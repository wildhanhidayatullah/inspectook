# Product Specification

|                     |                                                               |
| ------------------- | ------------------------------------------------------------- |
| Product             | Inspectook — Webhook Inspector & Replay                       |
| Architectural style | Modular monolith codebase with isolated runtime entrypoints   |
| API style           | Private JSON management API + public webhook capture endpoint |
| Database            | PostgreSQL                                                    |
| UI                  | Server-rendered HTML with small same-origin JavaScript        |
| Deployment model    | Local, Self-Hosted, Docker Compose                            |
| Document status     | Living design                                                 |
| Last updated        | 21 December 2026                                              |

## 1. Product Overview

Inspectook — Webhook Inspector & Replay is a local developer tool for **capturing, persisting, inspecting, and manually replaying HTTP webhook deliveries**.

A developer creates a capture endpoint in Inspectook and configures a webhook source, or a local simulator such as `curl`, to send requests to it. Inspectook stores each request so the developer can inspect its method, headers, query string, and original body. The developer can then select a captured delivery and manually send it to an application endpoint under development. Inspectook records the result of every replay attempt.

Inspectook is designed for a single-user and self-hosted developer tool. The private dashboard and public webhook receiver run as separate Docker Compose services built from the same Go codebase/image; PostgreSQL runs in its own container. The application can run in local-only mode or receive real webhook deliveries from the public internet through an optional tunnel sidecar. Inspectook must not require a VPS, hosted database, custom public domain, paid API, or production server. Public tunnel providers have their own free-plan quotas and availability limitations; Inspectook itself must remain usable without a tunnel.

### Core Workflow

```text
External webhook source / local simulator
                    |
                    | Local HTTP or HTTPS through an optional tunnel
                    v
          Public Webhook Receiver
                    |
                    | Persist captured delivery
                    v
                PostgreSQL
                    |
                    | Developer inspects and selects a delivery
                    v
            Manual Replay Engine
                    |
                    | Send to an approved local destination
                    v
    Developer's application / demo receiver
                    |
                    | HTTP response
                    v
            Webhook Inspector
                    |
                    | Persist replay result
                    v
                PostgreSQL
```

**Product boundary:** Inspectook is not an inline proxy and does not automatically forward incoming webhooks to the developer's application. The source sends to Inspectook; the developer chooses when and where to replay the stored delivery.

## 2. Problem and Target User

### Problem

When developing an application that receives webhooks, developers need to understand and reproduce incoming HTTP requests. They may not be able to inspect the source system's delivery easily, and reproducing a bug may require triggering the original event again. Manually rebuilding the same request is slow and error-prone.

Inspectook provides a repeatable workflow: **Capture once, inspect when needed, and replay the same stored request multiple times**.

### Primary User

A software developer working locally on an application that receives webhook events from another application or service.

### Product Goals

1. Receive webhook-style HTTP requests through developer-created endpoints.
2. Persist requests so they remain available after application/container restarts.
3. Make request details easy to inspect through a minimal browser dashboard.
4. Let developers manually replay captured requests to approved local destinations.
5. Record each replay result without changing the original delivery.
6. Provide a reproducible local environment using Docker Compose and PostgreSQL.
7. Accept webhook deliveries from external internet sources through optional tunnel providers.
8. Provide ready-to-run, provider-agnostic tunnel options through Docker Compose without adding provider-specific logic to the Go application.

## 3. Primary User Workflows

### 3.1 Capture and Inspect

1. The developer starts the core stack with Docker Compose.
2. The developer optionally starts one tunnel profile (ngrok, Cloudflare Quick Tunnel, or another provider).
3. The developer creates a named capture endpoint in the dashboard.
4. Inspectook provides a local capture URL, for example `http://127.0.0.1:8081/hooks/<token>`. If a public base URL is configured, it also displays the corresponding public capture URL.
5. The developer configures an external webhook source with the public capture URL, or sends a local test request to the local URL.
6. Inspectook validates and stores the request in PostgreSQL, then returns `202 Accepted`.
7. The developer opens the delivery in the private dashboard and inspects its details.

### 3.2 Replay

1. The developer opens a captured delivery.
2. The developer enters a permitted destination URL, such as the demo receiver's Compose service address.
3. The developer reviews the sensitive-header handling option.
4. The developer initiates replay.
5. Inspectook sends the captured method and original body, applying the replay header rules.
6. Inspectook records the destination's response or a transport failure as a new replay attempt.
7. The developer reviews the result and may manually initiate another attempt.

### 3.3 Real External Webhook Providers

A third-party provider on the public internet cannot directly reach a service bound only to the developer's `localhost`. Inspectook therefore includes optional tunnel sidecars that expose **only the public webhook receiver** through a tunnel provider. The dashboard and management API remain private and are never the tunnel target.

Inspectook provides two ready-to-run Docker Compose tunnel profiles:

- **ngrok Free:** Requires the user's ngrok account token and uses the account-assigned development domain. The URL remains associated with the account, subject to ngrok free-plan limits.
- **Cloudflare Quick Tunnel:** Requires no Cloudflare account or custom domain, but produces a temporary hostname that changes when the tunnel is restarted.

The Go application must not contain provider-specific tunnel logic. A tunnel provider is an optional network ingress component that forwards HTTP traffic to the receiver over the Docker network. Other HTTP tunnel providers can be used by configuring them to target the same receiver address; only ngrok and Cloudflare Quick Tunnel receive first-class Compose profiles at this time.

The developer obtains the public origin from the tunnel output and enters it in Inspectook local settings as the **Public Base URL**. The dashboard then displays public capture URLs alongside local capture URLs. Changing the tunnel provider or public hostname must not require a Go code change.

Tunnels are for development and demonstration, not guaranteed production availability. When the developer's machine, internet connection, or tunnel process is unavailable, external providers cannot reach the local receiver.

## 4. Scope

| Capability               | Behavior                                                                                                                                                                                                                                                   |
| ------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Endpoint management      | Create, list, and deactivate named endpoints. Generate a unique, hard-to-guess capture URL. Deactivation stops new deliveries but retains history.                                                                                                         |
| Request capture          | Accept common webhook methods (`POST`, `PUT`, `PATCH`, `DELETE`). Capture method, path/query, parsed headers, content type, raw body, and received timestamp.                                                                                              |
| Persistence              | Commit each delivery to PostgreSQL before returning a successful acknowledgement. Treat each received request as a separate delivery.                                                                                                                      |
| Delivery inspection      | List deliveries newest first; provide detail view, basic endpoint/method filtering, pagination, readable JSON display, and sensitive-header masking.                                                                                                       |
| Manual replay            | Replay a selected delivery to an explicitly permitted local destination. Preserve method and raw body; apply header, timeout, redirect, and response-size rules below.                                                                                     |
| Replay history           | Store each attempt separately and display timestamp, destination, status, duration, outcome, and bounded response details.                                                                                                                                 |
| Dashboard                | Minimal server-rendered HTML for endpoint management, delivery listing/detail, replay, and replay history. No frontend framework is required.                                                                                                              |
| Local runtime            | Separate dashboard and receiver services built from the same Go image, plus PostgreSQL as its own service; named volume for database persistence; healthchecks; internal service networking; dashboard and local receiver published on host loopback only. |
| External ingress         | Optional, provider-agnostic tunnel integration. Provide ready-to-run `ngrok` and `cloudflare` Compose profiles that forward only to the public webhook receiver. Local-only mode must work without any tunnel.                                             |
| Public URL configuration | Allow the developer to configure/update a public base URL in the private dashboard and display public capture URLs alongside local capture URLs. Do not infer a trusted public URL from arbitrary request headers.                                         |
| Tunnel setup experience  | Document copy-paste Compose commands, required secrets, how to obtain the public URL, how to configure it in the dashboard, and how to stop the tunnel. Never require provider-specific changes to the Go source.                                          |
| Demo receiver            | A small optional local receiver may be included as a development fixture to demonstrate replay end-to-end. It is not a core product service.                                                                                                               |

### Replay Rules and Initial Limits

- Replay is manually initiated; there is no automatic forwarding or retry schedule.
- Use the captured HTTP method and original raw request body.
- Preserve relevant end-to-end headers, but remove hop-by-hop and transport-managed headers such as `Host` and `Content-Length`.
- Mask known sensitive headers in the dashboard. Exclude them from replay by default; an explicit, warned option may include them for local signature/authentication testing.
- Allow replay only to destinations permitted by a configured local-destination policy. Do not allow arbitrary outbound requests or turn the application into an open HTTP proxy.
- Validate destination resolution against the permitted destination policy; do not rely on hostname-only checks. Do not follow redirects automatically.
- Initial outgoing request timeout: **5 seconds**, configurable.
- Initial maximum incoming request body: **1 MiB**, configurable. Oversized requests receive `413 Payload Too Large` and are not stored as successful deliveries.
- Initial maximum replay response body stored: **64 KiB** per attempt. Mark the response as truncated when the limit is exceeded.
- Classify replay outcomes separately: `2xx` response, non-`2xx` response, timeout, or transport-level failure. A non-`2xx` response is still a received HTTP response, not a transport failure.

## 5. Functional Requirements

| ID    | Requirement                                                                                                                                                     |
| ----- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| FR-01 | Create a named capture endpoint and generate a unique, cryptographically unpredictable endpoint token/path.                                                     |
| FR-02 | List and deactivate endpoints; retain historical deliveries after deactivation.                                                                                 |
| FR-03 | Reject requests to unknown or inactive endpoint tokens.                                                                                                         |
| FR-04 | Capture method, request path/query, parsed headers, raw body, content type, and received timestamp.                                                             |
| FR-05 | Enforce a configurable incoming body-size limit.                                                                                                                |
| FR-06 | Commit a delivery to PostgreSQL before returning `202 Accepted`. If persistence fails, return a non-2xx response.                                               |
| FR-07 | Treat repeated requests as separate deliveries; do not silently discard duplicates.                                                                             |
| FR-08 | List deliveries newest first with pagination and basic endpoint/method filters.                                                                                 |
| FR-09 | Show delivery details and mask known sensitive header values in the UI.                                                                                         |
| FR-10 | Allow a developer to initiate replay to an approved local destination.                                                                                          |
| FR-11 | Preserve the original method and raw body while applying replay header rules.                                                                                   |
| FR-12 | Enforce destination restrictions, timeout, response-size limit, and no automatic redirect following.                                                            |
| FR-13 | Store every replay attempt separately from the original delivery.                                                                                               |
| FR-14 | Display replay status/outcome, duration, and bounded response details.                                                                                          |
| FR-15 | Run separate `dashboard` and `receiver` services from the same Go application image, with PostgreSQL as a separate Docker Compose service.                      |
| FR-16 | Preserve PostgreSQL data in a named volume across ordinary container recreation.                                                                                |
| FR-17 | Provide automated unit and integration tests.                                                                                                                   |
| FR-18 | Provide reproducible local setup and usage instructions.                                                                                                        |
| FR-19 | Accept webhook deliveries from external internet sources when an optional supported tunnel profile is running.                                                  |
| FR-20 | Provide Docker Compose profiles for ngrok and Cloudflare Quick Tunnel; each tunnel must forward only to the public webhook receiver over the Compose network.   |
| FR-21 | Keep the Go application independent of tunnel-provider APIs and configuration formats. Switching between supported providers must not require a Go code change. |
| FR-22 | Allow the local developer to set or update a public base URL and display the resulting public capture URL for each active endpoint.                             |
| FR-23 | Keep local-only operation fully functional when no tunnel profile is enabled.                                                                                   |
| FR-24 | Document a generic bring-your-own-tunnel setup for any provider capable of forwarding HTTP traffic to the receiver address.                                     |

## 6. Non-Functional Requirements

### Security and Privacy

- The default installation is for one trusted local developer. The dashboard and management API remain private; only the token-protected webhook receiver is intentionally exposed when a tunnel is enabled. The product must not be represented as a hardened production ingress service.
- Publish the application on host loopback only by default (for example `127.0.0.1:8080`). Do not publish PostgreSQL to the host by default.
- Generate endpoint tokens using a cryptographically secure random source. Treat the token as a capability: anyone who knows an active capture URL can submit requests to it.
- Generate endpoint tokens from 32 cryptographically random bytes. Store a SHA-256 lookup digest and an AES-256-GCM encrypted copy so the private dashboard can reconstruct active capture URLs. Use a 32-byte encryption key supplied only to the dashboard through a Docker Compose secret; never commit it. The local initializer stores its Base64 value in a permission-restricted, ignored `.env` file, while Compose mounts it as a secret file rather than passing it to the Go process environment.
- For endpoint-token encryption, generate a fresh 96-bit nonce with a cryptographically secure random source for every encryption and store it separately from the ciphertext. Store a key-version identifier; automated key rotation is not included now, but the key must be backed up securely.
- The token-encryption key is not required by the public receiver or migration process. Loss of the key prevents the dashboard from reconstructing existing endpoint URLs; the README must explain recovery implications.
- Constrain replay destinations with an explicit allowlist/local-destination policy. Validate resolved destination IPs as part of enforcing that policy; do not rely on hostname-only validation. Redirects are disabled for replay.
- Mask sensitive header values in the dashboard and never write raw payloads, credentials, or secret header values to application logs.
- Enforce request and replay response size limits.
- Inspectook does not encrypt captured payloads at rest. The local database must therefore be treated as sensitive because webhook payloads may contain credentials or personal data.
- The tunnel target must be the dedicated public webhook receiver only. The tunnel must never target the dashboard or management API.
- The dashboard/management interface must be published to the host on loopback only. The public receiver may be reached from the host on loopback for local testing and from tunnel sidecars over the internal Compose network.
- The receiver is intentionally public when a tunnel is active. Endpoint tokens must be cryptographically unpredictable, and the README must explain that anyone who obtains an active capture URL can submit deliveries to that endpoint.
- The README must warn users not to expose the dashboard or management API publicly and not to use real customer or payment data with a development tunnel.

### Reliability and Data Integrity

- A successful capture acknowledgement is returned only after the delivery has been committed to PostgreSQL.
- A persistence failure must not be reported as a successful capture.
- Deactivating an endpoint must not delete its delivery history.
- Replay attempts are append-only records; a new attempt must not overwrite an earlier result or the original delivery.
- Database constraints must prevent orphaned replay attempts.
- Shut down gracefully: stop accepting new requests and release database resources cleanly.

### Performance and Resource Bounds

- Initial default request-body limit: 1 MiB.
- Initial default replay timeout: 5 seconds.
- Initial maximum stored replay response body: 64 KiB per attempt.
- Delivery listing must be paginated or otherwise bounded.
- Concurrent incoming requests must be handled without data races or lost committed deliveries under the integration-test workload.
- Inspectook does not promise a production throughput or latency SLA.

### Maintainability and Testability

- Prefer idiomatic Go and the standard library where practical: `net/http`, `context`, `log/slog`, `html/template`, `testing`, and `httptest`.
- Access PostgreSQL through `database/sql` with the selected PostgreSQL driver (`pgx`); write SQL explicitly rather than hiding it behind an ORM.
- Separate responsibilities clearly without introducing unnecessary abstraction layers.
- Include unit tests for business rules and integration tests for HTTP/database behavior. Run the race detector in local verification or CI where practical.
- Both private dashboard and public receiver expose `GET /livez` and `GET /readyz`. Liveness must not depend on PostgreSQL; readiness must check required dependencies and return `503` while unavailable. Health responses must not disclose internals.
- Pin container image versions rather than using floating `latest` tags.

### Local Runtime and Cost

- All required runtime components must be free to use and runnable locally.
- No paid API, VPS, hosted database, public domain, or managed cloud service is required.
- Docker Compose is the standard way to start and stop the development stack.
- PostgreSQL data is stored in a named volume. Ordinary `docker compose down` must retain the volume; explicitly removing volumes deletes the data.
- The application connects to PostgreSQL over the Compose network using the database service name. The database port is not published to the host by default.
- Compose must wait for PostgreSQL readiness using a healthcheck before starting the dependent application service. The application must still handle a database connection loss after startup.
- Tunnel services are optional Compose-profile services and must not start in local-only mode.
- The first-class tunnel profiles are `ngrok` and `cloudflare`. Only one provider is expected to be selected for the normal workflow.
- The tunnel sidecar must connect to the webhook receiver using the Compose service DNS name and container port (for example `http://receiver:8081`), not `localhost`.
- The endpoint-token encryption key is provided to Compose from the ignored `.env` file and mounted as a read-only secret into the dashboard only; it is not passed as a Go process environment variable. The receiver and migration containers must not receive it. A one-time local setup step must create the key before the first Compose startup.
- The dashboard and management port must not be published through the tunnel. PostgreSQL must remain on the internal Compose network and must not be published publicly.
- ngrok credentials must be supplied through an environment variable or ignored local `.env` file; no token may be committed to source control. Cloudflare Quick Tunnel must work without account credentials.
- The developer must be able to discover the active public tunnel hostname from container logs and configure it as the Public Base URL in the local dashboard. The configured URL is presentation/configuration metadata; it must not alter capture processing or security policy.
- The application must remain fully usable for local capture and replay when all tunnel services are stopped.

## 7. Error and Edge-Case Expectations

| Scenario                                   | Expected behavior                                                                                                         |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------- |
| Unknown or inactive endpoint token         | Reject request; do not create a delivery.                                                                                 |
| Unsupported HTTP method                    | Return `405 Method Not Allowed`.                                                                                          |
| Request body exceeds limit                 | Return `413 Payload Too Large`; do not store a successful delivery.                                                       |
| Database unavailable during capture        | Return non-2xx; do not claim successful capture.                                                                          |
| Repeated identical webhook request         | Store each received request as a separate delivery.                                                                       |
| Replay destination is not permitted        | Reject before making an outbound connection.                                                                              |
| Replay destination times out               | Record a timeout outcome.                                                                                                 |
| Replay destination returns non-2xx         | Record the status and classify as an HTTP response error; do not retry automatically.                                     |
| Replay destination redirects               | Record the redirect response; do not follow it.                                                                           |
| Replay response body exceeds limit         | Store only the allowed prefix and mark it truncated.                                                                      |
| Tunnel provider is stopped or disconnected | Local capture and replay remain available; external sources cannot reach the local receiver until the tunnel is restored. |
| Public Base URL is missing                 | Show the local capture URL; do not fabricate or infer a public URL.                                                       |
| Public Base URL is malformed or not HTTPS  | Reject the setting with a validation error (unless an explicit local-development override is used for tests).             |

## 8. Acceptance Criteria

Inspectook is accepted when all of the following can be demonstrated:

- `docker compose up --build` starts the Go application and PostgreSQL successfully.
- The application connects to PostgreSQL over the Compose network after the database healthcheck passes.
- Dashboard and receiver expose `/livez` and `/readyz`; liveness remains successful during a database outage while readiness returns `503`.
- A developer can create and deactivate a capture endpoint through the dashboard.
- A valid local HTTP request is stored and appears in the delivery list.
- The developer can inspect the request method, path/query, headers, original body, and timestamp.
- Unknown endpoints and oversized requests are rejected with appropriate HTTP status codes.
- A captured delivery can be replayed to the approved local demo receiver.
- Replay response status, duration, response details, timeout, and transport failure outcomes are recorded.
- Multiple replay attempts create separate records and do not modify the original delivery.
- Sensitive header values are masked in the dashboard and application logs.
- Endpoints, deliveries, and replay history survive application/container recreation while the named volume is retained.
- Automated tests pass, including capture concurrency and replay timeout/error cases.
- The README explains setup, configuration, local simulation, replay, persistence, tunnel options, and security limitations.
- The core stack starts in local-only mode without any tunnel account or credentials.
- The `ngrok` Compose profile starts an ngrok sidecar that forwards to the public receiver, using a token supplied outside version control.
- The `cloudflare` Compose profile starts a Cloudflare Quick Tunnel sidecar without requiring a Cloudflare account or custom domain.
- The dashboard and management API remain inaccessible through either public tunnel; only the dedicated webhook receiver is exposed.
- A real external HTTP webhook sent to the configured public capture URL is persisted and appears in the private dashboard.
- The developer can update the Public Base URL when a temporary tunnel hostname changes, and the dashboard displays the updated public capture URL.
- Switching between ngrok and Cloudflare profiles does not require changes to Go source code.
- The README includes copy-paste commands for local-only mode, ngrok mode, and Cloudflare Quick Tunnel mode, including how to find the tunnel URL and configure it in the dashboard.

## 9. Deployment & Operator Contract

The one-time secret initializer creates the dashboard-only endpoint-token encryption key and refuses to overwrite an existing key. Run it before the first Compose startup:

```bash
./scripts/init-secrets.sh
```

Standard operator commands:

```bash
# Local-only mode
docker compose up --build -d

# ngrok mode: set NGROK_AUTHTOKEN in an ignored local .env file first
docker compose --profile ngrok up --build -d
docker compose logs -f ngrok

# Cloudflare Quick Tunnel mode
docker compose --profile cloudflare up --build -d
docker compose logs -f cloudflare
```

The developer copies the public origin from the selected tunnel's logs and enters it in the dashboard's Public Base URL setting. ngrok requires an account and token; Cloudflare Quick Tunnel uses a temporary hostname that changes when the tunnel restarts. A tunnel profile is stopped without stopping the core stack. Public delivery stops when the local machine or tunnel is unavailable; only one provider is needed at a time.

## 10. Constraints and Document Traceability

### Constraints and Assumptions

- The initial release is a single-user local tool, not a hosted multi-user service.
- Local simulation is supported, and public webhook delivery from third-party providers through optional tunnel profiles. The user does not need to buy a domain or deploy to a VPS.
- Docker Compose and PostgreSQL are required parts of the project, not optional substitutions for SQLite or direct host execution.

### Defined in Architecture & Technical Design

- Go package/directory structure and component responsibilities.
- Application startup/shutdown sequence and health/readiness endpoints.
- Dockerfile, Compose services and profiles (`ngrok`, `cloudflare`), tunnel sidecar commands, public receiver port, demo receiver, network, volume, and runtime security configuration.
- Migration execution strategy, connection pool settings, and logging conventions.
- Concrete replay destination allowlist implementation and outbound network controls.

### Defined in API & Data Design

- Domain entities, PostgreSQL schema, indexes, constraints, and relationships.
- Exact HTTP routes, request/response contracts, validation, and error format.
- Endpoint token storage and lookup strategy.
- Exact sensitive-header list and replay inclusion behavior.
- Public Base URL settings persistence and validation, including local/public URL rendering.
- Data deletion and retention behavior beyond endpoint deactivation.

## 11. References

- [GitHub — Best practices for using webhooks](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks)
- [GitHub — Handling webhook deliveries](https://docs.github.com/en/webhooks/using-webhooks/handling-webhook-deliveries)
- [Docker Docs — Control startup and shutdown order in Compose](https://docs.docker.com/compose/how-tos/startup-order/)
- [Docker Docs — Networking in Compose](https://docs.docker.com/compose/how-tos/networking/)
- [Docker Docs — Compose profiles](https://docs.docker.com/compose/how-tos/profiles/)
- [ngrok — Free Plan Limits](https://ngrok.com/docs/pricing-limits/free-plan-limits)
- [Cloudflare — Quick Tunnels](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)
- [OWASP — Server Side Request Forgery Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)
- [Go — `net/http`](https://pkg.go.dev/net/http) and [Go — `database/sql`](https://pkg.go.dev/database/sql)
- [PostgreSQL Documentation](https://www.postgresql.org/docs/current/)

---

**Document maintenance:** Update this specification when product scope or user-visible behavior changes. Detailed implementation decisions and API/schema definitions belong in the other project documents.
