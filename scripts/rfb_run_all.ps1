# rfb_run_all.ps1 — chama rfb_download_import.ps1 arquivo por arquivo (sem array via subshell)
# Uso: .\scripts\rfb_run_all.ps1

$ErrorActionPreference = "Continue"

$root    = Split-Path -Parent $PSScriptRoot
$script  = Join-Path $root "scripts\rfb_download_import.ps1"
$db      = Join-Path $root "govdata.db"
$tmpDir  = "$env:TEMP\rfb_zips"
$logFile = Join-Path $root "govdata\data\raw\rfb\import-full2.log"

# Arquivos ainda pendentes:
# Estabelecimentos: partes 2–9  (0 e 1 já importados)
# Empresas:         partes 1–9  (0 já importada)
$tasks = @(
    @{ type="estabelecimentos"; part=2  }
    @{ type="estabelecimentos"; part=3  }
    @{ type="estabelecimentos"; part=4  }
    @{ type="estabelecimentos"; part=5  }
    @{ type="estabelecimentos"; part=6  }
    @{ type="estabelecimentos"; part=7  }
    @{ type="estabelecimentos"; part=8  }
    @{ type="estabelecimentos"; part=9  }
    @{ type="empresas";         part=1  }
    @{ type="empresas";         part=2  }
    @{ type="empresas";         part=3  }
    @{ type="empresas";         part=4  }
    @{ type="empresas";         part=5  }
    @{ type="empresas";         part=6  }
    @{ type="empresas";         part=7  }
    @{ type="empresas";         part=8  }
    @{ type="empresas";         part=9  }
)

$total   = $tasks.Count
$done    = 0
$errors  = 0
$start   = Get-Date

Write-Host "=== RFB FULL IMPORT — $total arquivos pendentes ===" -ForegroundColor Cyan
Write-Host "Banco  : $db"
Write-Host "Log    : $logFile"
Write-Host ""

foreach ($task in $tasks) {
    $tipo = $task.type
    $part = $task.part
    $idx  = $done + $errors + 1

    $msg = "[$idx/$total] $(Get-Date -Format 'HH:mm:ss') — $tipo parte $part"
    Write-Host $msg -ForegroundColor Yellow
    Add-Content $logFile $msg

    & powershell -ExecutionPolicy Bypass -File $script `
        -Types $tipo `
        -Parts $part `
        -DbPath $db `
        -TmpDir $tmpDir `
        -TimeoutSec 7200 | Tee-Object -FilePath $logFile -Append

    if ($LASTEXITCODE -eq 0) { $done++ } else { $errors++ }

    $elapsed = (Get-Date) - $start
    $perFile = $elapsed.TotalMinutes / ($done + $errors)
    $remaining = ($total - $done - $errors) * $perFile
    $eta = (Get-Date).AddMinutes($remaining)
    $summary = "  Concluídos: $done | Erros: $errors | ETA: $($eta.ToString('HH:mm'))"
    Write-Host $summary -ForegroundColor Cyan
    Add-Content $logFile $summary
}

$elapsed = (Get-Date) - $start
Write-Host ""
Write-Host "=== FIM — importados=$done erros=$errors tempo=$($elapsed.ToString('hh\:mm\:ss')) ===" -ForegroundColor Green

