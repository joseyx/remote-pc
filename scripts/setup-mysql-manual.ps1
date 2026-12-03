# Configura MySQL80 en inicio Manual y otorga permisos de inicio/detencion a usuarios interactivos (sin UAC).
# Ejecutar UNA sola vez en PowerShell como Administrador.

$ErrorActionPreference = "Stop"

$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error "Debes ejecutar este script como Administrador (clic derecho en PowerShell -> Ejecutar como administrador)."
    exit 1
}

$serviceName = "MySQL80"

Write-Host "[1/3] Cambiando $serviceName a inicio Manual (demand)..." -ForegroundColor Cyan
sc.exe config $serviceName start= demand
if ($LASTEXITCODE -ne 0) {
    throw "Fallo sc.exe config sobre $serviceName"
}

Write-Host "[2/3] Configurando permisos de inicio/detencion (RPWP) para usuarios interactivos (IU)..." -ForegroundColor Cyan
$currentSddl = (sc.exe sdshow $serviceName | Where-Object { $_ -match '^D:' } | Select-Object -First 1).Trim()
if (-not $currentSddl) {
    throw "No se pudo leer el descriptor SDDL actual de $serviceName"
}

if ($currentSddl -match '\(A;;[^;]*;;;IU\)') {
    $newSddl = $currentSddl -replace '\(A;;[^;]*;;;IU\)', '(A;;CCLCSWRPWPLOCRRC;;;IU)'
} else {
    $newSddl = "$currentSddl(A;;CCLCSWRPWPLOCRRC;;;IU)"
}

sc.exe sdset $serviceName $newSddl
if ($LASTEXITCODE -ne 0) {
    throw "Fallo sc.exe sdset sobre $serviceName"
}

Write-Host "[3/3] Deteniendo $serviceName por ahora (Orbit lo encendera automaticamente cuando se inicie)..." -ForegroundColor Cyan
$svc = Get-Service -Name $serviceName -ErrorAction SilentlyContinue
if ($svc -and $svc.Status -ne 'Stopped') {
    Stop-Service -Name $serviceName -Force
}

Write-Host "Listo: $serviceName quedo en modo Manual y Orbit podra iniciarlo/detenerlo sin pedir UAC." -ForegroundColor Green
