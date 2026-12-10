#!/usr/bin/env sh
# Smoke test the dashboard without Garmin credentials.
#
# Builds the server, starts it on a local port with GARMIN_PERSONAL_API_KEY
# unset, and checks that:
#   1. the dashboard shell is served,
#   2. /api/stats returns a friendly 503 (setup hint) rather than crashing,
#   3. /healthz reports that Garmin is not configured.
#
# Usage: ./scripts/smoke.sh
set -eu

PORT="${PORT:-18080}"
BASE="http://127.0.0.1:${PORT}"
BIN="$(mktemp -t restcoach-bin.XXXXXX)"
LOG="$(mktemp -t restcoach-log.XXXXXX)"
STATS="$(mktemp -t restcoach-stats.XXXXXX)"
PID=""

cleanup() {
	if [ -n "$PID" ]; then
		kill "$PID" 2>/dev/null || true
		wait "$PID" 2>/dev/null || true
	fi
	rm -f "$BIN" "$LOG" "$STATS"
}
trap cleanup EXIT INT TERM

go build -o "$BIN" ./cmd/server

# Explicitly remove the key so a developer's shell cannot mask the no-key state.
env -u GARMIN_PERSONAL_API_KEY PORT="$PORT" "$BIN" >"$LOG" 2>&1 &
PID=$!

i=0
until curl -fsS "$BASE/healthz" >/dev/null 2>&1; do
	i=$((i + 1))
	if [ "$i" -ge 50 ]; then
		echo "server did not start; log follows:" >&2
		cat "$LOG" >&2
		exit 1
	fi
	sleep 0.1
done

html="$(curl -fsS "$BASE/")"
case "$html" in
*"REST COACH"*) ;;
*)
	echo "dashboard shell is missing REST COACH" >&2
	exit 1
	;;
esac
case "$html" in
*"apple-mobile-web-app-capable"*) ;;
*)
	echo "dashboard shell is missing iOS meta tags" >&2
	exit 1
	;;
esac

stats_status="$(curl -sS -o "$STATS" -w '%{http_code}' "$BASE/api/stats")"
[ "$stats_status" = "503" ] || {
	echo "/api/stats status = $stats_status, want 503" >&2
	exit 1
}
grep -q "GARMIN_PERSONAL_API_KEY" "$STATS" || {
	echo "/api/stats hint does not mention GARMIN_PERSONAL_API_KEY" >&2
	exit 1
}

health="$(curl -fsS "$BASE/healthz")"
case "$health" in
*'"garminConfigured":false'*) ;;
*)
	echo "/healthz did not report garminConfigured=false" >&2
	exit 1
	;;
esac

echo "OK: dashboard shell served, no-key state is friendly"
echo "    GET /          -> 200 (REST COACH, iOS meta tags)"
echo "    GET /api/stats -> $stats_status (setup hint)"
echo "    GET /healthz   -> $health"
