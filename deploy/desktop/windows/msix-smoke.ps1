# Smoke test of the Microsoft Store package beside a direct install, for a
# GitHub Windows runner only: it creates and deletes %LOCALAPPDATA%\Econumo and
# the package's data folder, trusts a throwaway certificate machine-wide and
# installs and removes the package. It stops only processes it started, signs
# COPIES of the packages (the unsigned originals are what Partner Center gets)
# and throws at the first check that does not hold.
#
# -Msix          the unsigned package msix.ps1 packed
# -UpgradeMsix   the same build packed one patch version higher
# -DirectExe     an unpackaged direct-channel Econumo.exe
# -Version, -VersionRef, -Channel, -ProductAnalytics (true|false) and
# -DesktopExecutable are what /econumo-config.js must serve; {family} in
# -DesktopExecutable stands for the installed package family name and
# environment variables in it (%LOCALAPPDATA%) are expanded.
param(
    [Parameter(Mandatory)][string]$Msix,
    [Parameter(Mandatory)][string]$UpgradeMsix,
    [Parameter(Mandatory)][string]$DirectExe,
    [Parameter(Mandatory)][string]$Version,
    [Parameter(Mandatory)][string]$VersionRef,
    [Parameter(Mandatory)][string]$Channel,
    [Parameter(Mandatory)][ValidateSet('true', 'false')][string]$ProductAnalytics,
    [Parameter(Mandatory)][string]$DesktopExecutable,
    [string]$Out = (Join-Path $PWD 'msix-smoke')
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

if ($env:GITHUB_ACTIONS -ne 'true') {
    [Console]::Error.WriteLine("msix-smoke.ps1 runs only on GitHub Actions (it creates and deletes data folders)")
    exit 2
}

New-Item -ItemType Directory -Force $Out | Out-Null
$work = Join-Path ([System.IO.Path]::GetTempPath()) ("econumo-msix-smoke-" + [guid]::NewGuid())
New-Item -ItemType Directory -Force $work | Out-Null
Start-Transcript -Path (Join-Path $Out 'transcript.txt') | Out-Null

$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..\..')).Path
$real = Join-Path $env:LOCALAPPDATA 'Econumo'
$started = [System.Collections.Generic.List[System.Diagnostics.Process]]::new()
$fakeToken = 'eco_pat_smoke-not-a-real-token'
$ping = '{"jsonrpc":"2.0","id":1,"method":"ping"}'
$password = 'smoke-secret-12345'
$storeClass = 'EconumoStoreWindow'
$directClass = 'EconumoWindow'
$certThumb = $null
$identityName = $null

function Section($title) { Write-Host "`n===== $title =====" }
function Pass($what) { Write-Host "PASS: $what" }
function Check([bool]$ok, [string]$what) {
    if (-not $ok) { throw "msix smoke: $what" }
    Pass $what
}

# Its parameter names are unusual on purpose: the condition runs in a child
# scope and must see the caller's $What, $Process and the like.
function Wait-Until([scriptblock]$UntilCondition, [int]$UntilSeconds, [string]$UntilMessage) {
    $deadline = (Get-Date).AddSeconds($UntilSeconds)
    while (-not (& $UntilCondition)) {
        if ((Get-Date) -gt $deadline) { throw "msix smoke: $UntilMessage (waited $UntilSeconds s)" }
        Start-Sleep -Milliseconds 500
    }
}

function Track([System.Diagnostics.Process]$Process) {
    # Caching the handle keeps ExitCode readable after the process is gone.
    $null = $Process.Handle
    $started.Add($Process)
    return $Process
}

# Runs a CLI command through pipes (the exe is a GUI program, so `&` would not
# wait for it) and returns its exit code and combined output.
function Invoke-Cli([string]$Exe, [string[]]$Arguments, [string]$InputText = '', [int]$Seconds = 120) {
    $psi = [System.Diagnostics.ProcessStartInfo]::new($Exe)
    foreach ($a in $Arguments) { $psi.ArgumentList.Add($a) }
    $psi.UseShellExecute = $false
    $psi.RedirectStandardInput = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $p = Track ([System.Diagnostics.Process]::Start($psi))
    $stdout = $p.StandardOutput.ReadToEndAsync()
    $stderr = $p.StandardError.ReadToEndAsync()
    if ($InputText) { $p.StandardInput.WriteLine($InputText) }
    $p.StandardInput.Close()
    if (-not $p.WaitForExit($Seconds * 1000)) {
        $p.Kill()
        throw "msix smoke: '$($Arguments[0])' did not exit within $Seconds s"
    }
    $p.WaitForExit()
    $text = ($stdout.Result + $stderr.Result).Trim()
    Write-Host "  $([System.IO.Path]::GetFileName($Exe)) $($Arguments[0]) -> exit $($p.ExitCode): $text"
    return [pscustomobject]@{ Code = $p.ExitCode; Out = $text }
}

function Read-Port([string]$Dir) { (Get-Content -LiteralPath (Join-Path $Dir 'listening') -Raw).Trim() }

function Wait-Listening([string]$Dir, [System.Diagnostics.Process]$Process, [string]$What) {
    $listening = Join-Path $Dir 'listening'
    Wait-Until {
        if ($Process -and $Process.HasExited) { throw "msix smoke: $What exited early with $($Process.ExitCode)" }
        Test-Path -LiteralPath $listening
    } 120 "no listening file for $What in $Dir"
    Pass "$What listens ($listening)"
    return Read-Port $Dir
}

# A first launch with no saved location shows the location chooser and starts
# no server; these checks need the local app, as an install from before the
# chooser gets.
function Seed-Local([string]$Dir) {
    New-Item -ItemType Directory -Force $Dir | Out-Null
    [IO.File]::WriteAllText((Join-Path $Dir 'location.json'), '{"location":"local"}')
}

function Assert-Health([string]$Port, [string]$What) {
    $health = Invoke-WebRequest "http://127.0.0.1:$Port/health" -UseBasicParsing
    Check ($health.StatusCode -eq 200) "$What /health is 200 ($($health.Content))"
}

function Start-Direct {
    $n = $started.Count
    $p = Start-Process -FilePath $DirectExe -PassThru -RedirectStandardOutput (Join-Path $Out "direct-stdout-$n.txt") -RedirectStandardError (Join-Path $Out "direct-stderr-$n.txt")
    return Track $p
}

function Find-StoreProcess([string]$InstallLocation) {
    Get-Process Econumo -ErrorAction SilentlyContinue | Where-Object {
        $_.Path -and $_.Path.StartsWith($InstallLocation + '\', [System.StringComparison]::OrdinalIgnoreCase)
    }
}

function Start-Store($Pkg) {
    $before = @(Find-StoreProcess $Pkg.InstallLocation | ForEach-Object Id)
    Start-Process "shell:AppsFolder\$($Pkg.PackageFamilyName)!Econumo"
    $script:found = $null
    Wait-Until {
        $script:found = Find-StoreProcess $Pkg.InstallLocation | Where-Object { $before -notcontains $_.Id } | Select-Object -First 1
        [bool]$script:found
    } 60 "the Store app did not start from its Start menu entry"
    $p = Track $script:found
    Pass "the Store app started from the Start menu (pid $($p.Id), $($p.Path))"
    return $p
}

function Close-App([System.Diagnostics.Process]$Process, [string]$Dir, [string]$What) {
    $Process.Refresh()
    Wait-Until { $Process.Refresh(); $Process.MainWindowHandle -ne 0 } 60 "$What has no main window"
    [void]$Process.CloseMainWindow()
    if (-not $Process.WaitForExit(30000)) { throw "msix smoke: $What did not quit within 30 s of closing its window" }
    Check ($Process.ExitCode -eq 0) "$What quit with exit code 0 (got $($Process.ExitCode))"
    Check (-not (Test-Path -LiteralPath (Join-Path $Dir 'listening'))) "$What removed its listening file"
}

function Second-Launch([string]$Exe, [System.Diagnostics.Process]$First, [string]$What) {
    $second = Track (Start-Process -FilePath $Exe -PassThru)
    if (-not $second.WaitForExit(15000)) { throw "msix smoke: the second launch of $What did not exit within 15 s" }
    Check ($second.ExitCode -eq 0) "the second launch of $What exited 0 (got $($second.ExitCode))"
    Check (-not $First.HasExited) "the first copy of $What is still running"
}

# A window's WebView2 processes outlive it by a few seconds: they still hold
# files in its data folder and, for the Store app, keep the package in use, so
# an update refuses to start. $InstallLocation is empty for the direct app.
function Wait-Idle([string]$DataDir, [string]$InstallLocation, [string]$What) {
    $script:busy = @()
    $deadline = (Get-Date).AddSeconds(60)
    while ($true) {
        $script:busy = @(Get-CimInstance Win32_Process | Where-Object {
                ($InstallLocation -and $_.ExecutablePath -and $_.ExecutablePath.StartsWith($InstallLocation + '\', [System.StringComparison]::OrdinalIgnoreCase)) -or
                ($_.CommandLine -and $_.CommandLine.IndexOf($DataDir, [System.StringComparison]::OrdinalIgnoreCase) -ge 0)
            })
        foreach ($b in $script:busy) { Write-Host "  still running for $($What): $($b.ProcessId) $($b.Name)" }
        if ($script:busy.Count -eq 0) { break }
        if ((Get-Date) -gt $deadline) {
            $script:busy | Format-Table ProcessId, Name, ExecutablePath -AutoSize | Out-String | Write-Host
            throw "msix smoke: processes of $What still run 60 s after its window closed"
        }
        Start-Sleep -Milliseconds 500
    }
    Pass "no process of $What is left"
}

function Get-Hash([string]$Path) { (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash }

# Every file under $Dir with its SHA-256, so a stray -wal, -shm or log file
# counts as a change, not just the database.
function Get-Snapshot([string]$Dir) {
    $root = (Resolve-Path -LiteralPath $Dir).Path
    $lines = Get-ChildItem -LiteralPath $root -Recurse -File -Force | Sort-Object FullName | ForEach-Object {
        "$($_.FullName.Substring($root.Length)) $(Get-Hash $_.FullName)"
    }
    return ($lines -join "`n")
}

function Save-Logs([string]$Dir, [string]$Tag) {
    $logs = Join-Path $Dir 'logs'
    if (Test-Path -LiteralPath $logs) {
        $dest = Join-Path $Out "logs-$Tag"
        New-Item -ItemType Directory -Force $dest | Out-Null
        Copy-Item (Join-Path $logs '*') $dest -Recurse -Force -ErrorAction SilentlyContinue
    }
}

function Show-Dir([string]$Dir) {
    if (Test-Path -LiteralPath $Dir) {
        Write-Host "EXISTS: $Dir"
        Get-ChildItem -LiteralPath $Dir | Format-Table Name, Length -AutoSize | Out-String | Write-Host
    } else {
        Write-Host "absent: $Dir"
    }
}

function Screenshot([string]$Name) {
    Add-Type -AssemblyName System.Windows.Forms, System.Drawing
    $bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
    $bmp = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
    $bmp.Save((Join-Path $Out "$Name.png"), [System.Drawing.Imaging.ImageFormat]::Png)
    $g.Dispose(); $bmp.Dispose()
}

function Read-Identity([string]$Package) {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead($Package)
    try {
        $entry = $zip.GetEntry('AppxManifest.xml')
        if (-not $entry) { throw "msix smoke: $Package has no AppxManifest.xml" }
        $reader = [System.IO.StreamReader]::new($entry.Open())
        try { [xml]$manifest = $reader.ReadToEnd() } finally { $reader.Dispose() }
    } finally {
        $zip.Dispose()
    }
    return $manifest.Package.Identity
}

# The Go smoke tests, built once: TestSmoke_* drive the package through its
# alias, TestSmokePair_* check which process owns each window class.
$testBin = Join-Path $work 'desktop-smoke.test.exe'
function Invoke-GoTests([string]$Run, [string[]]$Required, [hashtable]$Env) {
    foreach ($k in $Env.Keys) { Set-Item "env:$k" $Env[$k] }
    try {
        $output = (& $testBin "-test.run=$Run" '-test.v' '-test.count=1' 2>&1 | Out-String)
        $code = $LASTEXITCODE
    } finally {
        foreach ($k in $Env.Keys) { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    Write-Host $output
    Check ($code -eq 0) "go tests $Run exit 0"
    Check ($output -notmatch '--- SKIP') "no test in $Run was skipped"
    foreach ($name in $Required) {
        Check ($output -match "(?m)^--- PASS: $([regex]::Escape($name)) ") "$name ran and passed"
    }
}

function Assert-ConfigString($Config, [string]$Key, [string]$Want, [switch]$IgnoreCase) {
    $prop = $Config.PSObject.Properties[$Key]
    Check ($null -ne $prop) "/econumo-config.js has $Key"
    $got = $prop.Value
    $same = if ($IgnoreCase) { $got -ieq $Want } else { $got -ceq $Want }
    Check (($got -is [string]) -and $same) "$Key = '$Want' (got '$got')"
}

function Assert-Config([string]$Port, [string]$WantExecutable) {
    $raw = (Invoke-WebRequest "http://127.0.0.1:$Port/econumo-config.js" -UseBasicParsing).Content
    $prefix = 'window.econumoConfig = '
    Check ($raw.StartsWith($prefix)) "/econumo-config.js starts with '$prefix'"
    $config = $raw.Substring($prefix.Length).Trim().TrimEnd(';') | ConvertFrom-Json
    Assert-ConfigString $config 'DESKTOP_CHANNEL' $Channel
    Assert-ConfigString $config 'VERSION' $Version
    Assert-ConfigString $config 'VERSION_REF' $VersionRef
    Assert-ConfigString $config 'DESKTOP_EXECUTABLE' $WantExecutable -IgnoreCase
    $prop = $config.PSObject.Properties['PRODUCT_ANALYTICS']
    Check ($null -ne $prop) "/econumo-config.js has PRODUCT_ANALYTICS"
    $want = $ProductAnalytics -eq 'true'
    Check (($prop.Value -is [bool]) -and ($prop.Value -eq $want)) "PRODUCT_ANALYTICS = $ProductAnalytics (a boolean; got '$($prop.Value)')"
}

try {
    Section "preconditions"
    foreach ($f in $Msix, $UpgradeMsix, $DirectExe) {
        if (-not (Test-Path -LiteralPath $f -PathType Leaf)) { throw "msix smoke: no file at $f" }
    }
    $Msix = (Resolve-Path -LiteralPath $Msix).Path
    $UpgradeMsix = (Resolve-Path -LiteralPath $UpgradeMsix).Path
    $DirectExe = (Resolve-Path -LiteralPath $DirectExe).Path
    Check (-not (Test-Path -LiteralPath $real)) "$real does not exist yet"
    $identity = Read-Identity $Msix
    $upgradeIdentity = Read-Identity $UpgradeMsix
    $identityName = $identity.Name
    $publisher = $identity.Publisher
    Write-Host "identity $identityName, publisher $publisher, version $($identity.Version) -> $($upgradeIdentity.Version)"
    Check (($upgradeIdentity.Name -ceq $identityName) -and ($upgradeIdentity.Publisher -ceq $publisher)) "both packages carry the same identity"
    Check ([version]$upgradeIdentity.Version -gt [version]$identity.Version) "the upgrade package's version is higher"
    Check ($null -eq (Get-AppxPackage -Name $identityName)) "the package $identityName is not installed yet"
    Check (@(Get-ChildItem (Join-Path $env:LOCALAPPDATA 'Packages') -Directory -Filter "$($identityName)_*" -ErrorAction SilentlyContinue).Count -eq 0) "no Packages\$($identityName)_* folder exists yet"
    $unsignedHashes = @{ $Msix = (Get-Hash $Msix); $UpgradeMsix = (Get-Hash $UpgradeMsix) }

    Section "tools"
    $kits = "${env:ProgramFiles(x86)}\Windows Kits\10\bin"
    $signtool = Get-ChildItem $kits -Recurse -Filter signtool.exe -ErrorAction SilentlyContinue |
        Where-Object FullName -match '\\x64\\' | Sort-Object FullName -Descending | Select-Object -First 1
    if (-not $signtool) { throw "msix smoke: signtool.exe not found under $kits" }
    Write-Host "signtool: $($signtool.FullName)"
    Push-Location $repo
    try {
        go test -c -o $testBin ./cmd/desktop
        if ($LASTEXITCODE -ne 0) { throw "msix smoke: could not build the desktop smoke tests" }
    } finally {
        Pop-Location
    }

    Section "throwaway certificate, signed copies"
    $cert = New-SelfSignedCertificate -Type Custom -Subject $publisher -KeyUsage DigitalSignature -FriendlyName "Econumo smoke" `
        -CertStoreLocation Cert:\CurrentUser\My -TextExtension @("2.5.29.37={text}1.3.6.1.5.5.7.3.3", "2.5.29.19={text}")
    $certThumb = $cert.Thumbprint
    $cer = Join-Path $work 'smoke.cer'
    Export-Certificate -Cert $cert -FilePath $cer | Out-Null
    Import-Certificate -FilePath $cer -CertStoreLocation Cert:\LocalMachine\TrustedPeople | Out-Null
    $signed = Join-Path $work 'signed'
    New-Item -ItemType Directory -Force $signed | Out-Null
    $signedMsix = Join-Path $signed 'Econumo.msix'
    $signedUpgrade = Join-Path $signed 'Econumo-upgrade.msix'
    Copy-Item -LiteralPath $Msix $signedMsix
    Copy-Item -LiteralPath $UpgradeMsix $signedUpgrade
    foreach ($f in $signedMsix, $signedUpgrade) {
        & $signtool.FullName sign /fd SHA256 /sha1 $certThumb $f
        if ($LASTEXITCODE -ne 0) { throw "msix smoke: signtool exited $LASTEXITCODE for $f" }
    }

    Section "seed a direct install's data"
    Seed-Local $real
    $direct = Start-Direct
    $port = Wait-Listening $real $direct 'the direct app'
    Assert-Health $port 'the direct app'
    Close-App $direct $real 'the direct app'
    Wait-Idle $real '' 'the direct app'
    $r = Invoke-Cli $DirectExe @('user:create', 'Direct', 'direct@example.test', $password)
    Check ($r.Code -eq 0) "direct user:create exits 0"
    $directDb = Join-Path $real 'econumo.sqlite'
    Check (Test-Path -LiteralPath $directDb) "the direct database is $directDb"
    $directHash = Get-Hash $directDb
    Write-Host "direct database SHA-256: $directHash"
    $directSnapshot = Get-Snapshot $real
    Write-Host "direct data folder:`n$directSnapshot"
    Show-Dir $real

    Section "install the Store package"
    Add-AppxPackage -Path $signedMsix
    $pkg = Get-AppxPackage -Name $identityName
    Check ($null -ne $pkg) "the package is installed"
    $pkg | Format-List Name, Version, PackageFamilyName, InstallLocation, SignatureKind | Out-String | Write-Host
    $family = $pkg.PackageFamilyName
    $pkgRoot = Join-Path $env:LOCALAPPDATA "Packages\$family"
    $storeData = Join-Path $pkgRoot 'LocalState\Econumo'
    $alias = Join-Path $env:LOCALAPPDATA "Microsoft\WindowsApps\$family\econumo.exe"
    $wantExecutable = [Environment]::ExpandEnvironmentVariables($DesktopExecutable.Replace('{family}', $family))
    Check (Test-Path -LiteralPath $alias) "the per-package alias exists ($alias)"
    New-Item -ItemType Directory -Force $storeData | Out-Null

    Section "smoke tests through the alias, before any Store window opens"
    Invoke-GoTests '^TestSmoke_' @('TestSmoke_CLIPrintsInARealConsole', 'TestSmoke_SecondLaunchWhileStartingExitsZero') @{
        ECONUMO_SMOKE_EXE          = $alias
        ECONUMO_SMOKE_DATA_DIR     = $storeData
        ECONUMO_SMOKE_WINDOW_CLASS = $storeClass
    }
    Check (-not (Test-Path -LiteralPath (Join-Path $real 'listening'))) "the direct data folder has no listening file"

    Section "the Store app beside the direct install's data"
    Seed-Local $storeData
    $store = Start-Store $pkg
    $port = Wait-Listening $storeData $store 'the Store app'
    Check (-not (Test-Path -LiteralPath (Join-Path $real 'listening'))) "nothing listens from $real"
    Assert-Health $port 'the Store app'
    Assert-Config $port $wantExecutable
    Start-Sleep -Seconds 15
    Screenshot 'store-window'
    Show-Dir $storeData

    Section "CLI and relay through the per-package alias"
    $r = Invoke-Cli $alias @('version')
    Check (($r.Code -eq 0) -and ($r.Out -match '^econumo desktop ')) "version (piped) prints 'econumo desktop ...'"
    $versionFile = Join-Path $Out 'version-redirected.txt'
    $p = Track (Start-Process -FilePath $alias -ArgumentList 'version' -RedirectStandardOutput $versionFile -NoNewWindow -PassThru)
    if (-not $p.WaitForExit(60000)) { throw "msix smoke: version redirected to a file did not exit" }
    $redirected = (Get-Content -LiteralPath $versionFile -Raw)
    if ($null -eq $redirected) { $redirected = '' }
    Check (($p.ExitCode -eq 0) -and ($redirected.Trim() -match '^econumo desktop ')) "version (redirected to a file) prints 'econumo desktop ...' (got '$($redirected.Trim())')"
    $r = Invoke-Cli $alias @('user:create', 'Store', 'store@example.test', $password)
    Check ($r.Code -eq 0) "Store user:create exits 0"
    $r = Invoke-Cli $alias @('user:change-password', 'store@example.test', 'another-secret-12345')
    Check ($r.Code -eq 0) "Store user:change-password exits 0"
    $r = Invoke-Cli $alias @('user:show', 'store@example.test')
    Check ($r.Code -eq 0) "Store user:show store@example.test succeeds"
    $r = Invoke-Cli $alias @('user:show', 'direct@example.test')
    Check (($r.Code -ne 0) -and ($r.Out -match 'User not found')) "Store user:show direct@example.test fails with 'User not found': the Store build cannot see the direct user"
    $env:ECONUMO_TOKEN = $fakeToken
    try { $r = Invoke-Cli $alias @('mcp') $ping } finally { Remove-Item env:ECONUMO_TOKEN -ErrorAction SilentlyContinue }
    Check ($r.Out -match 'rejected the token') "the relay reached the running Store app (rejected the token)"

    Section "update to a higher version keeps the Store data"
    Close-App $store $storeData 'the Store app'
    Wait-Idle $storeData $pkg.InstallLocation 'the Store app'
    Save-Logs $storeData 'store-1'
    Add-AppxPackage -Path $signedUpgrade
    $pkg = Get-AppxPackage -Name $identityName
    Check (($null -ne $pkg) -and ($pkg.Version -eq $upgradeIdentity.Version)) "the package is now $($upgradeIdentity.Version) (got $($pkg.Version))"
    $r = Invoke-Cli $alias @('user:show', 'store@example.test')
    Check ($r.Code -eq 0) "after the update, user:show store@example.test still succeeds"

    Section "uninstall"
    Remove-AppxPackage -Package $pkg.PackageFullName
    Wait-Until { -not (Test-Path -LiteralPath $pkgRoot) } 60 "$pkgRoot is still there after Remove-AppxPackage"
    Pass "Remove-AppxPackage removed $pkgRoot"
    Check ((Get-Hash $directDb) -eq $directHash) "the direct database is unchanged (SHA-256 $directHash)"
    $after = Get-Snapshot $real
    if ($after -cne $directSnapshot) { Write-Host "direct data folder now:`n$after" }
    Check ($after -ceq $directSnapshot) "every file in $real is unchanged since the seed (names and SHA-256)"
    Show-Dir $real
    Save-Logs $real 'direct-1'

    Section "other order: the Store app first, then the direct app"
    Remove-Item -LiteralPath $real -Recurse -Force
    Add-AppxPackage -Path $signedMsix
    $pkg = Get-AppxPackage -Name $identityName
    Check (($null -ne $pkg) -and ($pkg.PackageFamilyName -eq $family)) "the package is installed again"
    Seed-Local $storeData
    $store = Start-Store $pkg
    $storePort = Wait-Listening $storeData $store 'the Store app'
    Assert-Health $storePort 'the Store app'
    Check (-not (Test-Path -LiteralPath $real)) "the running Store app did not create $real"
    Seed-Local $real
    $direct = Start-Direct
    $directPort = Wait-Listening $real $direct 'the direct app'
    Assert-Health $directPort 'the direct app'
    $r = Invoke-Cli $DirectExe @('user:create', 'Direct Two', 'direct2@example.test', $password)
    Check ($r.Code -eq 0) "direct user:create exits 0 while both apps run"
    Check (Test-Path -LiteralPath (Join-Path $real 'econumo.sqlite')) "the direct database is in $real"
    Check (Test-Path -LiteralPath (Join-Path $storeData 'econumo.sqlite')) "the Store database is in $storeData"
    $r = Invoke-Cli $DirectExe @('user:show', 'direct2@example.test')
    Check ($r.Code -eq 0) "direct user:show direct2@example.test succeeds"
    $r = Invoke-Cli $alias @('user:show', 'direct2@example.test')
    Check (($r.Code -ne 0) -and ($r.Out -match 'User not found')) "Store user:show direct2@example.test fails with 'User not found'"
    $r = Invoke-Cli $alias @('user:show', 'store@example.test')
    Check (($r.Code -ne 0) -and ($r.Out -match 'User not found')) "the reinstalled Store build starts empty (user:show store@example.test: 'User not found')"
    $r = Invoke-Cli $alias @('user:create', 'Store Two', 'store2@example.test', $password)
    Check ($r.Code -eq 0) "Store user:create store2@example.test exits 0 while both apps run"
    $r = Invoke-Cli $alias @('user:show', 'store2@example.test')
    Check ($r.Code -eq 0) "Store user:show store2@example.test succeeds"
    $r = Invoke-Cli $DirectExe @('user:show', 'store2@example.test')
    Check (($r.Code -ne 0) -and ($r.Out -match 'User not found')) "direct user:show store2@example.test fails with 'User not found'"

    Section "two builds at once"
    Wait-Until { $store.Refresh(); $direct.Refresh(); ($store.MainWindowHandle -ne 0) -and ($direct.MainWindowHandle -ne 0) } 60 "both windows did not open"
    $owners = @{ ECONUMO_SMOKE_WINDOW_OWNERS = "$storeClass=$($store.Id);$directClass=$($direct.Id)" }
    Invoke-GoTests '^TestSmokePair_' @('TestSmokePair_VisibleWindowOwners') $owners
    Second-Launch $alias $store 'the Store app'
    Second-Launch $DirectExe $direct 'the direct app'
    Invoke-GoTests '^TestSmokePair_' @('TestSmokePair_VisibleWindowOwners') $owners
    Screenshot 'both-windows'
    Close-App $store $storeData 'the Store app'
    Close-App $direct $real 'the direct app'
    Save-Logs $storeData 'store-2'
    Save-Logs $real 'direct-2'

    foreach ($f in $Msix, $UpgradeMsix) {
        Check ((Get-Hash $f) -eq $unsignedHashes[$f]) "$f is unchanged (still unsigned)"
    }
    Section "all checks passed"
} finally {
    foreach ($p in $started) {
        try { if (-not $p.HasExited) { Write-Host "stopping leftover process $($p.Id)"; $p.Kill() } } catch { }
    }
    if ($identityName) {
        foreach ($leftover in @(Get-AppxPackage -Name $identityName)) {
            Save-Logs (Join-Path $env:LOCALAPPDATA "Packages\$($leftover.PackageFamilyName)\LocalState\Econumo") 'store-leftover'
            Remove-AppxPackage -Package $leftover.PackageFullName -ErrorAction SilentlyContinue
        }
    }
    Save-Logs $real 'direct-leftover'
    if ($certThumb) {
        Remove-Item "Cert:\LocalMachine\TrustedPeople\$certThumb" -ErrorAction SilentlyContinue
        Remove-Item "Cert:\CurrentUser\My\$certThumb" -DeleteKey -ErrorAction SilentlyContinue
    }
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    Stop-Transcript | Out-Null
}
