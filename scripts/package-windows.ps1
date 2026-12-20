[CmdletBinding()]
param(
    [string] $OutputDir = (Join-Path $PSScriptRoot '..\build\packages'),
    [string] $SourceDir = (Split-Path -Parent $PSScriptRoot),
    [ValidatePattern('^r[0-9]+$')]
    [string] $Revision,
    [string] $MakeNsis = 'makensis.exe'
)

$ErrorActionPreference = 'Stop'
$compiler = (Get-Command -Name $MakeNsis -CommandType Application -ErrorAction Stop).Source
$arguments = @{
    OutputDir = $OutputDir
    MakeNsis = $compiler
}
if ($Revision) { $arguments.Revision = $Revision }
& (Join-Path $SourceDir 'scripts\package-native-windows.ps1') @arguments
