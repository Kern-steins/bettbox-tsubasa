# Generate an RSA recipient locally and publish only its public certificate.
[CmdletBinding()]
param([ValidatePattern('^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$')][string] $Repository)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if (-not $Repository) {
    $Repository = gh repo view --json nameWithOwner --jq .nameWithOwner
    if ($LASTEXITCODE -ne 0) { throw 'Run from the checkout or supply -Repository owner/repo.' }
}
$dir = Join-Path $root '.local'
$key = Join-Path $dir 'recipient.key'
$cert = Join-Path $dir 'recipient.pem'
if (!(Test-Path -LiteralPath $key) -and !(Test-Path -LiteralPath $cert)) {
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    $config = Join-Path $dir 'recipient.cnf'
    Set-Content -LiteralPath $config -Encoding Ascii -Value @(
        '[req]', 'distinguished_name=dn', '[dn]', 'CN=Personal APK'
    )
    openssl req -config $config -x509 -newkey rsa:3072 -noenc -days 3650 -subj '/CN=Bettbox Android personal builds' -keyout $key -out $cert
    if ($LASTEXITCODE -ne 0) { throw 'OpenSSL 3 is required.' }
}
if (!(Test-Path -LiteralPath $key) -or !(Test-Path -LiteralPath $cert)) {
    throw 'Incomplete recipient key pair. Restore the matching private key and certificate.'
}
$publicKey = openssl pkey -in $key -pubout
if ($LASTEXITCODE -ne 0) { throw 'Invalid private key.' }
$certKey = openssl x509 -in $cert -pubkey -noout
if ($LASTEXITCODE -ne 0 -or ($publicKey -join '') -ne ($certKey -join '')) {
    throw 'Certificate and key do not match.'
}
$encoded = [Convert]::ToBase64String([IO.File]::ReadAllBytes($cert))
$endpoint = "repos/$Repository/actions/variables"
$existing = gh api $endpoint --jq '.variables[] | select(.name=="APK_RECIPIENT") | .value'
if ($LASTEXITCODE -ne 0) { throw 'Check repository access.' }
if ($existing -and $existing -cne $encoded) {
    throw 'Another recipient is configured. Verify the repository and your local key pair before changing it.'
}
if (!$existing) {
    gh api --method POST $endpoint -f name=APK_RECIPIENT -f "value=$encoded"
    if ($LASTEXITCODE -ne 0) { throw 'Could not register the certificate.' }
}
Write-Output "Ready for $Repository. Back up .local/recipient.key privately."
