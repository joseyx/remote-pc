# Orbit - Compila los binarios de Windows en server\: orbit.exe, remotepc-server.exe y orbitw.exe.
#
# Antes de compilar genera los recursos de Windows (icono, manifest e informacion de version) con
# go-winres. Sin ellos el ejecutable no dice quien lo publica ni que version es, y Windows Defender
# lo trata con mas sospecha (lo ha llegado a poner en cuarentena como Trojan:Win32/Bearfoos.A!ml).
#
# Uso: .\scripts\build-windows.ps1 [-Version 1.2.3]
#      Sin -Version toma la de server\cmd\server\main.go.

param(
    [string]$Version
)

$ErrorActionPreference = "Stop"

$rootDir = Split-Path -Parent $PSScriptRoot
$serverDir = Join-Path $rootDir "server"
$winres = "github.com/tc-hib/go-winres@v0.3.3"

if (-not $Version) {
    $mainGo = Join-Path $serverDir "cmd\server\main.go"
    $match = Select-String -Path $mainGo -Pattern 'var Version = "([^"]+)"'
    if (-not $match) {
        throw "No se encontro 'var Version' en $mainGo"
    }
    $Version = $match.Matches[0].Groups[1].Value
}
$Version = $Version.TrimStart("v")

Push-Location $serverDir
try {
    # 1. Recursos de Windows: los .syso se generan en cada build y no se versionan
    foreach ($pkg in @("cmd\server", "cmd\orbitw")) {
        Push-Location $pkg
        try {
            & go run $winres make --in winres/winres.json --out rsrc --arch amd64 --product-version $Version --file-version $Version
            if ($LASTEXITCODE -ne 0) {
                throw "go-winres fallo al generar los recursos de $pkg"
            }
        } finally {
            Pop-Location
        }
    }

    # 2. orbit.exe y su copia retrocompatible remotepc-server.exe
    & go build "-ldflags=-s -w -X main.Version=$Version" -o orbit.exe ./cmd/server
    if ($LASTEXITCODE -ne 0) {
        throw "Error al compilar orbit.exe"
    }
    Copy-Item orbit.exe remotepc-server.exe -Force

    # 3. orbitw.exe: subsistema GUI, para que el autoarranque no abra ninguna ventana
    & go build "-ldflags=-s -w -H=windowsgui" -o orbitw.exe ./cmd/orbitw
    if ($LASTEXITCODE -ne 0) {
        throw "Error al compilar orbitw.exe"
    }
} finally {
    Pop-Location
}

Write-Host "      [OK] orbit.exe, remotepc-server.exe y orbitw.exe v$Version compilados en $serverDir" -ForegroundColor Green
