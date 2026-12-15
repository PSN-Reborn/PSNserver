param(
    [Parameter(Mandatory)] [string] $MatchingKeyPath,
    [Parameter(Mandatory)] [string] $RankingKeyPath,
    [Parameter(Mandatory)] [string] $OutputPath
)

$ErrorActionPreference = 'Stop'
$matching = [IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $MatchingKeyPath).Path)
$ranking = [IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $RankingKeyPath).Path)
if ($matching.Length -ne 20 -or $ranking.Length -ne 20) {
    throw 'Each discovery key must contain exactly 20 raw bytes.'
}
if ([Convert]::ToBase64String($matching) -eq [Convert]::ToBase64String($ranking)) {
    throw 'Matching2 and ranking must use different discovery keys.'
}

$lines = @(
    'Version: 1.2'
    ''
    'PPU-a8baa286e647c5783df98db54813cba5a511ce59:'
    '  PSN Reborn discovery keys (4.93):'
    '    Games:'
    '      All:'
    '        All: [All]'
    '    Patch Version: "1.1"'
    '    Notes: "Route Matching2 and ranking discovery to Reborn over HTTPS and retain the VSH signature verifier. Requires the Reborn VSH account patch with its ISRG Root X1 loader."'
    '    Patch:'
    '      # VSH XORs each stored key byte with 0x7f before computing HMAC-SHA1.'
)
foreach ($slot in @(@{ Address = 0x684048; Key = $matching }, @{ Address = 0x684030; Key = $ranking })) {
    for ($index = 0; $index -lt 20; $index += 4) {
        $word = ($slot.Key[$index..($index + 3)] | ForEach-Object { '{0:X2}' -f ($_ -bxor 0x7f) }) -join ''
        $lines += ('      - [bd32, 0x{0:X8}, 0x{1}]' -f ($slot.Address + $index), $word)
    }
}

$lines += @(
    '      # Both title-resource builders share the URL append block at 0x221A10.'
    '      # Use the account patch hostname, omit the Sony suffix and region, preserve the full resource path.'
    '      - [be32, 0x0022161C, 0x3BDE3268]' # addi r30, r30, 0x3268 (https://)
    '      - [be32, 0x00221618, 0x3E800069]' # lis r20, 0x69
    '      - [be32, 0x00221620, 0x3A94BB40]' # addi r20, r20, -0x44c0 (Reborn host)
    '      - [be32, 0x00221748, 0x3BDE3268]'
    '      - [be32, 0x00221744, 0x3E800069]'
    '      - [be32, 0x0022174C, 0x3A94BB40]'
    '      - [be32, 0x002216F4, 0x38A00008]' # copy all 8 bytes of https://
    '      - [be32, 0x00221828, 0x38A00008]'
    '      - [be32, 0x00221A24, 0x48000028]' # skip appending the region and Sony suffix
    '      # Matching2 login uses a separate trust store from HTTPS discovery.'
    '      # Reuse the account patch loader at 0x2211AC to size and read ISRG Root X1.'
    '      # Leave Matching2 peer certificate parsing and chain verification intact.'
    '      - [be32, 0x002A2050, 0x4BF7F15D]' # bl 0x2211AC: query PEM size
    '      - [be32, 0x002A2090, 0x4BF7F11D]' # bl 0x2211AC: read PEM
)

$destination = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
$file = [IO.File]::Open($destination, [IO.FileMode]::CreateNew)
try {
    $bytes = [Text.Encoding]::ASCII.GetBytes(($lines -join "`n") + "`n")
    $file.Write($bytes, 0, $bytes.Length)
} finally {
    $file.Dispose()
}
