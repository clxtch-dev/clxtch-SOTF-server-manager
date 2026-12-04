# Copyright (c) 2026 clxtch.dev
#Requires -Version 5.1
[CmdletBinding()]
param([string]$OutputDirectory = (Join-Path $PSScriptRoot 'bin'))
$ErrorActionPreference = 'Stop'
$go = (Get-Command go.exe -ErrorAction Stop).Source
$original = @{}
foreach ($name in 'GOOS','GOARCH','CGO_ENABLED') {
    $original[$name] = [Environment]::GetEnvironmentVariable($name,'Process')
}
[void](New-Item -ItemType Directory -Path $OutputDirectory -Force)
$outputPath = (Resolve-Path -LiteralPath $OutputDirectory).Path
Push-Location $PSScriptRoot
try {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $versionLine = Select-String -LiteralPath manager.go -Pattern '^const version = "([0-9.]+)"$'
    if (!$versionLine) { throw 'Version not found in manager.go.' }
    $name = 'clxtch-sotf-manager-' + $versionLine.Matches[0].Groups[1].Value + '-windows-x64'
    $bundle = Join-Path $outputPath $name
    [void](New-Item -ItemType Directory -Path $bundle -Force)
    & $go build -trimpath -ldflags '-s -w -H=windowsgui -X=main.desktopBuild=true' -o (Join-Path $bundle 'clxtch-sotf-manager.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'Windows app build failed.' }
    & $go build -trimpath -ldflags '-s -w' -o (Join-Path $bundle 'clxtch-sotf-host.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'Windows host build failed.' }
    Copy-Item -LiteralPath 'Start-SOTF-Manager.cmd','README.md','LICENSE' -Destination $bundle -Force
    $licenses = Join-Path $bundle 'third-party-licenses'
    [void](New-Item -ItemType Directory -Path $licenses -Force)
    foreach ($module in 'github.com/jchv/go-webview2','github.com/jchv/go-winloader','golang.org/x/sys') {
        $moduleDir = & $go list -m -f '{{.Dir}}' $module
        if ($LASTEXITCODE -ne 0 -or !$moduleDir) { throw "Module license source unavailable for $module." }
        $licenseName = ($module.Replace('/', '-') + '-LICENSE.txt')
        $moduleLicense = Join-Path $moduleDir 'LICENSE'
        if (!(Test-Path -LiteralPath $moduleLicense)) { $moduleLicense = Join-Path $moduleDir 'LICENSE.md' }
        Copy-Item -LiteralPath $moduleLicense -Destination (Join-Path $licenses $licenseName) -Force
        $patents = Join-Path $moduleDir 'PATENTS'
        if (Test-Path -LiteralPath $patents) {
            Copy-Item -LiteralPath $patents -Destination (Join-Path $licenses ($module.Replace('/', '-') + '-PATENTS.txt')) -Force
        }
    }
    $webviewDir = & $go list -m -f '{{.Dir}}' github.com/jchv/go-webview2
    if ($LASTEXITCODE -ne 0 -or !$webviewDir) { throw 'WebView2 loader license source unavailable.' }
    Copy-Item -LiteralPath (Join-Path $webviewDir 'webviewloader/sdk/LICENSE.txt') -Destination (Join-Path $licenses 'Microsoft-WebView2Loader-LICENSE.txt') -Force
    Copy-Item -LiteralPath 'licenses/Go-LICENSE.txt' -Destination $licenses -Force
    $archive = Join-Path $outputPath "$name.zip"
    Compress-Archive -LiteralPath $bundle -DestinationPath $archive -CompressionLevel Optimal -Force
    Write-Output $archive
} finally {
    Pop-Location
    foreach ($name in $original.Keys) { [Environment]::SetEnvironmentVariable($name,$original[$name],'Process') }
}
