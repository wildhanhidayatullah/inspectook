#!/usr/bin/env bash

set -Eeuo pipefail
umask 077

readonly SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly REPO_ROOT="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
readonly ENV_FILE="${REPO_ROOT}/.env"
readonly KEY_NAME="ENDPOINT_TOKEN_ENCRYPTION_KEY"

tmp_file=""

cleanup() {
  if [[ -n "${tmp_file}" && -e "${tmp_file}" ]]; then
    rm -f -- "${tmp_file}"
  fi
}
trap cleanup EXIT

if [[ -L "${ENV_FILE}" ]]; then
  printf 'Refusing to modify .env because it is a symbolic link.\n' >&2
  exit 1
fi

if [[ ! -f "${ENV_FILE}" ]]; then
  printf 'Missing .env. Create it first with: cp .env.example .env\n' >&2
  exit 1
fi

if ! command -v openssl >/dev/null 2>&1; then
  printf 'OpenSSL is required to generate the encryption key. Install it and retry.\n' >&2
  exit 1
fi

existing_entries="$(grep -E "^[[:space:]]*${KEY_NAME}[[:space:]]*=" "${ENV_FILE}" || true)"
if [[ -n "${existing_entries}" ]]; then
  while IFS= read -r entry; do
    value="${entry#*=}"
    value="${value#"${value%%[![:space:]]*}"}"
    value="${value%"${value##*[![:space:]]}"}"
    value="${value#\"}"
    value="${value%\"}"
    value="${value#\'}"
    value="${value%\'}"
    value="${value#"${value%%[![:space:]]*}"}"
    value="${value%"${value##*[![:space:]]}"}"
    if [[ -n "${value}" ]]; then
      printf 'An %s entry already exists in .env. Refusing to overwrite it.\n' "${KEY_NAME}" >&2
      printf 'Do not regenerate a key that may already protect stored endpoint tokens.\n' >&2
      exit 1
    fi
  done <<< "${existing_entries}"
fi

chmod 600 "${ENV_FILE}"

key="$(openssl rand -base64 32 | tr -d '\r\n')"
if [[ ${#key} -ne 44 || ! "${key}" =~ ^[A-Za-z0-9+/]{43}=$ ]]; then
  printf 'OpenSSL returned an unexpected Base64 key format, .env was not changed.\n' >&2
  exit 1
fi

tmp_file="$(mktemp "${REPO_ROOT}/.env.tmp.XXXXXX")"
printf '%s\n' "${key}" | awk -v key_name="${KEY_NAME}" '
  NR == 1 { key_value = $0; next }
  $0 ~ "^[[:space:]]*" key_name "[[:space:]]*=" {
    if (!done) {
      print key_name "=" key_value
      done = 1
    }
    next
  }
  { print }
  END {
    if (!done) {
      print ""
      print "# Base64-encoded 32-byte AES-256-GCM key. Keep this file secret."
      print key_name "=" key_value
    }
  }
' - "${ENV_FILE}" > "${tmp_file}"
chmod 600 "${tmp_file}"
mv -f -- "${tmp_file}" "${ENV_FILE}"
tmp_file=""
unset key

printf 'Generated %s and stored it in .env.\n' "${KEY_NAME}"
printf 'The .env file permissions are now 0600. Back up the key securely, do not commit or regenerate it.\n'
