#!/usr/bin/env bash
# The fallback for machines without Python: the everyday commands of teladeck.py
# with bash and curl only.
#
#   teladeck.sh status
#   teladeck.sh upload FILE...
#   teladeck.sh job '<json params>' [render|enhance|refmod|quantize] [OUT_DIR]
#   teladeck.sh wait JOB_ID [OUT_DIR]
#   teladeck.sh jobs
#   teladeck.sh log JOB_ID
#   teladeck.sh cancel JOB_ID
#   teladeck.sh api METHOD PATH [JSON_BODY]
#
# The server is read from $TELADECK_URL (default http://127.0.0.1:8080).
set -euo pipefail

BASE=${TELADECK_URL:-http://127.0.0.1:8080}
BASE=${BASE%/}

die() { echo "error: $*" >&2; exit 1; }

# req METHOD PATH [curl options]: prints the reply, or the server's reason on failure.
req() {
  local method=$1 path=$2 out code
  shift 2
  out=$(curl -sS -X "$method" -w '\n%{http_code}' "$@" "$BASE$path") || die "cannot reach $BASE"
  code=${out##*$'\n'}
  out=${out%$'\n'*}
  [ "$code" -lt 300 ] || die "$method $path: $code $out"
  printf '%s\n' "$out"
}

# field NAME: the first string value of a key in the JSON on stdin. Quotes inside
# strings are escaped, so prompt text cannot be mistaken for a key.
field() { grep -oE "\"$1\":\"([^\"\\\\]|\\\\.)*\"" | head -n 1 | sed -E "s/^\"$1\":\"(.*)\"$/\1/"; }

upload() {
  [ -f "$1" ] || die "no such file: $1"
  req POST /api/files -F "file=@\"$1\"" | field path
}

# download JOB_JSON OUT_DIR: fetches every output and prints the local paths.
download() {
  local json=$1 out=$2 id list path dest
  id=$(printf '%s' "$json" | field id)
  list=$(printf '%s' "$json" | grep -oE '"outputs":\[[^]]*\]' | sed 's/^"outputs"://') || die "job $id has no outputs"
  mkdir -p "$out"
  printf '%s\n' "$list" | grep -oE '"[^"]*"' | tr -d '"' | while IFS= read -r path; do
    case $path in *.json) continue ;; esac
    dest="$out/${id}_${path##*/}"
    curl -sSf -G --data-urlencode "path=$path" -d download=1 -o "$dest" "$BASE/api/file" || die "cannot download $path"
    echo "$dest"
  done
}

wait_job() {
  local id=$1 out=$2 json status last=""
  while true; do
    json=$(req GET "/api/jobs/$id")
    status=$(printf '%s' "$json" | field status)
    [ "$status" = "$last" ] || echo "$id: $status" >&2
    last=$status
    case $status in
      completed) download "$json" "$out"; return ;;
      failed | canceled) die "job $id $status: $(printf '%s' "$json" | field error || true)" ;;
    esac
    sleep 2
  done
}

cmd=${1:-}
[ $# -gt 0 ] && shift
case $cmd in
  status) req GET /api/system ;;
  upload) for f in "$@"; do upload "$f"; done ;;
  job)
    [ $# -ge 1 ] || die "job needs the params as JSON"
    id=$(req POST /api/jobs -H 'Content-Type: application/json' -d "{\"type\":\"${2:-render}\",\"params\":$1}" | field id)
    echo "queued $id" >&2
    wait_job "$id" "${3:-teladeck-out}"
    ;;
  wait) wait_job "${1:?job id}" "${2:-teladeck-out}" ;;
  jobs) req GET /api/jobs ;;
  log) req GET "/api/jobs/${1:?job id}/log" ;;
  cancel) req POST "/api/jobs/${1:?job id}/cancel" ;;
  api)
    if [ $# -ge 3 ]; then req "$1" "$2" -H 'Content-Type: application/json' -d "$3"; else req "${1:?method}" "${2:?path}"; fi
    ;;
  *) sed -n '2,15p' "$0" >&2; exit 2 ;;
esac
