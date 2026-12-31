CREATE TABLE endpoints (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  name varchar(80) NOT NULL,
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

CREATE TABLE deliveries (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  endpoint_id UUID NOT NULL,
  received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  method varchar(10) NOT NULL,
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
    CHECK (outcome IN ('in_progress', 'succeeded', 'http_error', 'timeout', 'transport_error', 'interrupted')),
  CONSTRAINT replay_attempts_response_status_valid
    CHECK (response_status_code IS NULL OR response_status_code BETWEEN 100 AND 599),
  CONSTRAINT replay_attempts_duration_nonnegative
    CHECK (duration_ms IS NULL OR duration_ms >= 0),
  CONSTRAINT replay_attempts_headers_object
    CHECK (jsonb_typeof(response_headers) = 'object'),
    CONSTRAINT replay_attempts_completion_consistent
    CHECK (
      (outcome = 'in_progress' AND completed_at IS NULL)
      OR (outcome <> 'in_progress' AND completed_at IS NOT NULL)),
  CONSTRAINT replay_attempts_http_outcome_consistent
    CHECK (
      (outcome = 'succeeded'
        AND response_status_code IS NOT NULL
        AND response_status_code BETWEEN 200 AND 299)
      OR (outcome = 'http_error'
        AND response_status_code IS NOT NULL
        AND (response_status_code < 200 OR response_status_code >= 300))
      OR outcome IN ('in_progress', 'timeout', 'transport_error', 'interrupted')
    )
);

CREATE INDEX replay_attempts_delivery_started_id_idx
  ON replay_attempts (delivery_id, started_at DESC, id DESC);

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
