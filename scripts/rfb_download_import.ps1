# rfb_download_import.ps1
# Baixa e importa todas as partes dos arquivos da Receita Federal (Empresas, Estabelecimentos, Socios)

param(
    [string[]]$Types = @("empresas","estabelecimentos","socios"),
    [int[]]$Parts    = @(0,1,2,3,4,5,6,7,8,9),
    [string]$DbPath  = ".\govdata.db",
    [string]$TmpDir  = "$env:TEMP\rfb_zips",
    [int]$TimeoutSec = 7200
)

# NÃO usar Stop — stderr de executáveis nativos seria tratado como erro
$ErrorActionPreference = "Continue"

$BaseURL = "https://arquivos.receitafederal.gov.br/public.php/webdav/2026-05"
$Token   = "YggdBLfdninEJX9"
$Auth    = "Basic " + [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes("${Token}:"))

$TypeMap = @{
    "empresas"         = "Empresas"
    "estabelecimentos" = "Estabelecimentos"
    "socios"           = "Socios"
}

New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

$RootDir   = Split-Path -Parent $PSScriptRoot
$ImportExe = Join-Path $RootDir "rfb_import.exe"
if (-not (Test-Path $ImportExe)) { Write-Error "rfb_import.exe não encontrado em: $RootDir"; exit 1 }

# Resolver caminho absoluto do banco
if ([System.IO.Path]::IsPathRooted($DbPath)) {
    $AbsDb = $DbPath
} else {
    $AbsDb = Join-Path $RootDir ($DbPath.TrimStart(".\").TrimStart("/"))
}
if (-not (Test-Path $AbsDb)) { $AbsDb = $DbPath }

Write-Host "=== RFB Download + Import ===" -ForegroundColor Cyan
Write-Host "Banco  : $AbsDb"
Write-Host "Tipos  : $($Types -join ', ')"
Write-Host "Partes : $($Parts -join ', ')"
Write-Host ""

$totalStart  = Get-Date
$totalFiles  = 0
$totalErros  = 0

foreach ($tipo in $Types) {
    $nomeBase = $TypeMap[$tipo.ToLower()]
    if (-not $nomeBase) { Write-Warning "Tipo desconhecido: $tipo"; continue }

    foreach ($part in $Parts) {
        $zipName = "${nomeBase}${part}.zip"
        $zipURL  = "$BaseURL/$zipName"
        $zipPath = Join-Path $TmpDir $zipName

        Write-Host "─────────────────────────────────────────" -ForegroundColor DarkGray
        Write-Host "[$(Get-Date -Format 'HH:mm:ss')] $zipName" -ForegroundColor Yellow

        # ── Download ──────────────────────────────────────────────────────────
        if (Test-Path $zipPath) {
            Write-Host "  ZIP já existe localmente, pulando download."
        } else {
            Write-Host "  Baixando de: $zipURL"
            $sw = [Diagnostics.Stopwatch]::StartNew()
            try {
                $req = [System.Net.HttpWebRequest]::Create($zipURL)
                $req.Method           = "GET"
                $req.Headers.Add("Authorization", $Auth)
                $req.UserAgent        = "govdata-rfb-importer/1.0"
                $req.Timeout          = $TimeoutSec * 1000
                $req.ReadWriteTimeout = $TimeoutSec * 1000

                $resp        = $req.GetResponse()
                $totalBytes  = $resp.ContentLength
                $stream      = $resp.GetResponseStream()
                $fs          = [IO.File]::OpenWrite($zipPath)
                $buf         = New-Object byte[] 65536
                $downloaded  = 0
                $lastPct     = -1

                while ($true) {
                    $n = $stream.Read($buf, 0, $buf.Length)
                    if ($n -le 0) { break }
                    $fs.Write($buf, 0, $n)
                    $downloaded += $n
                    if ($totalBytes -gt 0) {
                        $pct = [int]($downloaded * 100 / $totalBytes)
                        if ($pct -ne $lastPct -and $pct % 5 -eq 0) {
                            $mb      = [math]::Round($downloaded / 1MB, 1)
                            $totalMB = [math]::Round($totalBytes / 1MB, 1)
                            Write-Host "  Progresso: $pct% ($mb / $totalMB MB) [$($sw.Elapsed.ToString('mm\:ss'))]" -ForegroundColor DarkCyan
                            $lastPct = $pct
                        }
                    }
                }
                $fs.Close(); $stream.Close(); $resp.Close()
                $sw.Stop()
                $sizeMB = [math]::Round((Get-Item $zipPath).Length / 1MB, 1)
                Write-Host "  Download OK: $sizeMB MB em $($sw.Elapsed.ToString('mm\:ss'))" -ForegroundColor Green
            } catch {
                $totalErros++
                Write-Warning "  ERRO download ${zipName}: $_"
                if (Test-Path $zipPath) { Remove-Item $zipPath -Force }
                continue
            }
        }

        # ── Import ────────────────────────────────────────────────────────────
        Write-Host "  Importando para: $AbsDb"
        $swImp = [Diagnostics.Stopwatch]::StartNew()

        # Redirecionar stderr separadamente para não confundir com erros PowerShell
        $tmpErr = [IO.Path]::GetTempFileName()
        $proc = Start-Process -FilePath $ImportExe `
            -ArgumentList @("-db", $AbsDb, "-file", $zipPath, "-type", $tipo, "-timeout", "3600") `
            -NoNewWindow -Wait -PassThru `
            -RedirectStandardError $tmpErr

        $swImp.Stop()
        $errContent = Get-Content $tmpErr -Raw -ErrorAction SilentlyContinue
        Remove-Item $tmpErr -Force -ErrorAction SilentlyContinue

        if ($proc.ExitCode -eq 0) {
            Write-Host "  Importação OK em $($swImp.Elapsed.ToString('mm\:ss'))" -ForegroundColor Green
            if ($errContent) { Write-Host "  $($errContent.Trim())" -ForegroundColor DarkGray }
            $totalFiles++
        } else {
            $totalErros++
            Write-Warning "  ERRO importação ${zipName} (exit=$($proc.ExitCode))"
            if ($errContent) { Write-Warning "  $($errContent.Trim())" }
        }

        # ── Remover ZIP ───────────────────────────────────────────────────────
        Write-Host "  Removendo ZIP temporário..."
        Remove-Item $zipPath -Force -ErrorAction SilentlyContinue
    }
}

$elapsed = (Get-Date) - $totalStart
Write-Host ""
Write-Host "=== CONCLUÍDO ===" -ForegroundColor Cyan
Write-Host "Arquivos importados : $totalFiles"
Write-Host "Erros               : $totalErros"
Write-Host "Tempo total         : $($elapsed.ToString('hh\:mm\:ss'))"
