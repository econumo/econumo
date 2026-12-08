# THROWAWAY spike (store packaging design, spike 2): does Econumo.exe work as a
# full-trust MSIX, where does its data go, and do the CLI and the MCP relay work
# through the execution alias? It reports; it does not fail on a finding.
param([string]$Exe = "exe\Econumo.exe")

$ErrorActionPreference = 'Continue'
$out = "$PWD\spike-out"
New-Item -ItemType Directory -Force $out | Out-Null
function Section($t) { Write-Host "`n===== $t =====" }

$real = "$env:LOCALAPPDATA\Econumo"
function PackageDirs {
    $pkg = Get-AppxPackage Econumo.Spike
    if (-not $pkg) { return @() }
    $root = "$env:LOCALAPPDATA\Packages\$($pkg.PackageFamilyName)"
    return @("$root\LocalCache\Local\Econumo", "$root\LocalState\Econumo")
}
function ShowDirs {
    foreach ($d in @($real) + (PackageDirs)) {
        if (Test-Path $d) { Write-Host "EXISTS: $d"; Get-ChildItem $d | Format-Table Name, Length -AutoSize | Out-String | Write-Host }
        else { Write-Host "absent: $d" }
    }
}
function FindListening {
    foreach ($d in @($real) + (PackageDirs)) { if (Test-Path "$d\listening") { return "$d\listening" } }
    return $null
}
function Shot($name) {
    Add-Type -AssemblyName System.Windows.Forms, System.Drawing
    $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
    $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
    $bmp.Save("$out\$name.png", [System.Drawing.Imaging.ImageFormat]::Png)
    $g.Dispose(); $bmp.Dispose()
}

Section "tools"
$kits = "${env:ProgramFiles(x86)}\Windows Kits\10\bin"
$makeappx = Get-ChildItem $kits -Recurse -Filter makeappx.exe | Where-Object FullName -match '\\x64\\' | Sort-Object FullName -Descending | Select-Object -First 1
$signtool = Get-ChildItem $kits -Recurse -Filter signtool.exe | Where-Object FullName -match '\\x64\\' | Sort-Object FullName -Descending | Select-Object -First 1
Write-Host "makeappx: $($makeappx.FullName)`nsigntool: $($signtool.FullName)"
[System.Environment]::OSVersion.Version | Out-String | Write-Host

function BuildPackage($version) {
    $layout = "$PWD\layout-$version"
    Remove-Item $layout -Recurse -Force -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force "$layout\Assets" | Out-Null
    Copy-Item $Exe "$layout\Econumo.exe"
    (Get-Content deploy\desktop\spike\AppxManifest.xml -Raw).Replace('__VERSION__', $version) | Set-Content "$layout\AppxManifest.xml" -Encoding utf8
    Add-Type -AssemblyName System.Drawing
    foreach ($logo in @(@('StoreLogo', 50), @('Square150x150Logo', 150), @('Square44x44Logo', 44))) {
        $bmp = New-Object System.Drawing.Bitmap $logo[1], $logo[1]
        $g = [System.Drawing.Graphics]::FromImage($bmp); $g.Clear([System.Drawing.Color]::SeaGreen); $g.Dispose()
        $bmp.Save("$layout\Assets\$($logo[0]).png", [System.Drawing.Imaging.ImageFormat]::Png); $bmp.Dispose()
    }
    $msix = "$PWD\Econumo-$version.msix"
    & $makeappx.FullName pack /o /d $layout /p $msix | Select-Object -Last 3 | Write-Host
    & $signtool.FullName sign /fd SHA256 /sha1 $script:thumb $msix | Select-Object -Last 3 | Write-Host
    return $msix
}

