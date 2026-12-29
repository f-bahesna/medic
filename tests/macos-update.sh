#!/usr/bin/env bash
# Runs medic update in a throwaway HOME, from release files built here: it asks
# first, --check and a tampered download change nothing, and it replaces both
# the medic command and a running Medic.app, which starts again. Then the same
# from the medic inside the app. The app is a stand-in without a window, always
# in the throwaway HOME, so a Medic.app in /Applications is never touched.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
root=$(cd "$(mktemp -d)" && pwd -P)
home="$root/home"
app="$home/Applications/Medic.app"
cleanup() {
  chflags -R nouchg "$home" 2>/dev/null || true
  pkill -f "^$app/Contents/MacOS/Medic" 2>/dev/null || true
  rm -rf "$root"
}
trap cleanup EXIT
fail() { echo "FAIL: $*"; exit 1; }
run() { HOME="$home" "$@" --no-color </dev/null; }
app_pid() { pgrep -f "^$app/Contents/MacOS/Medic" || true; }

mkdir -p "$root/idle" "$home/.local/bin" "$home/Applications" "$root/dist"
cat >"$root/idle/main.go" <<'GO'
package main

import "time"

func main() { time.Sleep(2 * time.Minute) }
GO
(cd "$repo" && go build -o "$root/idle/Medic" "$root/idle/main.go")

# build VERSION - medic and Medic.app of that version, in $root/VERSION.
build() {
  local dir="$root/$1" contents="$root/$1/dmg/Medic.app/Contents"
  mkdir -p "$contents/MacOS" "$contents/Helpers"
  (cd "$repo" && CGO_ENABLED=0 go build -ldflags "-X main.version=$1" -o "$dir/medic" ./cmd/medic)
  cp "$dir/medic" "$contents/Helpers/medic"
  cp "$root/idle/Medic" "$contents/MacOS/Medic"
  sed "s/@VERSION@/$1/g" "$repo/macos/Resources/Info.plist" >"$contents/Info.plist"
  codesign --force --sign - "$contents/Helpers/medic" 2>/dev/null
  codesign --force --sign - "$dir/dmg/Medic.app" 2>/dev/null
}
build 1.0.0 &
build 1.1.0 &
wait
for arch in arm64 amd64; do tar -C "$root/1.1.0" -czf "$root/dist/medic_macos_$arch.tar.gz" medic; done
hdiutil makehybrid -quiet -hfs -o "$root/dist/Medic.dmg" "$root/1.1.0/dmg"
(cd "$root/dist" && shasum -a 256 -- *.tar.gz Medic.dmg >SHA256SUMS)

medic="$home/.local/bin/medic"
install_old() {
  pkill -f "^$app/Contents/MacOS/Medic" 2>/dev/null || true
  rm -rf "$app" "$medic"
  cp "$root/1.0.0/medic" "$medic"
  ditto "$root/1.0.0/dmg/Medic.app" "$app"
  "$app/Contents/MacOS/Medic" &
  disown
  sleep 1
}
versions() { echo "$("$medic" --version) $("$app/Contents/Helpers/medic" --version)"; }

install_old
old_pid=$(app_pid)
[ -n "$old_pid" ] || fail "the stand-in app does not run"

set +e
out=$(run "$medic" update --check --from "$root/dist")
status=$?
set -e
[ "$status" -eq 1 ] || fail "update --check exited with $status instead of 1"
[ "$(grep -c -- '1.0.0 -> 1.1.0' <<<"$out")" -eq 2 ] || fail "update --check does not list medic and Medic.app: $out"

cp -R "$root/dist" "$root/tampered"
echo pwned >>"$root/tampered/Medic.dmg"
if out=$(run "$medic" update --yes --from "$root/tampered" 2>&1); then fail "a tampered download was installed"; fi
grep -q 'nothing changed: checksum mismatch for Medic.dmg' <<<"$out" || fail "unexpected error for a tampered download: $out"
[ "$(versions)" = "medic 1.0.0 medic 1.0.0" ] || fail "a refused update changed something: $(versions)"
[ "$(app_pid)" = "$old_pid" ] || fail "a refused update stopped the app"

