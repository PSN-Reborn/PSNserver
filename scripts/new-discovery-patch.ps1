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
    '    Patch Version: "1.0"'
    '    Notes: "Use Reborn Matching2 and ranking keys with the original VSH signature verifier."'
    '    Patch:'
    '      # VSH XORs each stored key byte with 0x7f before computing HMAC-SHA1.'
)
foreach ($slot in @(@{ Address = 0x684048; Key = $matching }, @{ Address = 0x684030; Key = $ranking })) {
    for ($index = 0; $index -lt 20; $index += 4) {
        $word = ($slot.Key[$index..($index + 3)] | ForEach-Object { '{0:X2}' -f ($_ -bxor 0x7f) }) -join ''
        $lines += ('      - [bd32, 0x{0:X8}, 0x{1}]' -f ($slot.Address + $index), $word)
    }
}

$destination = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
$file = [IO.File]::Open($destination, [IO.FileMode]::CreateNew)
try {
    $bytes = [Text.Encoding]::ASCII.GetBytes(($lines -join "`n") + "`n")
    $file.Write($bytes, 0, $bytes.Length)
} finally {
    $file.Dispose()
}
