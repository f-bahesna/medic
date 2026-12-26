#!/usr/bin/env bash
# Runs the medic commands in a throwaway HOME: JSON output parses, exit codes
# follow the contract, clean --yes only touches what --only picks, and purge
# only deletes dependency folders of inactive projects, never through a symlink.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
home="$root/home"
medic="$root/medic"
(cd "$repo" && go build -o "$medic" ./cmd/medic)

fail() { echo "FAIL: $*"; exit 1; }
blob() { mkdir -p "$(dirname "$1")" && head -c 2000000 /dev/urandom >"$1"; }
run() { HOME="$home" "$medic" --no-color "$@" </dev/null; }
json() { python3 -c 'import json, sys; json.load(sys.stdin)' || fail "medic $* did not print valid JSON"; }

blob "$home/Library/Caches/app/blob"
blob "$home/Library/Logs/app.log"
blob "$home/dev/old-web/node_modules/pkg/index.js"
echo '{}' >"$home/dev/old-web/package.json"
blob "$home/dev/new-web/node_modules/pkg/index.js"
echo '{}' >"$home/dev/new-web/package.json"
blob "$home/dev/old-rust/target/debug/app"
touch "$home/dev/old-rust/Cargo.toml"
blob "$home/dev/no-marker/node_modules/pkg/index.js"
mkdir -p "$root/outside" && echo keep >"$root/outside/keep.txt"
ln -s "$root/outside" "$home/dev/old-rust/build"
ln -s "$root/outside" "$home/dev/old-web/node_modules/linked"
touch -t 202401010000 "$home/dev/old-web/package.json" "$home/dev/old-rust/Cargo.toml"

for cmd in "report --quick" disk memory "purge" "check --min-free 1M" startup; do
  # shellcheck disable=SC2086 # split the command and its options
  run $cmd --json | json "$cmd"
done

run startup --json | python3 -c 'import json, sys; d = json.load(sys.stdin); assert d["command"] == "startup" and isinstance(d["entries"], list) and d["running"] == sum(e["running"] for e in d["entries"])' || fail "startup --json has the wrong shape"

folders=$(run purge --json | python3 -c 'import json, sys; print(" ".join(sorted(f["kind"] for f in json.load(sys.stdin)["purge"]["folders"])))')
[ "$folders" = "Rust build node_modules" ] || fail "purge --json listed '$folders' instead of the two inactive projects"

run check --min-free 1M >/dev/null || fail "check failed with a 1 MB minimum"
if run check --min-free 100% >/dev/null; then fail "check passed with a 100% minimum"; fi
for bad in "bogus" "--yes" "clean --json" "check --min-free lots" "purge --only safe" "--large"; do
  set +e
  # shellcheck disable=SC2086 # split the command and its options
  run $bad >/dev/null 2>&1
  status=$?
  set -e
  [ "$status" -eq 2 ] || fail "medic $bad exited with $status instead of 2"
done
if run clean >/dev/null 2>&1; then fail "clean without a terminal or --yes did not fail"; fi

run clean --dry-run --yes --only user_logs >/dev/null
[ -f "$home/Library/Logs/app.log" ] || fail "clean --dry-run deleted a file"
run clean --yes --only user_logs >/dev/null
[ ! -e "$home/Library/Logs/app.log" ] || fail "clean --yes --only user_logs did not clean the logs"
[ -f "$home/Library/Caches/app/blob" ] || fail "clean --only user_logs also cleaned the caches"

run purge --yes >/dev/null
[ ! -e "$home/dev/old-web/node_modules" ] || fail "purge kept node_modules of an inactive project"
[ ! -e "$home/dev/old-rust/target" ] || fail "purge kept target of an inactive Rust project"
[ -d "$home/dev/new-web/node_modules" ] || fail "purge deleted node_modules of an active project"
[ -d "$home/dev/no-marker/node_modules" ] || fail "purge deleted node_modules without a package.json"
[ -f "$root/outside/keep.txt" ] || fail "purge followed a symlink"
[ -f "$home/dev/old-web/package.json" ] || fail "purge deleted project files"

run purge --yes --older-than 0 >/dev/null
[ ! -e "$home/dev/new-web/node_modules" ] || fail "purge --older-than 0 kept node_modules of an active project"

# A stand-in podman with one idle build cache, one database that lost its
# container and one volume in use. It logs every command that deletes.
mkdir -p "$root/bin"
cat >"$root/bin/podman" <<'SH'
#!/bin/sh
case "$*" in
  "volume ls"*) printf '%s|/v\n' buildx_buildkit_default_state old_db live_db ;;
  "system df -v") printf 'Local Volumes space usage:\n\nVOLUME NAME LINKS SIZE\nbuildx_buildkit_default_state 1 8.431GB\nold_db 0 2GB\nlive_db 1 3GB\n' ;;
  "ps "*) echo a b ;;
  "inspect "*) cat "$PODMAN_FAKE/containers.json" ;;
  "rm "* | "volume rm "*) echo "$*" >>"$PODMAN_FAKE/deleted" ;;
  *) exit 1 ;;
esac
SH
chmod +x "$root/bin/podman"
builder() {
  cat >"$root/containers.json" <<JSON
[{"Id":"a","Name":"buildx_buildkit_default","Config":{"Image":"moby/buildkit"},"State":{"Status":"$1","FinishedAt":"2024-01-01T00:00:00Z"},"Mounts":[{"Type":"volume","Name":"buildx_buildkit_default_state"}]},
 {"Id":"b","Name":"db","Config":{"Image":"postgres"},"State":{"Status":"running"},"Mounts":[{"Type":"volume","Name":"live_db"}]}]
JSON
}
with_podman() { PODMAN_FAKE="$root" PATH="$root/bin:/usr/bin:/bin:/usr/sbin:/sbin" run "$@"; }

builder exited
with_podman report --quick --json | python3 -c 'import json, sys
items = [i for i in json.load(sys.stdin)["items"] if i.get("inside") == "podman"]
got = sorted((i["id"], i["safety"], i["bytes"], i["cleanable"]) for i in items)
want = [("buildkit_cache", "SAFE", 8431000000, True), ("volume", "REVIEW", 2000000000, False), ("volume", "REVIEW", 3000000000, False)]
sys.exit(got != want)' || fail "report --json lists the wrong container volumes"
with_podman clean --yes --dry-run --only buildkit_cache >/dev/null
[ ! -e "$root/deleted" ] || fail "clean --dry-run deleted a volume"
builder running
with_podman clean --yes >/dev/null
[ ! -e "$root/deleted" ] || fail "clean deleted the cache of a running builder"
builder exited
with_podman clean --yes >/dev/null
[ "$(cat "$root/deleted")" = "rm buildx_buildkit_default
volume rm buildx_buildkit_default_state" ] || fail "clean deleted something else than the idle build cache: $(cat "$root/deleted")"

echo "OK: JSON parses, exit codes match, clean and purge only touch what they should"
