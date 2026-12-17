param(
    [switch]$Installer,
    [switch]$Offline,
    [ValidateSet('amd64')]
    [string]$Architecture = 'amd64',
    [string]$Version,
    [ValidatePattern('^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$')]
    [string]$UpdateRepository = 'zhanggc2019/shengji',
    [string]$Wails = 'wails3',
    [string]$Makensis = 'makensis'
)

$ErrorActionPreference = 'Stop'
# Invoke a native build step and stop before packaging a stale binary if it fails.
function Invoke-BuildTool {
    param([string]$Tool, [string[]]$ToolArgs)
    & $Tool @ToolArgs
    if ($LASTEXITCODE -ne 0) { throw "$Tool failed with exit code $LASTEXITCODE" }
}

$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$output = Join-Path $root 'bin'
$stage = Join-Path $output "windows-$Architecture"
$assets = Join-Path $stage 'build'
if ($Version -eq '') {
    $Version = (Get-Content -Raw -LiteralPath (Join-Path $root 'internal\buildinfo\version.txt')).Trim()
}
if ($Version -cnotmatch '^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$' -or
    ($Version.Split('.') | Where-Object { [int]$_ -gt 65535 })) {
    throw 'Version must contain three Windows version numbers from 0 to 65535.'
}
$buildInfo = 'github.com/zhanggc2019/shengji/internal/buildinfo'
$linker = "-s -w -X ${buildInfo}.releaseVersion=$Version"
$desktopLinker = "$linker -H windowsgui -X ${buildInfo}.UpdateRepository=$UpdateRepository"
if ($Offline) { $desktopLinker += " -X ${buildInfo}.OfflineInstaller=true" }
$desktop = Join-Path $output "Shengji-$Architecture.exe"
$server = Join-Path $output "Shengji-server-$Architecture.exe"
$licensePath = Join-Path $root 'LICENSE'
$copyright = (Get-Content -LiteralPath $licensePath -Encoding UTF8 | Where-Object { $_ -like 'Copyright (c) *' } | Select-Object -First 1)
if (!$copyright) { throw 'Missing project copyright in LICENSE.' }
$flavor = if ($Offline) { '-offline' } else { '' }
$package = Join-Path $output "Shengji-$Architecture$flavor-installer.exe"
$resource = Join-Path $root "cmd\shengji\zz_shengji_windows_$Architecture.syso"
$icon = Join-Path $root 'internal\webui\static\favicon.ico'
if (Test-Path -LiteralPath $resource) { throw "Temporary resource already exists: $resource" }
$previous = @{ CGO_ENABLED = $env:CGO_ENABLED; GOOS = $env:GOOS; GOARCH = $env:GOARCH; GOTOOLCHAIN = $env:GOTOOLCHAIN }
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = $Architecture
$env:GOTOOLCHAIN = 'go1.27.2'
Push-Location -LiteralPath $root
try {
    New-Item -ItemType Directory -Force -Path $output | Out-Null
    Invoke-BuildTool $Wails @('update', 'build-assets', '-dir', $assets, '-name', 'Shengji',
        '-binaryname', 'Shengji', '-productname', '声记', '-productcompany', 'Shengji',
        '-productidentifier', 'io.github.zhanggc2019.shengji', '-productversion', $Version,
        '-productdescription', '声记 · 会议录音与转录', '-productcopyright', $copyright)
    # Complete the version resource so Windows Explorer displays both file and product versions.
    $infoPath = Join-Path $assets 'windows\info.json'
    $info = Get-Content -Raw -LiteralPath $infoPath -Encoding UTF8 | ConvertFrom-Json
    $info.info.'0409'.PSObject.Properties.Remove('Comments')
    $info.fixed | Add-Member -NotePropertyName product_version -NotePropertyValue $Version -Force
    $info.info.'0409' | Add-Member -NotePropertyName FileVersion -NotePropertyValue $Version -Force
    [System.IO.File]::WriteAllText($infoPath, ($info | ConvertTo-Json -Depth 6))
    Invoke-BuildTool $Wails @('generate', 'syso', '-arch', $Architecture,
        '-icon', $icon,
        '-manifest', (Join-Path $assets 'windows\wails.exe.manifest'),
        '-info', $infoPath, '-out', $resource)
    Invoke-BuildTool 'go' @('build', '-tags', 'production', '-trimpath', '-ldflags', $desktopLinker,
        '-o', $desktop, './cmd/shengji')
    Remove-Item -LiteralPath $resource
    Invoke-BuildTool 'go' @('build', '-tags', 'production', '-trimpath', '-ldflags', $linker,
        '-o', $server, './cmd/shengji-server')
    $extraDefines = @()
    if ($Offline) {
        $sherpa = Join-Path $output 'sherpa'
        New-Item -ItemType Directory -Force -Path $sherpa | Out-Null
        $env:CGO_ENABLED = '1'
        Invoke-BuildTool 'go' @('build', '-tags', 'sherpa', '-trimpath', '-ldflags', '-s -w',
            '-o', (Join-Path $sherpa 'Shengji-sherpa.exe'), './cmd/sherpa-asr')
        $env:CGO_ENABLED = '0'
        $nativeModule = go mod download -json github.com/k2-fsa/sherpa-onnx-go-windows | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or !$nativeModule.Dir) { throw 'Sherpa-ONNX dependency was not resolved.' }
        $sherpaLib = Join-Path $nativeModule.Dir 'lib\x86_64-pc-windows-gnu'
        foreach ($dll in @('onnxruntime.dll', 'sherpa-onnx-c-api.dll')) {
            Copy-Item -LiteralPath (Join-Path $sherpaLib $dll) -Destination $sherpa -Force
        }
        Copy-Item -LiteralPath (Join-Path $nativeModule.Dir 'LICENSE') -Destination (Join-Path $sherpa 'Sherpa-ONNX-LICENSE.txt') -Force
        foreach ($notice in @('ONNX-Runtime-LICENSE.txt','ONNX-Runtime-ThirdPartyNotices.txt')) {
            Copy-Item -LiteralPath (Join-Path $PSScriptRoot "licenses\$notice") -Destination $sherpa -Force
        }
        $extraDefines += "/DSHENGJI_SHERPA=$sherpa"
    }
    if ($Installer) {
        $nsis = Join-Path $assets 'windows\nsis'
        Invoke-BuildTool $Wails @('generate', 'webview2bootstrapper', '-dir', $nsis)
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'installer.nsi') -Destination (Join-Path $nsis 'shengji.nsi')
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'upgrade.nsh') -Destination $nsis -Force
        Copy-Item -LiteralPath $licensePath -Destination (Join-Path $nsis 'LICENSE.txt') -Force
        Copy-Item -LiteralPath $icon -Destination (Join-Path $nsis 'shengji.ico')
        Push-Location -LiteralPath $nsis
        try {
            Invoke-BuildTool $Makensis (@('/V2', '/INPUTCHARSET', 'UTF8', "/DARG_WAILS_$($Architecture.ToUpperInvariant())_BINARY=$desktop",
                "/DSHENGJI_INSTALLER=$package") + $extraDefines + @('shengji.nsi'))
        } finally {
            Pop-Location
        }
        Get-Item -LiteralPath $package
    }
    Get-Item -LiteralPath $desktop, $server | Select-Object Name, Length, FullName
} finally {
    if (Test-Path -LiteralPath $resource) { Remove-Item -LiteralPath $resource }
    foreach ($name in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process')
    }
    Pop-Location
}