Section "throwaway certificate, trusted on this runner"
$cert = New-SelfSignedCertificate -Type Custom -Subject "CN=EconumoSpike" -KeyUsage DigitalSignature -FriendlyName "Econumo spike" `
    -CertStoreLocation Cert:\CurrentUser\My -TextExtension @("2.5.29.37={text}1.3.6.1.5.5.7.3.3", "2.5.29.19={text}")
$script:thumb = $cert.Thumbprint
Export-Certificate -Cert $cert -FilePath "$PWD\spike.cer" | Out-Null
Import-Certificate -FilePath "$PWD\spike.cer" -CertStoreLocation Cert:\LocalMachine\TrustedPeople | Out-Null

function RunScenario($name, $version) {
    Section "[$name] build and install $version"
    $msix = BuildPackage $version
    Add-AppxPackage -Path $msix
    $pkg = Get-AppxPackage Econumo.Spike
    $pkg | Format-List Name, Version, PackageFamilyName, InstallLocation, SignatureKind | Out-String | Write-Host
    if (-not $pkg) { Write-Host "INSTALL FAILED"; return }
    $pfn = $pkg.PackageFamilyName
    $alias = "$env:LOCALAPPDATA\Microsoft\WindowsApps\econumo.exe"
    $aliasPfn = "$env:LOCALAPPDATA\Microsoft\WindowsApps\$pfn\econumo.exe"
    Write-Host "alias exists: $(Test-Path $alias); per-package alias exists: $(Test-Path $aliasPfn)"

    Section "[$name] launch from the Start menu entry"
    Start-Process "shell:AppsFolder\$pfn!Econumo"
    $listening = $null
    $deadline = (Get-Date).AddSeconds(120)
    while (-not $listening -and (Get-Date) -lt $deadline) { $listening = FindListening; Start-Sleep -Milliseconds 500 }
    Write-Host "listening file: $listening"
    Get-Process Econumo -ErrorAction SilentlyContinue | Format-Table Id, Path -AutoSize | Out-String | Write-Host
    ShowDirs
    if ($listening) {
        $port = (Get-Content $listening).Trim()
        Section "[$name] health from an unpackaged client"
        try { $h = Invoke-WebRequest "http://127.0.0.1:$port/health" -UseBasicParsing; Write-Host "health: $($h.StatusCode) $($h.Content)" } catch { Write-Host "health FAILED: $_" }
    }
    Start-Sleep -Seconds 20
    Shot "window-$name"

    Section "[$name] CLI through the alias"
    $v = (& $aliasPfn version 2>&1 | Out-String).Trim(); Write-Host "version (piped): '$v' exit $LASTEXITCODE"
    & $aliasPfn version > "$out\version-$name.txt" 2>&1; Write-Host "version (redirected to a file): '$((Get-Content "$out\version-$name.txt" -Raw))' exit $LASTEXITCODE"
    $c = (& $aliasPfn user:create "Spike" "spike-$name@example.test" "spike-secret-12345" 2>&1 | Out-String).Trim(); Write-Host "user:create: '$c' exit $LASTEXITCODE"
    $c = (& $aliasPfn user:change-password "spike-$name@example.test" "another-secret-12345" 2>&1 | Out-String).Trim(); Write-Host "user:change-password: '$c' exit $LASTEXITCODE"
    $c = (& $aliasPfn user:show "spike-$name@example.test" 2>&1 | Out-String).Trim(); Write-Host "user:show: '$c' exit $LASTEXITCODE"
    $c = (& $alias version 2>&1 | Out-String).Trim(); Write-Host "bare alias version: '$c' exit $LASTEXITCODE"

    Section "[$name] MCP relay through the alias, over pipes"
    $env:ECONUMO_TOKEN = 'eco_pat_not-a-real-token'
    $r = ('{"jsonrpc":"2.0","id":1,"method":"ping"}' | & $aliasPfn mcp 2>&1 | Out-String).Trim(); Write-Host "relay while running: '$r' exit $LASTEXITCODE"

    Section "[$name] second launch"
    $second = Start-Process $aliasPfn -PassThru
    if ($second.WaitForExit(15000)) { Write-Host "second launch exited $($second.ExitCode)" } else { Write-Host "second launch did NOT exit" }

    Section "[$name] quit"
    $app = Get-Process Econumo -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
    if ($app) { [void]$app.CloseMainWindow(); if ($app.WaitForExit(30000)) { Write-Host "exit code: $($app.ExitCode)" } else { Write-Host "did NOT quit"; Stop-Process -Name Econumo -Force } }
    else { Write-Host "no window found"; Stop-Process -Name Econumo -Force -ErrorAction SilentlyContinue }
    ShowDirs
    $r = ('{"jsonrpc":"2.0","id":1,"method":"ping"}' | & $aliasPfn mcp 2>&1 | Out-String).Trim(); Write-Host "relay after quit: '$r' exit $LASTEXITCODE"
    foreach ($d in PackageDirs) { Copy-Item "$d\logs\*" $out -ErrorAction SilentlyContinue }
}

function Uninstall($name) {
    Section "[$name] uninstall"
    $dirs = PackageDirs
    Get-AppxPackage Econumo.Spike | Remove-AppxPackage
    Start-Sleep -Seconds 5
    foreach ($d in $dirs) { Write-Host "after uninstall, $d exists: $(Test-Path $d)" }
    Write-Host "after uninstall, $real exists: $(Test-Path $real)"
    if (Test-Path $real) { Get-ChildItem $real | Format-Table Name, Length -AutoSize | Out-String | Write-Host }
}

Remove-Item $real -Recurse -Force -ErrorAction SilentlyContinue
RunScenario "clean" "1.0.0.0"

Section "[clean] update to a second package version, data must survive"
$msix2 = BuildPackage "1.0.1.0"
Add-AppxPackage -Path $msix2
Get-AppxPackage Econumo.Spike | Format-List Version | Out-String | Write-Host
ShowDirs
Uninstall "clean"

Section "a direct install's folder exists first"
New-Item -ItemType Directory -Force $real | Out-Null
Set-Content "$real\marker.txt" "a direct install's data"
RunScenario "beside-direct" "1.0.2.0"
Uninstall "beside-direct"
exit 0
