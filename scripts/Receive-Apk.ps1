# Download the last successful build or a specific run, decrypt, and check it.
[CmdletBinding()]
param(
    [ValidatePattern('^[0-9]+$')][string] $RunId,
    [ValidatePattern('^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$')][string] $Repository
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$key = Join-Path $root '.local/recipient.key'
if (-not (Test-Path -LiteralPath $key -PathType Leaf)) {
    throw 'Missing .local/recipient.key. Restore the original private key for this build.'
}
if (-not $Repository) {
    $Repository = gh repo view --json nameWithOwner --jq .nameWithOwner
    if ($LASTEXITCODE -ne 0) { throw 'Run from the checkout or supply -Repository owner/repo.' }
}
if (-not $RunId) {
    $RunId = gh api "repos/$Repository/actions/workflows/android.yml/runs?branch=main&status=success&per_page=1" --jq '.workflow_runs[0].id // empty'
    if ($LASTEXITCODE -ne 0 -or !$RunId) { throw 'No successful Android build found on main.' }
}
$name = 'Bettbox-Tsubasa-arm64'
$dir = Join-Path $root "dist/$RunId"
$apk = Join-Path $dir "$name.apk"
$encrypted = "$apk.cms"
$checksum = "$apk.sha256"
if (!(Test-Path -LiteralPath $encrypted) -or !(Test-Path -LiteralPath $checksum)) {
    gh run download $RunId --repo $Repository --name $name --dir $dir
    if ($LASTEXITCODE -ne 0) { throw 'Download failed. Check gh login and artifact retention.' }
}
$expected = ((Get-Content -LiteralPath $checksum -Raw) -split '\s+')[0]
if ($expected -notmatch '^[0-9a-f]{64}$') { throw 'Invalid checksum.' }
if (!(Test-Path -LiteralPath $apk)) {
    $tmp = "$apk.$([guid]::NewGuid().ToString('N')).partial"
    try {
        openssl cms -decrypt -binary -inform DER -in $encrypted -inkey $key -out $tmp
        if ($LASTEXITCODE -ne 0) { throw 'Decryption failed. Check the recipient key.' }
        if ((Get-FileHash -LiteralPath $tmp -Algorithm SHA256).Hash -ne $expected) {
            throw 'APK checksum mismatch.'
        }
        Move-Item -LiteralPath $tmp -Destination $apk
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp }
    }
} elseif ((Get-FileHash -LiteralPath $apk -Algorithm SHA256).Hash -ne $expected) {
    throw 'Existing APK differs from the build. Move it aside before downloading again.'
}
Write-Output "Verified SHA-256 $expected"
Write-Output $apk
