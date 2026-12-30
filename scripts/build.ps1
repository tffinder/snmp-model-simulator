param([string]$Version = 'dev')
$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^[A-Za-z0-9._+-]+$') { throw 'Invalid version string' }
$taskRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
Push-Location -LiteralPath $taskRoot
$taskOldGOOS = $env:GOOS
$taskOldGOARCH = $env:GOARCH
$taskOldCGO = $env:CGO_ENABLED
try {
    foreach ($taskDirectory in @('docs','examples')) {
        if (!(Test-Path -LiteralPath $taskDirectory -PathType Container)) { throw "Missing release content directory: $taskDirectory" }
    }
    $taskCommit = (& git rev-parse --short=12 HEAD 2>$null)
    if ($LASTEXITCODE -ne 0 -or !$taskCommit) { $taskCommit = 'unknown' }
    $taskDate = [DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')
    $taskOutput = Join-Path $taskRoot 'dist'
    New-Item -ItemType Directory -Force -Path $taskOutput | Out-Null
    $taskChecksums = @()
    foreach ($taskTarget in @('linux/amd64','linux/arm64','windows/amd64','windows/arm64','darwin/amd64','darwin/arm64')) {
        $taskOS, $taskArch = $taskTarget.Split('/')
        $taskName = "snmpsim_${Version}_${taskOS}_${taskArch}"
        $taskStage = Join-Path ([IO.Path]::GetTempPath()) ('snmpsim-build-' + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $taskStage | Out-Null
        try {
            $taskExecutable = if ($taskOS -eq 'windows') { 'snmpsim.exe' } else { 'snmpsim' }
            $env:CGO_ENABLED = '0'
            $env:GOOS = $taskOS
            $env:GOARCH = $taskArch
            Write-Host "Building $taskTarget"
            & go build -trimpath -ldflags "-s -w -X main.version=$Version -X main.commit=$taskCommit -X main.date=$taskDate" -o (Join-Path $taskStage $taskExecutable) ./cmd/snmpsim
            if ($LASTEXITCODE -ne 0) { throw "Build failed: $taskTarget" }
            Copy-Item -LiteralPath 'README.md','LICENSE' -Destination $taskStage
            Copy-Item -LiteralPath 'docs','examples' -Destination $taskStage -Recurse
            if ($taskOS -eq 'windows') {
                $taskArchive = "$taskName.zip"
                Compress-Archive -Path (Join-Path $taskStage '*') -DestinationPath (Join-Path $taskOutput $taskArchive) -Force
            } else {
                $taskArchive = "$taskName.tar.gz"
                & tar -czf (Join-Path $taskOutput $taskArchive) -C $taskStage .
                if ($LASTEXITCODE -ne 0) { throw "Archive failed: $taskTarget" }
            }
            $taskHash = (Get-FileHash -LiteralPath (Join-Path $taskOutput $taskArchive) -Algorithm SHA256).Hash.ToLowerInvariant()
            $taskChecksums += "$taskHash  $taskArchive"
        } finally {
            $taskResolvedStage = [IO.Path]::GetFullPath($taskStage)
            $taskTempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
            if (!$taskResolvedStage.StartsWith($taskTempRoot, [StringComparison]::OrdinalIgnoreCase) -or [IO.Path]::GetFileName($taskResolvedStage) -notlike 'snmpsim-build-*') { throw 'Unexpected build staging path' }
            Remove-Item -LiteralPath $taskResolvedStage -Recurse -Force
        }
    }
    $taskChecksums | Set-Content -LiteralPath (Join-Path $taskOutput 'SHA256SUMS') -Encoding ascii
    Write-Host "Archives and SHA256SUMS: $taskOutput"
} finally {
    $env:GOOS = $taskOldGOOS
    $env:GOARCH = $taskOldGOARCH
    $env:CGO_ENABLED = $taskOldCGO
    Pop-Location
}