if run "$medic" update --from "$root/dist" >/dev/null 2>&1; then fail "update without a terminal or --yes did not fail"; fi
# answer REPLY EXPECTED - run the update in a terminal and answer its question.
answer() {
  cat >"$root/answer.exp" <<'EXP'
set timeout 60
lassign $argv medic dist reply expected
spawn $medic update --no-color --from $dist
expect -ex {[y/N]} { send "$reply\r" } timeout { exit 2 } eof { exit 3 }
expect -ex $expected {} timeout { exit 4 } eof { exit 5 }
expect eof
EXP
  HOME="$home" expect "$root/answer.exp" "$medic" "$root/dist" "$1" "$2" >"$root/out" 2>&1 ||
    { cat "$root/out"; fail "update did not go as expected for the answer '$1'"; }
}
answer n "Nothing changed."
[ "$(versions)" = "medic 1.0.0 medic 1.0.0" ] || fail "answering no changed something: $(versions)"
answer y "Updated Medic.app to 1.1.0."
[ "$(versions)" = "medic 1.1.0 medic 1.1.0" ] || fail "after the update: $(versions)"
sleep 2
new_pid=$(app_pid)
[ -n "$new_pid" ] && [ "$new_pid" != "$old_pid" ] || fail "Medic.app was not started again"
run "$medic" update --check --from "$root/dist" >/dev/null || fail "update --check wants to update the latest version"

# macOS refuses to replace the app, as without the App Management permission.
install_old
chflags uchg "$app"
if out=$(run "$medic" update --yes --from "$root/dist" 2>&1); then fail "update hides that Medic.app was not replaced"; fi
chflags nouchg "$app"
grep -q 'App Management' <<<"$out" || fail "no advice when macOS protects Medic.app: $out"
[ "$(versions)" = "medic 1.1.0 medic 1.0.0" ] || fail "after Medic.app could not be replaced: $(versions)"
sleep 2
[ -n "$(app_pid)" ] || fail "the old Medic.app was not started again"

(cd "$repo" && go build -o "$root/local" ./cmd/medic)
out=$(run "$root/local" update --check --from "$root/dist") && fail "update --check has nothing for a local build"
grep -q 'local build' <<<"$out" || fail "update does not say that it replaces a local build: $out"

# Homebrew keeps its own record: medic names its command and replaces only the app.
install_old
brewed="$root/Cellar/medic/1.0.0/bin/medic"
mkdir -p "$(dirname "$brewed")"
mv "$medic" "$brewed" && ln -s "$brewed" "$medic"
if out=$(run "$medic" update --yes --from "$root/dist" 2>&1); then fail "update hides that Homebrew has to update medic"; fi
grep -q 'brew upgrade medic' <<<"$out" || fail "update does not name the Homebrew command: $out"
[ "$(versions)" = "medic 1.0.0 medic 1.1.0" ] || fail "after the update of a Homebrew medic: $(versions)"
if out=$(run "$medic" update --yes --from "$root/dist" 2>&1); then fail "update has nothing to say about an old Homebrew medic"; fi
cp "$root/1.1.0/medic" "$brewed"
run "$medic" update --check --from "$root/dist" >/dev/null || fail "update --check wants to update the latest Homebrew medic"

install_old
rm "$medic" && ln -s "$app/Contents/Helpers/medic" "$medic"
run "$medic" update --yes --from "$root/dist" >/dev/null || fail "the update of a linked command failed"
[ -L "$medic" ] && [ "$(versions)" = "medic 1.1.0 medic 1.1.0" ] || fail "after the update of a linked command: $(versions)"
[ -z "$(find "$home" -name '.medic*')" ] || fail "the update left files behind"

echo "OK: updates medic and a running Medic.app, asks nothing with --yes, changes nothing with --check or a tampered download"
