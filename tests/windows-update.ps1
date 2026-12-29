# Runs medic update on an old medic.exe in a temporary folder, from release
# files built by tools/dist.sh (the folder is the first argument): --check and a
# tampered download change nothing, and the running medic.exe is replaced.
param([Parameter(Mandatory)][string]$Dist)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0

$dir = Join-Path ([IO.Path]::GetTempPath()) ('medic-update-test-' + [guid]::NewGuid().ToString('N'))
$medic = Join-Path $dir 'bin\medic.exe'
$Dist = (Resolve-Path $Dist).Path
Push-Location (Join-Path $PSScriptRoot '..')
try { go build -ldflags '-X main.version=0.0.1' -o $medic ./cmd/medic } finally { Pop-Location }
if ($LASTEXITCODE -ne 0) { throw 'FAIL: go build' }

function Invoke-Update([string[]]$Arguments) {
    $ErrorActionPreference = 'Continue'
    $out = & $medic update @Arguments -NoColor 2>&1
    return [pscustomobject]@{ Code = $LASTEXITCODE; Out = ($out -join "`n") }
}

try {
    $r = Invoke-Update @('-Check', '-From', $Dist)
    if ($r.Code -ne 1) { throw "FAIL: update -Check exited with $($r.Code) instead of 1: $($r.Out)" }

    $tampered = Join-Path $dir 'tampered'
    Copy-Item -LiteralPath $Dist -Destination $tampered -Recurse
    Get-ChildItem -LiteralPath $tampered -Filter 'medic_windows_*.zip' | ForEach-Object { Add-Content -LiteralPath $_.FullName -Value 'pwned' }
    $r = Invoke-Update @('-Yes', '-From', $tampered)
    if ($r.Code -eq 0 -or $r.Out -notmatch 'checksum mismatch') { throw "FAIL: a tampered download was not refused: $($r.Out)" }
    if ((& $medic -Version) -ne 'medic 0.0.1') { throw 'FAIL: a refused or -Check update changed medic.exe' }

    $r = Invoke-Update @('-Yes', '-From', $Dist)
    if ($r.Code -ne 0) { throw "FAIL: the update failed: $($r.Out)" }
    $version = & $medic -Version
    if ($version -notmatch '^medic \S+$' -or $version -eq 'medic 0.0.1') { throw "FAIL: after the update medic is '$version'" }
    $left = @(Get-ChildItem -LiteralPath (Split-Path $medic) -Force | Where-Object { $_.Name -ne 'medic.exe' })
    if ($left.Count -ne 0) { throw "FAIL: the update left files behind: $left" }

    $r = Invoke-Update @('-Check', '-From', $Dist)
    if ($r.Code -ne 0) { throw "FAIL: update -Check wants to update the latest version: $($r.Out)" }

    # winget keeps its own record: medic names its command and changes nothing.
    $medic = Join-Path $dir 'Microsoft\WinGet\Packages\f-bahesna.medic_test\medic.exe'
    Push-Location (Join-Path $PSScriptRoot '..')
    try { go build -ldflags '-X main.version=0.0.1' -o $medic ./cmd/medic } finally { Pop-Location }
    if ($LASTEXITCODE -ne 0) { throw 'FAIL: go build' }
    $r = Invoke-Update @('-Yes', '-From', $Dist)
    if ($r.Code -ne 1 -or $r.Out -notmatch 'winget upgrade') { throw "FAIL: update does not leave medic to winget: $($r.Out)" }
    if ((& $medic -Version) -ne 'medic 0.0.1') { throw 'FAIL: update replaced the medic that winget installed' }
} finally { Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue }

'OK: replaces the running medic.exe, changes nothing with -Check or a tampered download'
