[CmdletBinding()]
param(
    [ValidatePattern('^r[0-9]+$')]
    [string] $Revision,
    [string] $OutputDir = (Join-Path $PSScriptRoot '..\build\packages'),
    [string] $MakeNsis
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$name = 'cloudy-rs-native-desktop'
if ($Revision) { $name += "-$Revision" }
$output = [IO.Directory]::CreateDirectory($OutputDir).FullName
$archive = Join-Path $output "$name.zip"
if (Test-Path -LiteralPath $archive) { throw "已有同名压缩包，请更换 -Revision 或 -OutputDir。$archive" }
$setup = Join-Path $output "$name-setup.exe"
if ($MakeNsis -and (Test-Path -LiteralPath $setup)) { throw "Installer already exists: $setup" }

Push-Location -LiteralPath $root
try {
    # Cargo reports the actual output paths, including when using CARGO_TARGET_DIR.
    $messages = cargo build --locked --release -p cloudy-desktop -p cloudy-playback --message-format json-render-diagnostics
    if ($LASTEXITCODE -ne 0) { throw "Rust build failed ($LASTEXITCODE)" }
    $binaries = @{}
    foreach ($line in $messages) {
        $event = $line | ConvertFrom-Json
        if ($event.reason -eq 'compiler-artifact' -and $event.executable) {
            $binaries[$event.target.name] = $event.executable
        }
    }
    $stage = Join-Path $root ('build\stage\' + [Guid]::NewGuid().ToString('N'))
    $fonts = [IO.Directory]::CreateDirectory((Join-Path $stage 'fonts')).FullName
    foreach ($program in @('cloudy-desktop','cloudy-playback')) {
        $source = $binaries[$program]
        if (!$source -or [IO.Path]::GetExtension($source) -ne '.exe') { throw "Missing $program.exe" }
        Copy-Item -LiteralPath $source -Destination $stage
    }
    Copy-Item -LiteralPath 'LICENSE','resources\icon.png' -Destination $stage
    Copy-Item -LiteralPath 'resources\fonts\LXGWWenKai-Regular.ttf','resources\fonts\LXGWWenKai-Medium.ttf','resources\fonts\OFL.txt' -Destination $fonts
    if ($MakeNsis) {
        $version = (Get-Item -LiteralPath $binaries['cloudy-desktop']).VersionInfo.ProductVersion
        if ($version -notmatch '^\d+\.\d+\.\d+$') { throw "Invalid application version: $version" }
        $tempSetup = "$stage.exe"
        & $MakeNsis /V2 "/DSTAGE=$stage" "/DVERSION=$version" "/DSETUP=$tempSetup" 'scripts\cloudy-rs.nsi'
        if ($LASTEXITCODE -ne 0) { throw "NSIS failed ($LASTEXITCODE)" }
        [IO.File]::Copy($tempSetup,$setup,$false)
        Get-FileHash -LiteralPath $setup -Algorithm SHA256
    }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::CreateFromDirectory($stage,$archive)
    Get-FileHash -LiteralPath $archive -Algorithm SHA256
} finally {
    Pop-Location
}
