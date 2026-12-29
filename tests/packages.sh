#!/usr/bin/env bash
# Checks what tools/packages.sh writes: valid Ruby and YAML, the right checksum
# next to every download, and nothing at all from a broken SHA256SUMS.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
fail() { echo "FAIL: $*"; exit 1; }

n=0
for file in macos_arm64.tar.gz macos_amd64.tar.gz windows_amd64.zip windows_arm64.zip; do
  n=$((n + 1))
  printf '%064d  medic_%s\n' "$n" "$file" >>"$root/SHA256SUMS"
done
"$repo/tools/packages.sh" 1.2.3 "$root/SHA256SUMS" "$root/out" >/dev/null

ruby -c "$root/out/homebrew/medic.rb" >/dev/null || fail "the formula is not valid Ruby"
ruby -ryaml - "$root/out" <<'RB' || fail "the packages are wrong"
out = ARGV[0]
sums = { "macos_arm64.tar.gz" => 1, "macos_amd64.tar.gz" => 2, "windows_amd64.zip" => 3, "windows_arm64.zip" => 4 }
base = "https://github.com/f-bahesna/medic/releases/download/v1.2.3/medic_"
want = sums.map { |file, n| [base + file, format("%064d", n)] }
got = File.read("#{out}/homebrew/medic.rb").scan(/url "(.*?)"\s+sha256 "(.*?)"/)
files = Dir["#{out}/winget/*.yaml"].map { |f| YAML.safe_load(File.read(f)) }
abort "ids or versions differ" unless files.size == 3 && files.all? { |f| f["PackageIdentifier"] == "f-bahesna.medic" && f["PackageVersion"] == "1.2.3" }
installers = files.find { |f| f["ManifestType"] == "installer" }["Installers"]
abort "wrong architectures" unless installers.map { |i| i["Architecture"] } == %w[x64 arm64]
got += installers.map { |i| [i["InstallerUrl"], i["InstallerSha256"]] }
abort "got #{got}\nwant #{want}" unless got == want
RB

sed -i.bak '$d' "$root/SHA256SUMS"
if "$repo/tools/packages.sh" 1.2.3 "$root/SHA256SUMS" "$root/bad" >/dev/null 2>&1; then fail "accepted a missing checksum"; fi
if "$repo/tools/packages.sh" v1.2.3 "$root/SHA256SUMS" "$root/bad" >/dev/null 2>&1; then fail "accepted a wrong version"; fi
[ ! -e "$root/bad" ] || fail "wrote files from a broken SHA256SUMS"

echo "OK: the Homebrew formula and winget manifest match the release files"
