#!/usr/bin/env bash
# Writes the Homebrew formula and the winget manifest of a published release:
#
#   OUTDIR/homebrew/medic.rb   for Formula/ in the homebrew-tap repository
#   OUTDIR/winget/*.yaml       for manifests/f/f-bahesna/medic/VERSION/ in
#                              microsoft/winget-pkgs
#
# It only writes these files. Usage: tools/packages.sh VERSION SHA256SUMS OUTDIR
set -euo pipefail

usage="usage: tools/packages.sh VERSION SHA256SUMS OUTDIR"
version=${1:?$usage} sums=${2:?$usage} out=${3:?$usage}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "VERSION looks like 1.2.3, got $version" >&2; exit 1; }
repo=https://github.com/f-bahesna/medic
files=$repo/releases/download/v$version

# sum FILE - its SHA-256 in the sums file.
sum() {
  local hash
  hash=$(awk -v file="$1" '$2 == file { print $1 }' "$sums")
  [[ "$hash" =~ ^[0-9a-f]{64}$ ]] || { echo "no checksum for $1 in $sums" >&2; return 1; }
  echo "$hash"
}
mac_arm=$(sum medic_macos_arm64.tar.gz)
mac_intel=$(sum medic_macos_amd64.tar.gz)
win_arm=$(sum medic_windows_arm64.zip | tr a-f A-F)
win_x64=$(sum medic_windows_amd64.zip | tr a-f A-F)

mkdir -p "$out/homebrew" "$out/winget"
cat >"$out/homebrew/medic.rb" <<RB
class Medic < Formula
  desc "See what fills your disk and memory, and clean what is safe to delete"
  homepage "$repo"
  license "MIT"

  depends_on :macos

  on_macos do
    on_arm do
      url "$files/medic_macos_arm64.tar.gz"
      sha256 "$mac_arm"
    end
    on_intel do
      url "$files/medic_macos_amd64.tar.gz"
      sha256 "$mac_intel"
    end
  end

  def install
    bin.install "medic"
  end

  test do
    assert_equal "medic #{version}", shell_output("#{bin}/medic --version").strip
  end
end
RB

# manifest TYPE [SUFFIX] - one winget file, with its body from stdin.
manifest() {
  {
    echo "# yaml-language-server: \$schema=https://aka.ms/winget-manifest.$1.1.28.0.schema.json"
    echo
    echo "PackageIdentifier: f-bahesna.medic"
    echo "PackageVersion: $version"
    cat
    echo "ManifestType: $1"
    echo "ManifestVersion: 1.28.0"
  } >"$out/winget/f-bahesna.medic${2:-}.yaml"
}
manifest version <<'YAML'
DefaultLocale: en-US
YAML
manifest installer .installer <<YAML
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
- RelativeFilePath: medic.exe
  PortableCommandAlias: medic
Commands:
- medic
Installers:
- Architecture: x64
  InstallerUrl: $files/medic_windows_amd64.zip
  InstallerSha256: '$win_x64'
- Architecture: arm64
  InstallerUrl: $files/medic_windows_arm64.zip
  InstallerSha256: '$win_arm'
YAML
manifest defaultLocale .locale.en-US <<YAML
PackageLocale: en-US
Publisher: f-bahesna
PublisherUrl: https://github.com/f-bahesna
PublisherSupportUrl: $repo/issues
PackageName: medic
PackageUrl: $repo
License: MIT
LicenseUrl: $repo/blob/v$version/LICENSE
ShortDescription: See what fills your disk and memory, and clean what is safe to delete.
Description: |-
  medic lists what takes up space, labels it SAFE, CAUTION or REVIEW, and cleans only what you pick.
  It runs in PowerShell or Command Prompt and is read-only by default.
Moniker: medic
Tags:
- cleanup
- cli
- disk-space
- docker
- podman
- storage
- uninstaller
ReleaseNotesUrl: $repo/releases/tag/v$version
YAML
echo "wrote $out/homebrew/medic.rb and $out/winget/"
