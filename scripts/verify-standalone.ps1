# Build from a source archive that contains only Rust, fixtures and redistributable assets.
[CmdletBinding()]
param(
    [string] $OutputDir = (Join-Path $PSScriptRoot '..\build\verified'),
    [string] $MakeNsis,
    [switch] $Offline
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$output = [IO.Directory]::CreateDirectory($OutputDir).FullName
$archive = Join-Path $output 'cloudy-rs-source.zip'
$bundle = Join-Path $output 'cloudy-rs-native-desktop.zip'
foreach ($file in @($archive,$bundle)) {
    if (Test-Path -LiteralPath $file) { throw "Choose another -OutputDir. File exists: $file" }
}
$scratch = Join-Path $root ('build\verify\' + [Guid]::NewGuid().ToString('N'))
$source = [IO.Directory]::CreateDirectory((Join-Path $scratch 'source')).FullName
$unpacked = Join-Path $scratch 'standalone'
$portable = Join-Path $scratch 'portable'
foreach ($path in @('src','crates','tests\fixtures','resources\fonts','resources\windows','resources\linux',
                    'resources\icon.png','LICENSE','Cargo.toml','Cargo.lock','README.md',
                    'scripts\package-windows.ps1','scripts\package-native-windows.ps1',
                    'scripts\cloudy-rs.nsi','scripts\package-linux.sh','scripts\verify-standalone.ps1')) {
    $destination = Join-Path $source $path
    $null = [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($destination))
    Copy-Item -LiteralPath (Join-Path $root $path) -Destination $destination -Recurse
}
$unexpected = Get-ChildItem -LiteralPath $source -Recurse -File -Force |
    Where-Object { $_.Name -match '(\.go$|^go\.(sum|mod|work)$|mygo|\.exe$|\.dll$|\.pdb$)' }
if ($unexpected) { throw "Unexpected source file: $($unexpected.FullName)" }
Add-Type -AssemblyName System.IO.Compression.FileSystem
[IO.Compression.ZipFile]::CreateFromDirectory($source,$archive)
[IO.Compression.ZipFile]::ExtractToDirectory($archive,$unpacked)

$previous = @{}
foreach ($key in @('PATH','GOPATH','GOROOT','GOWORK','CARGO_TARGET_DIR','CARGO_NET_OFFLINE')) {
    $previous[$key] = [Environment]::GetEnvironmentVariable($key,'Process')
}
Push-Location -LiteralPath $unpacked
try {
    $env:PATH = ($env:PATH -split ';' | Where-Object {
        $_ -and !(Test-Path -LiteralPath (Join-Path $_.Trim('"') 'go.exe')) -and
        !(Test-Path -LiteralPath (Join-Path $_.Trim('"') 'mygo.exe'))
    }) -join ';'
    $env:GOROOT = $env:GOPATH = $env:GOWORK = $null
    if (Get-Command go.exe,mygo.exe -CommandType Application -ErrorAction SilentlyContinue) {
        throw 'Go or MyGo still available'
    }
    if ($Offline) { $env:CARGO_NET_OFFLINE = 'true' }
    $env:CARGO_TARGET_DIR = Join-Path $scratch 'target'
    # Run optimized tests to reuse release dependencies in the portable build.
    cargo test --locked --release --workspace
    if ($LASTEXITCODE) { throw 'Workspace tests failed' }
    & .\scripts\package-native-windows.ps1 -OutputDir $output -MakeNsis $MakeNsis
    [IO.Compression.ZipFile]::ExtractToDirectory($bundle,$portable)
    if (Get-ChildItem -LiteralPath $portable -Recurse -File -Filter '*.dll') { throw 'Unexpected DLL' }
    $tracks = Get-ChildItem -LiteralPath 'tests\fixtures\player' -File
    $sample = (Resolve-Path -LiteralPath 'tests\fixtures\local\tagged.m4a').Path
    Set-Location -LiteralPath $portable
    & .\cloudy-playback.exe --check @($tracks.FullName)
    if ($LASTEXITCODE) { throw 'Portable audio check failed' }
    foreach ($theme in @('dark','light')) {
        $capture = Join-Path $output "$theme.bmp"
        & .\cloudy-desktop.exe --isolated --capture $capture --theme $theme --at 1.5 --page nowplaying $sample | Out-Null
        if ($LASTEXITCODE -or (Get-Item -LiteralPath $capture).Length -lt 1000) { throw 'Capture failed' }
    }
    Get-FileHash -LiteralPath $archive -Algorithm SHA256
} finally {
    Pop-Location
    foreach ($key in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($key,$previous[$key],'Process')
    }
}
