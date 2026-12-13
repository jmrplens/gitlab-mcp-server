#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

set -euo pipefail

# Provision a test user and Personal Access Token on the ephemeral GitLab instance.
# Writes credentials and Docker fixture endpoints to test/e2e/.env.docker.
# Usage: ./test/e2e/scripts/setup-gitlab.sh [GITLAB_URL]

GITLAB_URL="${1:-http://localhost:8929}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
ROOT_PASSWORD="E2e_R0ot!xK9mZ#2026"
TEST_USER="e2e-tester"
TEST_EMAIL="e2e-tester@example.com"
TEST_PASSWORD="E2e_T3st!vQ7nW#2026"
ENV_FILE="${REPO_ROOT}/test/e2e/.env.docker"
ENV_FILE_DISPLAY="test/e2e/.env.docker"
ROOT_AUTH_ATTEMPTS="${E2E_ROOT_AUTH_ATTEMPTS:-30}"
ROOT_AUTH_INTERVAL="${E2E_ROOT_AUTH_INTERVAL:-10}"
COMPOSE_FILE="${E2E_DOCKER_COMPOSE_FILE:-${REPO_ROOT}/test/e2e/docker-compose.yml}"
ENTERPRISE_LICENSE_FILE="${E2E_ENTERPRISE_LICENSE_FILE:-${REPO_ROOT}/test/e2e/.enterprise-license}"
ENTERPRISE_LICENSE_FILE_DISPLAY="${E2E_ENTERPRISE_LICENSE_FILE:-test/e2e/.enterprise-license}"
if [[ "$ENTERPRISE_LICENSE_FILE" != /* ]]; then
    ENTERPRISE_LICENSE_FILE="${REPO_ROOT}/${ENTERPRISE_LICENSE_FILE}"
fi

echo "=== Setting up GitLab E2E test environment ==="
echo "GitLab URL: ${GITLAB_URL}"

# Extract object field from JSON safely. Returns empty string on invalid JSON.
json_field() {
    local json_input="$1"
    local field="$2"
    JSON_INPUT="$json_input" FIELD="$field" python3 -c 'import json, os
data = os.environ.get("JSON_INPUT", "")
field = os.environ.get("FIELD", "")
try:
    obj = json.loads(data)
    if isinstance(obj, dict):
        value = obj.get(field, "")
        print("" if value is None else value)
    else:
        print("")
except Exception:
    print("")
' 2>/dev/null || true
}

# Extract field from first element in JSON array safely.
# Returns empty string on invalid JSON, non-array payloads, or empty arrays.
json_first_array_field() {
    local json_input="$1"
    local field="$2"
    JSON_INPUT="$json_input" FIELD="$field" python3 -c 'import json, os
data = os.environ.get("JSON_INPUT", "")
field = os.environ.get("FIELD", "")
try:
    arr = json.loads(data)
    if isinstance(arr, list) and arr and isinstance(arr[0], dict):
        value = arr[0].get(field, "")
        print("" if value is None else value)
    else:
        print("")
except Exception:
    print("")
' 2>/dev/null || true
}

# Read one key from the repository .env file without shell-evaluating secrets.
dotenv_value() {
    local key="$1"
    local file="${REPO_ROOT}/.env"
    if [ ! -f "$file" ]; then
        return 0
    fi
    KEY="$key" ENV_PATH="$file" python3 -c 'import os
key = os.environ.get("KEY", "")
path = os.environ.get("ENV_PATH", "")
try:
    with open(path, "r", encoding="utf-8") as handle:
        for raw in handle:
            line = raw.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            name, value = line.split("=", 1)
            name = name.strip()
            if name.startswith("export "):
                name = name.split(None, 1)[1].strip()
            if name != key:
                continue
            value = value.strip().strip("\"").strip(chr(39))
            print(value)
            break
except OSError:
    pass
' 2>/dev/null || true
}

env_or_dotenv() {
    local key="$1"
    local value="${!key:-}"
    if [ -n "$value" ]; then
        printf '%s' "$value"
        return 0
    fi
    dotenv_value "$key"
}

enterprise_license_file_value() {
    local file="$ENTERPRISE_LICENSE_FILE"
    if [ ! -f "$file" ]; then
        return 0
    fi
    LICENSE_FILE="$file" python3 -c 'import os
path = os.environ.get("LICENSE_FILE", "")
try:
    with open(path, "r", encoding="utf-8") as handle:
        print(handle.read().strip(), end="")
except OSError:
    pass
' 2>/dev/null || true
}

cache_current_enterprise_license() {
    local response_file status license_key tmp_file
    response_file=$(mktemp)
    status=$(curl -sS -o "$response_file" -w '%{http_code}' "${GITLAB_URL}/api/v4/license/usage_export.csv" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        --retry 3 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 60 2>/dev/null || true)
    if [ "$status" != "200" ]; then
        rm -f "$response_file"
        echo "WARN: Could not export Enterprise license for reuse (HTTP ${status})" >&2
        return 1
    fi

    license_key=$(python3 - "$response_file" <<'PY'
import csv
import io
import sys

with open(sys.argv[1], "r", encoding="utf-8", errors="replace", newline="") as handle:
    content = handle.read()

for row in csv.reader(io.StringIO(content)):
    if row and row[0] == "License Key" and len(row) > 1:
        print(row[1].strip(), end="")
        break
PY
)
    rm -f "$response_file"
    if [ -z "$license_key" ]; then
        echo "WARN: Enterprise license export did not include a reusable license key" >&2
        return 1
    fi

    mkdir -p "$(dirname "$ENTERPRISE_LICENSE_FILE")"
    umask 077
    tmp_file="${ENTERPRISE_LICENSE_FILE}.tmp.$$"
    printf '%s' "$license_key" > "$tmp_file"
    mv "$tmp_file" "$ENTERPRISE_LICENSE_FILE"
    chmod 600 "$ENTERPRISE_LICENSE_FILE" 2>/dev/null || true
    echo "    Enterprise license cached at ${ENTERPRISE_LICENSE_FILE_DISPLAY}"
}

normalize_bool() {
    case "$(printf '%s' "${1:-}" | tr '[:upper:]' '[:lower:]')" in
        1|true|yes|y|on) printf 'true' ;;
        *) printf 'false' ;;
    esac
}

looks_like_activation_code() {
    [[ "${1:-}" =~ ^[[:alnum:]]{24}$ ]]
}

license_plan() {
    local response status body plan
    response=$(curl -sS -w '\n%{http_code}' "${GITLAB_URL}/api/v4/license" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        --retry 3 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)
    status=$(printf '%s' "$response" | tail -n 1)
    body=$(printf '%s' "$response" | sed '$d')
    if [ "$status" != "200" ]; then
        return 1
    fi
    plan=$(json_field "$body" "plan")
    if [ -z "$plan" ]; then
        return 1
    fi
    printf '%s' "$plan"
}

wait_for_enterprise_license() {
    local reason="$1"
    local plan
    for attempt in 1 2 3 4 5 6 7 8 9 10 11 12; do
        plan=$(license_plan || true)
        if [ -n "$plan" ]; then
            echo "    Enterprise license active (plan: ${plan})"
            return 0
        fi
        echo "    Waiting for Enterprise license from ${reason} (${attempt}/12), retrying in 10s..."
        sleep 10
    done
    return 1
}

bootstrap_root_pat_with_rails() {
    if ! command -v docker >/dev/null 2>&1; then
        return 1
    fi
    if ! docker compose -f "${COMPOSE_FILE}" ps -q gitlab >/dev/null 2>&1; then
        return 1
    fi

    local runner_output
    runner_output=$(docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner '
require "securerandom"

user = User.find_by_username!("root")
token_value = "glpat-#{SecureRandom.hex(24)}"
token = user.personal_access_tokens.create!(
  name: "e2e-root-bootstrap-#{Time.now.to_i}",
  scopes: ["api"],
  expires_at: Date.today + 1
)
token.set_token(token_value)
token.save!
puts "E2E_ROOT_TOKEN=#{token_value}"
' 2>&1) || {
        printf '    Rails bootstrap failed: %.300s\n' "${runner_output}" >&2
        return 1
    }

    printf '%s\n' "${runner_output}" | awk -F= '/^E2E_ROOT_TOKEN=/{print $2; found=1} END{exit !found}'
}

# 1. Get root OAuth token. The readiness endpoint can go green before the
# password grant is usable, especially on fresh GitLab containers.
echo "  [1/4] Authenticating as root..."
ROOT_TOKEN=""
LAST_AUTH_STATUS=""
LAST_AUTH_ERROR=""
for attempt in $(seq 1 "${ROOT_AUTH_ATTEMPTS}"); do
    OAUTH_ERROR=""
    OAUTH_RESPONSE=$(curl -sS -w '\n%{http_code}' "${GITLAB_URL}/oauth/token" \
        --data-urlencode "grant_type=password" \
        --data-urlencode "username=root" \
        --data-urlencode "password=${ROOT_PASSWORD}" \
        --retry 3 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)

    if [ -n "$OAUTH_RESPONSE" ]; then
        LAST_AUTH_STATUS=$(printf '%s' "$OAUTH_RESPONSE" | tail -n 1)
        OAUTH_BODY=$(printf '%s' "$OAUTH_RESPONSE" | sed '$d')
        ROOT_TOKEN=$(json_field "$OAUTH_BODY" "access_token")
        OAUTH_ERROR=$(json_field "$OAUTH_BODY" "error")
        OAUTH_ERROR_DESCRIPTION=$(json_field "$OAUTH_BODY" "error_description")
        if [ -n "$OAUTH_ERROR" ] || [ -n "$OAUTH_ERROR_DESCRIPTION" ]; then
            LAST_AUTH_ERROR="${OAUTH_ERROR}${OAUTH_ERROR_DESCRIPTION:+: ${OAUTH_ERROR_DESCRIPTION}}"
        else
            LAST_AUTH_ERROR=""
        fi
    fi

    if [ "$OAUTH_ERROR" = "unsupported_grant_type" ]; then
        echo "    Root password grant unsupported; bootstrapping root PAT via GitLab Rails..."
        ROOT_TOKEN=$(bootstrap_root_pat_with_rails || true)
        if [ -n "$ROOT_TOKEN" ]; then
            break
        fi
    fi

    if [ -n "$ROOT_TOKEN" ]; then
        break
    fi
    echo "    Attempt ${attempt}/${ROOT_AUTH_ATTEMPTS} failed (HTTP ${LAST_AUTH_STATUS:-000}${LAST_AUTH_ERROR:+, ${LAST_AUTH_ERROR}}), retrying in ${ROOT_AUTH_INTERVAL}s..."
    sleep "${ROOT_AUTH_INTERVAL}"
done

if [ -z "$ROOT_TOKEN" ]; then
    echo "ERROR: Failed to authenticate as root after ${ROOT_AUTH_ATTEMPTS} attempts"
    exit 1
fi
echo "    Root API token obtained"

ENTERPRISE_MODE="$(normalize_bool "$(env_or_dotenv GITLAB_ENTERPRISE)")"
ENTERPRISE_LICENSE_RAW="$(env_or_dotenv ENTERPRISE_LICENSE)"
ENTERPRISE_ACTIVATION_CODE="$(env_or_dotenv GITLAB_ACTIVATION_CODE)"
ENTERPRISE_LICENSE_CACHED="$(enterprise_license_file_value)"
ENTERPRISE_LICENSE=""
ENTERPRISE_LICENSE_SOURCE=""
if [ -n "$ENTERPRISE_LICENSE_RAW" ] && ! looks_like_activation_code "$ENTERPRISE_LICENSE_RAW"; then
    ENTERPRISE_LICENSE="$ENTERPRISE_LICENSE_RAW"
    ENTERPRISE_LICENSE_SOURCE="ENTERPRISE_LICENSE"
elif [ -n "$ENTERPRISE_LICENSE_CACHED" ]; then
    ENTERPRISE_LICENSE="$ENTERPRISE_LICENSE_CACHED"
    ENTERPRISE_LICENSE_SOURCE="$ENTERPRISE_LICENSE_FILE_DISPLAY"
elif [ -z "$ENTERPRISE_ACTIVATION_CODE" ] && looks_like_activation_code "$ENTERPRISE_LICENSE_RAW"; then
    ENTERPRISE_ACTIVATION_CODE="$ENTERPRISE_LICENSE_RAW"
fi
if [ "$ENTERPRISE_MODE" = "true" ]; then
    if [ -z "$ENTERPRISE_LICENSE" ] && [ -z "$ENTERPRISE_ACTIVATION_CODE" ]; then
        echo "ERROR: GITLAB_ENTERPRISE=true requires ENTERPRISE_LICENSE, GITLAB_ACTIVATION_CODE, or ${ENTERPRISE_LICENSE_FILE_DISPLAY}" >&2
        exit 1
    fi
    if [ -n "$ENTERPRISE_LICENSE" ]; then
        EXISTING_PLAN=$(license_plan || true)
        if [ -n "$EXISTING_PLAN" ]; then
            echo "    Enterprise license already active (plan: ${EXISTING_PLAN})"
        else
            echo "    Installing Enterprise license from ${ENTERPRISE_LICENSE_SOURCE}"
            LICENSE_RESPONSE=$(curl -sS -w '\n%{http_code}' "${GITLAB_URL}/api/v4/license" \
                -X POST \
                -H "Authorization: Bearer ${ROOT_TOKEN}" \
                --data-urlencode "license=${ENTERPRISE_LICENSE}" \
                --retry 3 --retry-delay 2 --retry-all-errors \
                --connect-timeout 5 --max-time 60 2>/dev/null || true)
            LICENSE_STATUS=$(printf '%s' "$LICENSE_RESPONSE" | tail -n 1)
            LICENSE_BODY=$(printf '%s' "$LICENSE_RESPONSE" | sed '$d')
            case "$LICENSE_STATUS" in
                200|201)
                    echo "    Enterprise license installed"
                    ;;
                *)
                    echo "ERROR: Failed to install Enterprise license (HTTP ${LICENSE_STATUS})" >&2
                    if [ -n "$LICENSE_BODY" ]; then
                        printf '%.300s\n' "$LICENSE_BODY" >&2
                    fi
                    exit 1
                    ;;
            esac
            if ! wait_for_enterprise_license "license key"; then
                echo "ERROR: Enterprise license was installed but could not be verified" >&2
                exit 1
            fi
        fi
    else
        echo "    Verifying Enterprise activation code applied during installation"
        if ! wait_for_enterprise_license "activation code"; then
            echo "ERROR: Enterprise activation code was not applied. Start the GitLab EE container with GITLAB_ACTIVATION_CODE set, or provide a legacy .gitlab-license key in ENTERPRISE_LICENSE." >&2
            exit 1
        fi
        cache_current_enterprise_license || true
    fi
fi

# 1a. On a licensed instance, stop the package metadata sync. The advisories
# sync ingests GitLab's public advisory feed and publishes an
# IngestedAdvisoryEvent for each advisory, and each one enqueues a
# PackageMetadata::GlobalAdvisoryScanWorker in the default queue: a licensed
# complete run found 1134 of them among the 1342 jobs enqueued, 277 seconds of
# latency that every scenario waiting on a background job paid, until exports,
# report ingestion and pipelines ran out of their waits. No scenario reads
# synced package metadata, and an empty list of purl types is how the setting
# turns every sync off (PackageMetadata::SyncConfiguration builds one sync per
# permitted purl type). The setting is read back, because the PUT answers 200
# for a parameter the instance ignores.
if [ "$ENTERPRISE_MODE" = "true" ]; then
    curl -sf "${GITLAB_URL}/api/v4/application/settings" \
        -X PUT \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        -H "Content-Type: application/json" \
        -d '{"package_metadata_purl_types":[]}' > /dev/null 2>&1 || true
    # The settings are read into a variable first: a download piped straight
    # into an interpreter is what OpenSSF Scorecard's Pinned-Dependencies
    # check reports as downloadThenRun, although python3 only parses JSON here.
    settings_json="$(curl -sf "${GITLAB_URL}/api/v4/application/settings" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" 2>/dev/null || true)"
    purl_types="$(printf '%s' "$settings_json" \
        | python3 -I -c 'import json,sys; print(json.dumps(json.load(sys.stdin).get("package_metadata_purl_types")))' 2>/dev/null || true)"
    if [ "$purl_types" = "[]" ]; then
        echo "    Package metadata sync off (package_metadata_purl_types=[])"
    else
        echo "ERROR: package_metadata_purl_types reads ${purl_types:-nothing} after setting it to [], so the advisory sync would flood Sidekiq" >&2
        exit 1
    fi
fi

# 1b. Disable default branch protection so E2E tests can push to main,
# reduce deletion_adjourned_period to 1 day (minimum) so permanent deletes work immediately,
# and disable all rate limiting to avoid 429 errors during parallel E2E tests.
curl -sf "${GITLAB_URL}/api/v4/application/settings" \
    -X PUT \
    -H "Authorization: Bearer ${ROOT_TOKEN}" \
    -d "default_branch_protection=0" \
    -d "deletion_adjourned_period=1" \
    -d "allow_local_requests_from_web_hooks_and_services=true" \
    -d "allow_local_requests_from_system_hooks=true" \
    -d "throttle_authenticated_api_enabled=false" \
    -d "throttle_authenticated_web_enabled=false" \
    -d "throttle_unauthenticated_api_enabled=false" \
    -d "throttle_unauthenticated_web_enabled=false" \
    -d "throttle_authenticated_packages_api_enabled=false" \
    -d "throttle_authenticated_git_lfs_enabled=false" \
    -d "throttle_authenticated_files_api_enabled=false" \
    -d "throttle_unauthenticated_files_api_enabled=false" \
    -d "throttle_authenticated_deprecated_api_enabled=false" \
    -d "throttle_unauthenticated_deprecated_api_enabled=false" \
    -d "custom_http_clone_url_root=http://gitlab-e2e" \
    -d "bulk_import_enabled=true" > /dev/null 2>&1
echo "    Default branch protection disabled, local outbound requests enabled, deletion_adjourned_period=1, rate limiting disabled"
echo "    Clone URL root set to http://gitlab-e2e (CI jobs clone via the compose network, not localhost:8929); bulk_import (direct transfer) enabled"

# 1c. Enable iterations feature flags for EE (Premium/Ultimate).
# Feature.enable(:iterations) and Feature.enable(:iteration_license) are required
# because the iterations API returns 403 when the feature flag is not enabled,
# even with a valid Ultimate license and correct token permissions.
if [ "$ENTERPRISE_MODE" = "true" ]; then
    # Run the feature flag enablement and capture both output and exit status.
    # The '|| true' prevents `set -e` from aborting the script under any
    # command-substitution failure mode (exit code, pipefail, etc.).
    set +e
    ff_output=$(docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner \
        "Feature.enable(:iterations); Feature.enable(:iteration_license); puts 'OK'" 2>&1)
    ff_status=$?
    set -e
    if [ "$ff_status" -eq 0 ]; then
        echo "    Iterations feature flags enabled"
    else
        echo "    WARN: could not enable iterations feature flags (exit $ff_status, output: ${ff_output:-unknown})" >&2
    fi

    # Enable security scan profile feature flags (Ultimate, client-go v2.45.0).
    # These are enabled by default on GitLab 19.0+, but the attach path for the
    # dependency_scanning default profile is guarded by
    # :security_scan_profiles_dependency_scanning, so enable both explicitly to
    # keep the securityscanprofiles_ee tests deterministic across image bumps.
    set +e
    sp_output=$(docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner \
        "Feature.enable(:security_scan_profiles_feature); Feature.enable(:security_scan_profiles_dependency_scanning); puts 'OK'" 2>&1)
    sp_status=$?
    set -e
    if [ "$sp_status" -eq 0 ]; then
        echo "    Security scan profile feature flags enabled"
    else
        echo "    WARN: could not enable security scan profile feature flags (exit $sp_status, output: ${sp_output:-unknown})" >&2
    fi
fi

# 1d. Optionally configure LDAP against the e2e-ldap container. GitLab
# only honors LDAP if the integration is enabled; for EE test runs the
# setup detects the e2e-ldap container and PUTs /api/v4/ldap/ldapmain
# (which creates or updates the LDAP integration). The PUT response
# is validated and a non-2xx status is reported as a warning so that
# silent failures do not leave the groupldap_ee tests running
# against an unconfigured integration. When the container is not
# present, the groupldap_ee tests fall back to the error-path branch.
if [ "$ENTERPRISE_MODE" = "true" ] && docker compose -f "${COMPOSE_FILE}" ps -q e2e-ldap >/dev/null 2>&1; then
    set +e
    ldap_output=$(curl -sS -w '\n%{http_code}' "${GITLAB_URL}/api/v4/ldap/ldapmain" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        --retry 5 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 30 2>&1)
    set -e
    ldap_code=$(printf '%s' "$ldap_output" | tail -n 1)
    ldap_body=$(printf '%s' "$ldap_output" | sed '$d')
    if [ "$ldap_code" = "404" ]; then
        # Create the LDAP integration. Capture the response and HTTP
        # status so we can validate success (2xx) before reporting it.
        set +e
        # Keep the LDAP bind password in sync with docker-compose.yml's
        # E2E_LDAP_ADMIN_PASSWORD (default: "ldapadmin") so groupldap_ee
        # auth succeeds when the test compose file overrides the env.
        LDAP_ADMIN_PASSWORD="${E2E_LDAP_ADMIN_PASSWORD:-ldapadmin}"
        ldap_put_output=$(curl -sS -w '\n%{http_code}' -X PUT "${GITLAB_URL}/api/v4/ldap/ldapmain" \
            -H "Authorization: Bearer ${ROOT_TOKEN}" \
            -d "host=ldap-e2e" \
            -d "port=389" \
            -d "uid=uid" \
            -d "bind_dn=cn=admin,dc=example,dc=com" \
            -d "password=${LDAP_ADMIN_PASSWORD}" \
            -d "encryption=no" \
            -d "verify_certificates=false" \
            -d "active_directory=false" \
            -d "block_auto_created_users=false" \
            --retry 3 --retry-delay 2 --retry-all-errors \
            --connect-timeout 5 --max-time 30 2>&1)
        set -e
        ldap_put_code=$(printf '%s' "$ldap_put_output" | tail -n 1)
        ldap_put_body=$(printf '%s' "$ldap_put_output" | sed '$d')
        case "$ldap_put_code" in
            2*)
                echo "    LDAP integration 'ldapmain' configured against e2e-ldap"
                ;;
            *)
                echo "    WARN: PUT ${GITLAB_URL}/api/v4/ldap/ldapmain returned HTTP ${ldap_put_code}, body: ${ldap_put_body:-unknown}" >&2
                ;;
        esac
    elif [ "$ldap_code" = "200" ]; then
        echo "    LDAP integration 'ldapmain' already configured"
    else
        echo "    WARN: could not query LDAP (HTTP ${ldap_code}, body: ${ldap_body:-unknown})" >&2
    fi
fi

# 2. Create test user
echo "  [2/4] Creating test user '${TEST_USER}'..."
USER_ID=""
USER_CREATED="false"
for attempt in 1 2 3 4 5 6; do
    USER_RESPONSE=$(curl -sS "${GITLAB_URL}/api/v4/users" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        -d "email=${TEST_EMAIL}" \
        -d "username=${TEST_USER}" \
        -d "name=E2E Test User" \
        -d "password=${TEST_PASSWORD}" \
        -d "skip_confirmation=true" \
        -d "admin=true" \
        --retry 3 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)

    USER_ID=$(json_field "$USER_RESPONSE" "id")
    if [ -n "$USER_ID" ]; then
        USER_CREATED="true"
        break
    fi

    # User may already exist from a previous run. Query and parse defensively.
    LOOKUP_RESPONSE=$(curl -sS "${GITLAB_URL}/api/v4/users?username=${TEST_USER}" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        --retry 3 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)
    USER_ID=$(json_first_array_field "$LOOKUP_RESPONSE" "id")
    if [ -n "$USER_ID" ]; then
        break
    fi

    echo "    Attempt ${attempt}/6: user not available yet, retrying in 3s..."
    sleep 3
done

if [ -z "$USER_ID" ]; then
    echo "ERROR: Failed to create or find test user after 6 attempts"
    exit 1
fi

if [ "$USER_CREATED" = "true" ]; then
    echo "    User created (ID: ${USER_ID})"
else
    echo "    User already exists (ID: ${USER_ID})"
fi

# 3. Create Personal Access Token for test user (with retry for timing issues)
#
# admin_mode is part of the set because the server narrows its own catalog to
# the scopes the token reports at startup (cmd/server/main.go), and without it
# the five admin groups listed in internal/tools/scope_filter.go are withheld:
# gitlab_admin, gitlab_enterprise_user, gitlab_project_alias, gitlab_geo and
# gitlab_storage_move. The user is created with admin=true above, so GitLab
# accepts the scope; a suite that drives the real binary would otherwise be
# served a smaller surface than the one it means to cover.
echo "  [3/4] Creating Personal Access Token..."
PAT=""
for attempt in 1 2 3; do
    TOKEN_RESPONSE=$(curl -sS "${GITLAB_URL}/api/v4/users/${USER_ID}/personal_access_tokens" \
        -H "Authorization: Bearer ${ROOT_TOKEN}" \
        -d "name=e2e-token" \
        -d "scopes[]=api" \
        -d "scopes[]=read_user" \
        -d "scopes[]=read_repository" \
        -d "scopes[]=write_repository" \
        -d "scopes[]=admin_mode" \
        --retry 3 --retry-delay 2 --retry-all-errors \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)

    PAT=$(json_field "$TOKEN_RESPONSE" "token")

    if [ -n "$PAT" ]; then
        break
    fi
    echo "    Attempt ${attempt}/3 failed, retrying in 3s..."
    sleep 3
done

if [ -z "$PAT" ]; then
    echo "ERROR: Failed to create Personal Access Token after 3 attempts"
    exit 1
fi
echo "    PAT created successfully"

# Pre-warm the GraphQL endpoint so the first work_items query in E2E
# does not trigger a cold Puma worker boot under tight context deadlines.
echo "  [3.5/4] Warming up GraphQL endpoint..."
for _ in 1 2 3; do
    curl -sS -o /dev/null -X POST "${GITLAB_URL}/api/graphql" \
        -H "Authorization: Bearer ${PAT}" \
        -H "Content-Type: application/json" \
        --data '{"query":"{ currentUser { id username } }"}' \
        --connect-timeout 5 --max-time 30 2>/dev/null || true
done

# 4. Write .env.docker
echo "  [4/8] Writing ${ENV_FILE_DISPLAY}..."
cat > "${ENV_FILE}" <<EOF
GITLAB_URL=${GITLAB_URL}
GITLAB_TOKEN=${PAT}
GITLAB_MCP_SKIP_TLS_VERIFY=true
GITLAB_ENTERPRISE=${ENTERPRISE_MODE}
E2E_MODE=docker
E2E_FIXTURE_URL=http://e2e-fixture:8080
E2E_GITLAB_INTERNAL_URL=http://gitlab-e2e
E2E_ROOT_TOKEN=${ROOT_TOKEN}
EOF

# 5. Instance settings for e2e determinism: enable the external importer
# sources (GitLab ships with them disabled, and the importer coverage needs
# the instance to accept those sources before credentials even matter) and
# disable default-branch protection for new projects (GitLab applies that
# protection asynchronously after project creation, so tests that unprotect
# and immediately push were racing the protection job).
echo "  [5/8] Applying instance settings (importer sources, no default branch protection)..."
curl -sSf -o /dev/null -X PUT "${GITLAB_URL}/api/v4/application/settings" \
    -H "PRIVATE-TOKEN: ${PAT}" \
    --data "import_sources[]=github&import_sources[]=bitbucket&import_sources[]=bitbucket_server&default_branch_protection=0" \
    --connect-timeout 5 --max-time 30 || echo "      WARNING: instance settings update rejected; importer and branch-protection coverage may misbehave"

# Seed consumers: the runtime package and surface that each take a private
# copy of a single-use seed. A destructive scenario eats its seed, so the
# three surfaces cannot share one: the individual delete would take the tag
# the meta run still needs, and whichever ran second would have to skip.
# Both seeded scenarios below (registry tags, pending approvals) drive Free
# actions, so their tests live in the rebuilt suite's `common` package, which
# runs on every runtime; `ce` and `ee` gain a slot here when a scenario of
# theirs starts consuming one. The frozen suite keeps reading the unsuffixed
# variables, which are still written beside these.
SEED_CONSUMERS="common:individual common:meta common:dynamic"

# Suffix a consumer slot contributes to a seed variable name, so that
# common:individual reads back as E2E_..._COMMON_INDIVIDUAL.
seed_slot_suffix() {
    printf '_%s' "$(printf '%s' "${1}" | tr '[:lower:]' '[:upper:]' | tr ':-' '__')"
}

# Infix a consumer slot contributes to a seeded object's own name, so that
# common:individual reads back as ...-common-individual-...
seed_slot_infix() {
    printf '%s' "${1}" | tr ':' '-'
}

# 6. Seed container images so the registry repository/tag e2e coverage can
# exercise real repositories instead of skipping. The registry listens on
# plain HTTP at localhost:5050 (Docker treats localhost registries as
# insecure by default), and GitLab issues the push token for the test user's
# PAT. Best-effort: without a docker CLI the suite skips those subtests.
# One project per consumer slot, because deleting a tag (or the repository)
# is itself a scenario: a shared project would leave the second surface to
# run without the tag it asserts on.
REGISTRY_HOST="${REGISTRY_HOST:-localhost:5050}"
REGISTRY_PROJECT_NAME="e2e-registry-seed"

# Create one registry seed project, push seed-a and seed-b into it, and record
# its path under the given variable name. The image must already be pulled.
seed_registry_project() {
    local project_name="$1"
    local var_name="$2"
    local project_json project_path
    project_json=$(curl -sS -X POST "${GITLAB_URL}/api/v4/projects" \
        -H "PRIVATE-TOKEN: ${PAT}" \
        --data-urlencode "name=${project_name}" \
        --data "visibility=private" \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)
    project_path=$(json_field "${project_json}" "path_with_namespace")
    if [ -z "${project_path}" ]; then
        # Project may already exist from a previous provisioning run.
        project_path="${TEST_USER}/${project_name}"
    fi
    if DOCKER_CONFIG="${seed_docker_config}" docker tag busybox:stable "${REGISTRY_HOST}/${project_path}:seed-a" \
        && DOCKER_CONFIG="${seed_docker_config}" docker tag busybox:stable "${REGISTRY_HOST}/${project_path}:seed-b" \
        && DOCKER_CONFIG="${seed_docker_config}" docker push "${REGISTRY_HOST}/${project_path}:seed-a" >/dev/null \
        && DOCKER_CONFIG="${seed_docker_config}" docker push "${REGISTRY_HOST}/${project_path}:seed-b" >/dev/null; then
        echo "${var_name}=${project_path}" >> "${ENV_FILE}"
        echo "      Seeded ${REGISTRY_HOST}/${project_path} with tags seed-a, seed-b (${var_name})"
        return 0
    fi
    echo "      WARNING: registry image seeding failed for ${project_path}; ${var_name} coverage will skip"
    return 1
}

if command -v docker >/dev/null 2>&1; then
    echo "  [6/8] Seeding container registry images (${REGISTRY_HOST})..."
    # docker login is avoided on purpose: on macOS the credential helper
    # requires an unlocked keychain, which non-interactive sessions (CI,
    # agents) do not have. A scratch DOCKER_CONFIG with the base64 auth
    # written directly into config.json sidesteps the helper entirely;
    # the contexts/cli-plugins symlinks keep the Docker Desktop context
    # and buildx working from the scratch config.
    seed_docker_config=$(mktemp -d)
    trap 'rm -rf "${seed_docker_config}"' EXIT
    seed_auth=$(printf '%s:%s' "${TEST_USER}" "${PAT}" | base64 | tr -d '\n')
    (umask 177 && printf '{"auths":{"%s":{"auth":"%s"}}}' "${REGISTRY_HOST}" "${seed_auth}" > "${seed_docker_config}/config.json")
    [ -d "${HOME}/.docker/contexts" ] && ln -s "${HOME}/.docker/contexts" "${seed_docker_config}/contexts"
    [ -d "${HOME}/.docker/cli-plugins" ] && ln -s "${HOME}/.docker/cli-plugins" "${seed_docker_config}/cli-plugins"
    if DOCKER_CONFIG="${seed_docker_config}" docker pull busybox:stable >/dev/null; then
        seed_registry_project "${REGISTRY_PROJECT_NAME}" "E2E_REGISTRY_PROJECT" || true
        for seed_consumer in ${SEED_CONSUMERS}; do
            seed_registry_project \
                "${REGISTRY_PROJECT_NAME}-$(seed_slot_infix "${seed_consumer}")" \
                "E2E_REGISTRY_PROJECT$(seed_slot_suffix "${seed_consumer}")" || true
        done
    else
        echo "      WARNING: could not pull busybox:stable; registry tag e2e coverage will skip"
    fi
else
    echo "  [6/8] docker CLI not found; skipping registry image seeding"
fi

# 7. Seed a pending schema migration so the db_migration_mark happy path can
# run: a healthy instance has no stuck migration to mark, so the newest
# executed row is deleted from schema_migrations (making Rails consider that
# migration pending) and its version is exported. The e2e test marks it via
# POST /admin/migrations/:version/mark, which re-inserts the row — the
# instance ends the run in the same state it started. The newest version is
# used because GitLab squashes old migrations: only recent versions are
# guaranteed to still have a migration file the mark service can resolve.
# This is the one seed that cannot be given a copy per consumer: an instance
# has a single schema_migrations table and a single newest post_migrate
# version, and marking it puts the row back. Its scenario therefore runs on
# one surface, which the test declares with OnSurfaces and this reason.
if command -v docker >/dev/null 2>&1; then
    echo "  [7/8] Seeding a pending schema migration for db_migration_mark coverage..."
    # The version must be one the WEB process can resolve to a migration
    # file. Omnibus configures the migration paths as ["db/migrate",
    # "/opt/.../db/post_migrate"] — the first entry is relative, and Puma
    # runs with cwd=/ (verified on gitlab-ce 19.3), so the API's migration
    # context resolves only the absolutely-pathed post_migrate directory.
    # A db/migrate version therefore 404s on POST /admin/migrations/:v/mark
    # even though gitlab-rails runner (cwd = the Rails root) sees it. Seed
    # the newest post_migrate migration: both processes resolve it, and it
    # is recent enough to never be a squashed structure-load row.
    mig_version=$(docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner \
        "puts ActiveRecord::Base.connection_pool.migration_context.migrations.select { |m| m.filename.include?('/post_migrate/') }.last.version" 2>/dev/null | tr -d '[:space:]' || true)
    if [ -n "${mig_version}" ] && docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-psql -c \
        "DELETE FROM schema_migrations WHERE version='${mig_version}'" >/dev/null 2>&1; then
        echo "E2E_DB_MIGRATION_VERSION=${mig_version}" >> "${ENV_FILE}"
        echo "      Removed schema_migrations row ${mig_version}; the mark test restores it"
    else
        echo "      WARNING: could not seed a pending migration; db_migration_mark happy path will skip"
    fi

    # A fresh instance holds no batched background migration and no API
    # creates one, so one is written through the Rails runner for the read,
    # pause and resume of a migration by its ID. It is written finished: the
    # scheduler never runs a finished migration, so the job class it names
    # need not exist, and GitLab answers its pause and resume with the 422
    # that proves each request reached its route ("You can pause only
    # `active`", "You can resume only `paused`") and changes nothing, which
    # lets every surface share the one row. find_or_initialize_by keeps a
    # rerun of this script on the same instance to that one row.
    echo "      Seeding a finished batched background migration for the by-ID routes..."
    bbm_output=$(docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner '
migration = Gitlab::Database::BackgroundMigration::BatchedMigration.find_or_initialize_by(
  job_class_name: "E2eSeededBatchedMigration", table_name: "projects", column_name: "id", gitlab_schema: "gitlab_main")
migration.assign_attributes(min_value: 1, max_value: 1, batch_size: 1, sub_batch_size: 1, interval: 120) if migration.new_record?
migration.save!
migration.update_columns(status: 3, finished_at: Time.current)
puts "E2E_BATCHED_MIGRATION_ID=#{migration.id}"
' 2>/dev/null || true)
    bbm_id=$(printf '%s\n' "${bbm_output}" | awk -F= '/^E2E_BATCHED_MIGRATION_ID=[0-9]+$/{print $2}' | tail -n 1)
    if [ -n "${bbm_id}" ]; then
        echo "E2E_BATCHED_MIGRATION_ID=${bbm_id}" >> "${ENV_FILE}"
        echo "      Batched background migration ${bbm_id} is finished; its pause and resume answer 422"
    else
        echo "      WARNING: could not seed a batched background migration; its by-ID scenario will skip"
    fi
else
    echo "  [7/8] docker CLI not found; skipping db_migration_mark and batched migration seeding"
fi

# 8. Seed users in blocked_pending_approval state so the
# approve_user/reject_user happy paths can run: admin-created users are born
# active on current GitLab (the require-admin-approval setting only affects
# self-signups, which have no API), so the users are created through the API
# and their state is flipped through the Rails console — exactly the state a
# real pending signup would have. The approve test re-activates one and the
# reject test deletes the other, so nothing lingers.
# One pair per consumer slot: approving and rejecting each consume their user,
# so a shared pair would serve exactly one surface.

# Create one throwaway user for a pending-approval seed. Prints its numeric id
# and returns non-zero when GitLab did not create it.
create_pending_user() {
    local username="$1"
    local role="$2"
    local password user_json user_id
    # Random throwaway credential; the account only ever gets approved or
    # rejected and nothing logs in with it.
    password="E2eP!$(openssl rand -hex 8)"
    user_json=$(curl -sS -X POST "${GITLAB_URL}/api/v4/users" \
        -H "PRIVATE-TOKEN: ${PAT}" \
        --data-urlencode "username=${username}" \
        --data-urlencode "email=${username}@e2e-test.local" \
        --data-urlencode "name=E2E Pending ${role}" \
        --data-urlencode "password=${password}" \
        --data-urlencode "skip_confirmation=true" \
        --connect-timeout 5 --max-time 30 2>/dev/null || true)
    user_id=$(json_field "${user_json}" "id")
    case "${user_id}" in
        # API data is interpolated into Ruby below: digits only.
        ''|*[!0-9]*) return 1 ;;
    esac
    printf '%s' "${user_id}"
}

# Create one approve/reject pair for a seed consumer slot, collecting the ids
# for the single state flip below and the lines the env file gets once that
# flip succeeded. The slot's name infix and variable suffix are empty for the
# pair the frozen suite reads. A pair that could not be created warns and
# leaves the other slots alone.
seed_pending_pair() {
    local slot_label="$1"
    local name_infix="$2"
    local var_suffix="$3"
    local approve_id reject_id
    approve_id=$(create_pending_user "e2e-pending-approve-${name_infix}${pending_suffix}" "approve" || true)
    reject_id=$(create_pending_user "e2e-pending-reject-${name_infix}${pending_suffix}" "reject" || true)
    if [ -z "${approve_id}" ] || [ -z "${reject_id}" ]; then
        echo "      WARNING: could not create the ${slot_label} pending pair; its approve/reject happy path will skip"
        return 0
    fi
    pending_ids="${pending_ids} ${approve_id} ${reject_id}"
    pending_env="${pending_env}E2E_PENDING_APPROVE_USER_ID${var_suffix}=${approve_id}
E2E_PENDING_REJECT_USER_ID${var_suffix}=${reject_id}
"
    echo "      Users ${approve_id} (approve) and ${reject_id} (reject) seeded for ${slot_label}"
}

if command -v docker >/dev/null 2>&1; then
    echo "  [8/8] Seeding pending-approval users for approve/reject coverage..."
    pending_suffix=$(date +%s)
    pending_ids=""
    pending_env=""
    seed_pending_pair "the frozen suite" "" ""
    for seed_consumer in ${SEED_CONSUMERS}; do
        seed_pending_pair \
            "${seed_consumer}" \
            "$(seed_slot_infix "${seed_consumer}")-" \
            "$(seed_slot_suffix "${seed_consumer}")"
    done
    if [ -n "${pending_ids}" ]; then
        # The leading separator goes first: the list is interpolated into a
        # Ruby array literal, which an empty first element would not parse.
        pending_ids_csv=$(printf '%s' "${pending_ids# }" | tr ' ' ',')
        if docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner \
            "User.where(id: [${pending_ids_csv}]).update_all(state: 'blocked_pending_approval')" \
            >/dev/null 2>&1; then
            printf '%s' "${pending_env}" >> "${ENV_FILE}"
            echo "      Users ${pending_ids_csv} set to blocked_pending_approval"
        else
            echo "      WARNING: could not flip user states to pending approval; approve/reject happy paths will skip"
        fi
    fi
else
    echo "  [8/8] docker CLI not found; skipping pending-approval user seeding"
fi

# 8.5. Seed one Zoekt node on an EE instance, so the Zoekt routes that name a
# node have one to name. A Docker instance runs no Zoekt, and the only route
# that registers a node is internal and needs the GitLab Shell secret, so the
# node is written through the Rails runner. Its last_seen_at is in the year
# 2000, so GitLab counts it offline: Zoekt only assigns work to online nodes,
# and it marks a node lost only while another node is online, so nothing ever
# schedules work on this one or deletes it. Its URLs end in .invalid, a domain
# that never resolves. A fixed UUID keeps a rerun of this script on the same
# instance to the one row.
if [ "$ENTERPRISE_MODE" = "true" ] && command -v docker >/dev/null 2>&1; then
    echo "  [8.5/8] Seeding an offline Zoekt node for the routes that name a node..."
    zoekt_output=$(docker compose -f "${COMPOSE_FILE}" exec -T gitlab gitlab-rails runner '
node = Search::Zoekt::Node.find_or_initialize_by(uuid: "e2e00000-0000-4000-8000-00000000e2e0")
node.assign_attributes(index_base_url: "http://zoekt-e2e.invalid", search_base_url: "http://zoekt-e2e.invalid",
  last_seen_at: Time.utc(2000, 1, 1), metadata: { "name" => "e2e-offline-node" })
node.save!
puts "E2E_ZOEKT_NODE_ID=#{node.id}"
' 2>/dev/null || true)
    zoekt_node_id=$(printf '%s\n' "${zoekt_output}" | awk -F= '/^E2E_ZOEKT_NODE_ID=[0-9]+$/{print $2}' | tail -n 1)
    if [ -n "${zoekt_node_id}" ]; then
        echo "E2E_ZOEKT_NODE_ID=${zoekt_node_id}" >> "${ENV_FILE}"
        echo "      Zoekt node ${zoekt_node_id} is registered and offline"
    else
        echo "      WARNING: could not seed a Zoekt node; the scenario on a seeded node will skip"
    fi
fi

echo ""
echo "=== Setup complete ==="
echo "  User: ${TEST_USER} (admin)"
echo "  Token: ${PAT:0:10}..."
echo "  Enterprise: ${ENTERPRISE_MODE}"
echo "  Config: ${ENV_FILE_DISPLAY}"
echo ""
echo "To run E2E tests:"
echo "  set -a && source ${ENV_FILE_DISPLAY} && set +a"
echo "  go test -v -tags e2e -timeout 600s ./test/e2e/"
