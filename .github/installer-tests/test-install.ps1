# End-to-end tests for install.ps1. Windows only.
#
# Each case runs the real installer the way `irm ... | iex` does, in a new
# PowerShell process of the same kind as this one (Windows PowerShell 5.1 or
# PowerShell 7), against a fake GitHub: Invoke-RestMethod and
# Invoke-WebRequest are replaced by functions that serve a release made in a
# temporary folder, so nothing goes online. LOCALAPPDATA, TEMP and TMP point
# into that folder, and every case leaves the user PATH alone
# (ASKCLEAN_NO_MODIFY_PATH=1) except the one that tests changing it, which
# runs only on GitHub Actions and puts the original value back.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File .github\installer-tests\test-install.ps1 -Exe askclean.exe
#   pwsh -NoProfile -File .github\installer-tests\test-install.ps1 -Exe askclean.exe
#
# -Exe is an askclean.exe to put into the fake release, built with
#   go build -ldflags "-X main.version=9.9.9" -o askclean.exe ./cmd/askclean
#
# With ASKCLEAN_TEST_NETWORK=1 one more case follows a real redirect on
# github.com (another project's releases/latest), so the installer's
# redirect fallback is also tried against the response object this
# PowerShell really returns.
#
# The exit code is 0 when every case passed.

param(
    [Parameter(Mandatory = $true)][string]$Exe
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
    Write-Host 'test-install.ps1: install.ps1 only runs on Windows; nothing to test here.'
    exit 0
}

$repo = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$installer = Join-Path $repo 'install.ps1'
$Exe = (Resolve-Path -LiteralPath $Exe).Path
$shell = (Get-Process -Id $PID).Path
$onCI = ($env:GITHUB_ACTIONS -eq 'true')

$tempRoot = $env:RUNNER_TEMP
if ([string]::IsNullOrWhiteSpace($tempRoot)) { $tempRoot = [System.IO.Path]::GetTempPath() }
$work = Join-Path $tempRoot ('askclean-ps1-test-' + [Guid]::NewGuid().ToString('N'))
[void][System.IO.Directory]::CreateDirectory($work)
# Spell the folder the way install.ps1 will (it uses GetFullPath, which in
# Windows PowerShell 5.1 also turns short names such as RUNNER~1 into long
# ones), so the paths the tests expect match the ones it prints.
$work = [System.IO.Path]::GetFullPath($work)

# ---------------------------------------------------------------------------
# Fake releases.

# New-Release writes both Windows archives and a checksums.txt into
# $Root\$Tag. Mode: ok, badsum (checksums do not match), nosum (no entries)
# or nobin (archives without askclean.exe).
function New-Release([string]$Root, [string]$Tag, [string]$Mode) {
    $version = $Tag.Substring(1)
    $dir = Join-Path $Root $Tag
    [void][System.IO.Directory]::CreateDirectory($dir)
    $stage = Join-Path $work ('stage-' + [Guid]::NewGuid().ToString('N'))
    [void][System.IO.Directory]::CreateDirectory($stage)
    if ($Mode -ne 'nobin') {
        Copy-Item -LiteralPath $Exe -Destination (Join-Path $stage 'askclean.exe')
    }
    [System.IO.File]::WriteAllText((Join-Path $stage 'LICENSE'), "license`n")
    [System.IO.File]::WriteAllText((Join-Path $stage 'README.md'), "readme`n")
    $lines = New-Object System.Collections.Generic.List[string]
    foreach ($kind in @('windows_amd64', 'windows_arm64', 'windows-legacy_amd64')) {
        $name = "askclean_${version}_${kind}.zip"
        $zip = Join-Path $dir $name
        Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip -Force
        $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($Mode -eq 'badsum') { $hash = '0' * 64 }
        if ($Mode -ne 'nosum') { $lines.Add("$hash  $name") }
    }
    $lines.Add(('1' * 64) + "  askclean_${version}_linux_amd64.tar.gz")
    [System.IO.File]::WriteAllLines((Join-Path $dir 'checksums.txt'), $lines.ToArray())
    Remove-Item -LiteralPath $stage -Recurse -Force
}

$server = Join-Path $work 'server'
New-Release $server 'v9.9.9' 'ok'
New-Release $server 'v9.9.8' 'ok'
New-Release (Join-Path $work 'server-badsum') 'v9.9.9' 'badsum'
New-Release (Join-Path $work 'server-nosum') 'v9.9.9' 'nosum'
New-Release (Join-Path $work 'server-nobin') 'v9.9.9' 'nobin'

# The fake web: functions that take the place of the two cmdlets, with only
# the parameters install.ps1 uses (anything else is an error, so a change in
# how the installer calls them shows up here).
$fakes = Join-Path $work 'fakes.ps1'
[System.IO.File]::WriteAllText($fakes, @'
function global:Write-FakeLog([string]$Line) {
    Add-Content -LiteralPath $env:FAKE_LOG -Value $Line
}

function global:Invoke-RestMethod {
    param([string]$Uri, [string]$UserAgent, [switch]$UseBasicParsing)
    Write-FakeLog "Invoke-RestMethod $Uri"
    if ($Uri -ne 'https://api.github.com/repos/Z4K10-AI/askclean/releases/latest') {
        throw "fake Invoke-RestMethod: unexpected $Uri"
    }
    if ($env:FAKE_API -eq 'fail') {
        throw 'Response status code does not indicate success: 403 (rate limit exceeded).'
    }
    return [pscustomobject]@{ tag_name = $env:FAKE_LATEST; name = "askclean $($env:FAKE_LATEST)" }
}

function global:Invoke-WebRequest {
    param([string]$Uri, [string]$OutFile, [string]$Method, [string]$UserAgent, [switch]$UseBasicParsing)
    Write-FakeLog "Invoke-WebRequest $Method $Uri"
    $gh = 'https://github.com/Z4K10-AI/askclean'
    if ($Uri -eq "$gh/releases/latest") {
        if ($env:FAKE_REDIRECT -eq 'network') {
            # A real redirect, so the response has the real shape for this
            # PowerShell (HttpWebResponse in 5.1, HttpResponseMessage in 7).
            return Microsoft.PowerShell.Utility\Invoke-WebRequest -Uri 'https://github.com/PowerShell/PowerShell/releases/latest' -Method Head -UserAgent $UserAgent -UseBasicParsing
        }
        $final = [Uri]"$gh/releases/tag/$($env:FAKE_LATEST)"
        if ($PSVersionTable.PSVersion.Major -ge 6) {
            $base = [pscustomobject]@{ RequestMessage = [pscustomobject]@{ RequestUri = $final } }
        } else {
            $base = [pscustomobject]@{ ResponseUri = $final }
        }
        return [pscustomobject]@{ StatusCode = 200; BaseResponse = $base }
    }
    $prefix = "$gh/releases/download/"
    if ($Uri.StartsWith($prefix)) {
        $parts = $Uri.Substring($prefix.Length) -split '/'
        if ($parts.Count -eq 2 -and $parts[0] -notmatch '\.\.' -and $parts[1] -notmatch '\.\.') {
            $file = Join-Path (Join-Path $env:FAKE_SERVER $parts[0]) $parts[1]
            if (Test-Path -LiteralPath $file -PathType Leaf) {
                if (-not $OutFile) { throw 'fake Invoke-WebRequest: download without -OutFile' }
                Copy-Item -LiteralPath $file -Destination $OutFile
                return
            }
        }
    }
    throw 'Response status code does not indicate success: 404 (Not Found).'
}
'@)

# ---------------------------------------------------------------------------
# Running a case.

$script:cases = 0
$script:passed = 0
$script:failed = New-Object System.Collections.Generic.List[string]

function Quote([string]$Value) {
    return "'" + $Value.Replace("'", "''") + "'"
}

# New-Case starts a case with fresh folders and returns its settings. The
# Env table holds the environment the installer sees (a $null value removes
# the variable); a test may change it before Invoke-Installer.
function New-Case([string]$Name) {
    $script:cases++
    $dir = Join-Path $work ("case-$($script:cases)")
    $c = [pscustomobject]@{
        Name     = $Name
        Dir      = $dir
        Local    = Join-Path $dir 'localappdata'
        Temp     = Join-Path $dir 'temp'
        Log      = Join-Path $dir 'requests.log'
        Out      = ''
        Exit     = 0
        Problems = New-Object System.Collections.Generic.List[string]
        Env      = [ordered]@{}
    }
    foreach ($d in @($c.Dir, $c.Local, $c.Temp)) { [void][System.IO.Directory]::CreateDirectory($d) }
    [System.IO.File]::WriteAllText($c.Log, '')
    $c.Env['LOCALAPPDATA'] = $c.Local
    $c.Env['TEMP'] = $c.Temp
    $c.Env['TMP'] = $c.Temp
    $c.Env['NO_COLOR'] = '1'
    $c.Env['ASKCLEAN_VERSION'] = $null
    $c.Env['ASKCLEAN_INSTALL_DIR'] = $null
    $c.Env['ASKCLEAN_NO_MODIFY_PATH'] = '1'
    $c.Env['FAKE_LOG'] = $c.Log
    $c.Env['FAKE_SERVER'] = $server
    $c.Env['FAKE_LATEST'] = 'v9.9.9'
    $c.Env['FAKE_API'] = $null
    $c.Env['FAKE_REDIRECT'] = $null
    return $c
}

# Invoke-Installer runs install.ps1 in a new PowerShell process. Normally it
# is piped into Invoke-Expression, as `irm ... | iex` does; with -AsFile it
# runs as a script file, as `powershell -File install.ps1` does.
function Invoke-Installer($c, [switch]$AsFile, [string]$Script = $installer) {
    $lines = New-Object System.Collections.Generic.List[string]
    foreach ($key in $c.Env.Keys) {
        $value = $c.Env[$key]
        if ($null -eq $value) {
            $lines.Add("Remove-Item -LiteralPath Env:\$key -ErrorAction SilentlyContinue")
        } else {
            $lines.Add("`$env:$key = $(Quote $value)")
        }
    }
    $lines.Add(". $(Quote $fakes)")
    if ($AsFile) {
        $lines.Add("& $(Quote $Script)")
        $lines.Add('exit $LASTEXITCODE')
    } else {
        $lines.Add("Get-Content -Raw -LiteralPath $(Quote $Script) | Invoke-Expression")
    }
    $encoded = [Convert]::ToBase64String([System.Text.Encoding]::Unicode.GetBytes(($lines -join "`n")))
    $stdout = Join-Path $c.Dir 'stdout.txt'
    $stderr = Join-Path $c.Dir 'stderr.txt'
    $p = Start-Process -FilePath $shell -NoNewWindow -PassThru `
        -ArgumentList @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', $encoded) `
        -RedirectStandardOutput $stdout -RedirectStandardError $stderr
    # Reading Handle makes the exit code available after the wait.
    $null = $p.Handle
    $p.WaitForExit()
    $c.Exit = $p.ExitCode
    $c.Out = [System.IO.File]::ReadAllText($stdout) + [System.IO.File]::ReadAllText($stderr)
}

function Add-Problem($c, [string]$Text) { $c.Problems.Add($Text) }

function Assert-Out($c, [string]$Text) {
    if (-not $c.Out.Contains($Text)) { Add-Problem $c "output lacks: $Text" }
}

function Assert-NoOut($c, [string]$Text) {
    if ($c.Out.Contains($Text)) { Add-Problem $c "output should not contain: $Text" }
}

function Assert-Ok($c) {
    Assert-NoOut $c 'askclean installer: error:'
    Assert-Out $c 'checksum OK'
}

function Assert-Failed($c, [string]$Text) {
    Assert-Out $c 'askclean installer: error:'
    Assert-Out $c $Text
}

function Assert-File($c, [string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { Add-Problem $c "missing: $Path" }
}

function Assert-Absent($c, [string]$Path) {
    if (Test-Path -LiteralPath $Path) { Add-Problem $c "should not exist: $Path" }
}

function Assert-Requested($c, [string]$Text) {
    if (-not ([System.IO.File]::ReadAllText($c.Log).Contains($Text))) { Add-Problem $c "no request for: $Text" }
}

function Assert-NoRequests($c) {
    if ([System.IO.File]::ReadAllText($c.Log).Trim()) { Add-Problem $c 'downloaded something anyway' }
}

# Assert-Clean checks that the installer removed its temporary folder and
# left no half-copied askclean.exe in $Folder.
function Assert-Clean($c, [string]$Folder) {
    foreach ($item in @(Get-ChildItem -LiteralPath $c.Temp -Force -Filter 'askclean-install-*')) {
        Add-Problem $c "left behind: $($item.FullName)"
    }
    if ($Folder -and (Test-Path -LiteralPath $Folder)) {
        foreach ($item in @(Get-ChildItem -LiteralPath $Folder -Force -Filter '.askclean-install-*')) {
            Add-Problem $c "left behind: $($item.FullName)"
        }
    }
}

function Complete-Case($c) {
    if ($c.Problems.Count -eq 0) {
        $script:passed++
        Write-Host "ok   $($c.Name)"
    } else {
        Write-Host "FAIL $($c.Name)"
        foreach ($problem in $c.Problems) { Write-Host "    $problem" }
        foreach ($line in ($c.Out -split "`r?`n")) { Write-Host "    | $line" }
        $script:failed.Add($c.Name)
    }
}

# ---------------------------------------------------------------------------
# The cases.

try {
    $edition = "PowerShell $($PSVersionTable.PSVersion)"
    Write-Host "Testing install.ps1 with $edition ($shell)"

    $c = New-Case 'default folder, latest release from the GitHub API'
    Invoke-Installer $c
    $defaultDir = Join-Path $c.Local 'Programs\askclean'
    Assert-Ok $c
    Assert-Out $c 'Installing askclean v9.9.9 for windows/'
    Assert-Out $c 'askclean 9.9.9'
    Assert-Out $c 'Your PATH was not changed'
    Assert-Out $c "To uninstall later, delete the folder $defaultDir"
    Assert-Requested $c 'Invoke-RestMethod https://api.github.com/repos/Z4K10-AI/askclean/releases/latest'
    Assert-File $c (Join-Path $defaultDir 'askclean.exe')
    Assert-Clean $c $defaultDir
    Complete-Case $c

    # Windows 7, 8 and 8.1 get the windows-legacy download. A copy of the
    # installer whose Windows 10 check says no stands in for such a computer.
    $c = New-Case 'Windows 7, 8 and 8.1 get the windows-legacy download'
    $old = Join-Path $c.Dir 'install-on-windows-8.ps1'
    $text = [System.IO.File]::ReadAllText($installer)
    $hook = 'function Test-Windows10OrNewer {'
    if (-not $text.Contains($hook)) { throw "install.ps1 no longer has: $hook" }
    [System.IO.File]::WriteAllText($old, $text.Replace($hook, "$hook return `$false }`nfunction Test-Windows10OrNewer-Real {"))
    Invoke-Installer $c -Script $old
    $machineArch = [Environment]::GetEnvironmentVariable('PROCESSOR_ARCHITECTURE', 'Machine')
    if ($machineArch -eq 'AMD64') {
        Assert-Ok $c
        Assert-Requested $c 'releases/download/v9.9.9/askclean_9.9.9_windows-legacy_amd64.zip'
        Assert-File $c (Join-Path $c.Local 'Programs\askclean\askclean.exe')
    } else {
        Assert-Failed $c 'needs 64-bit Intel/AMD Windows'
        Assert-NoRequests $c
    }
    Complete-Case $c

    $c = New-Case "GitHub API refuses: falls back to the releases/latest redirect ($edition response shape)"
    $c.Env['FAKE_API'] = 'fail'
    Invoke-Installer $c
    Assert-Ok $c
    Assert-Requested $c 'Invoke-WebRequest Head https://github.com/Z4K10-AI/askclean/releases/latest'
    Assert-Out $c 'Installing askclean v9.9.9'
    Assert-File $c (Join-Path $c.Local 'Programs\askclean\askclean.exe')
    Complete-Case $c

    # A folder chosen with ASKCLEAN_INSTALL_DIR may hold other programs, so
    # the uninstall advice must name only askclean.exe, never the folder.
    $c = New-Case 'shared folder from ASKCLEAN_INSTALL_DIR: uninstall advice names only askclean.exe'
    $tools = Join-Path $c.Dir 'Tools'
    [void][System.IO.Directory]::CreateDirectory($tools)
    [System.IO.File]::WriteAllText((Join-Path $tools 'other-tool.exe'), 'not askclean')
    $c.Env['ASKCLEAN_INSTALL_DIR'] = $tools
    Invoke-Installer $c
    Assert-Ok $c
    Assert-File $c (Join-Path $tools 'askclean.exe')
    Assert-File $c (Join-Path $tools 'other-tool.exe')
    Assert-Out $c "To uninstall later, delete $(Join-Path $tools 'askclean.exe')"
    Assert-NoOut $c 'delete the folder'
    if ($c.Out -match ('delete ' + [regex]::Escape($tools) + '(\s|$|\.)')) {
        Add-Problem $c "advises deleting the whole folder $tools"
    }
    Assert-Clean $c $tools
    Complete-Case $c

    $c = New-Case 'checksum mismatch installs nothing'
    $c.Env['FAKE_SERVER'] = Join-Path $work 'server-badsum'
    Invoke-Installer $c
    Assert-Failed $c 'checksum mismatch'
    Assert-Out $c 'Nothing was installed'
    Assert-Absent $c (Join-Path $c.Local 'Programs\askclean\askclean.exe')
    Assert-Clean $c (Join-Path $c.Local 'Programs\askclean')
    Complete-Case $c

    $c = New-Case 'checksums.txt without an entry installs nothing'
    $c.Env['FAKE_SERVER'] = Join-Path $work 'server-nosum'
    Invoke-Installer $c
    Assert-Failed $c 'has no valid entry'
    Assert-Absent $c (Join-Path $c.Local 'Programs\askclean\askclean.exe')
    Assert-Clean $c $null
    Complete-Case $c

    $c = New-Case 'archive without askclean.exe installs nothing'
    $c.Env['FAKE_SERVER'] = Join-Path $work 'server-nobin'
    Invoke-Installer $c
    Assert-Failed $c 'does not contain askclean.exe'
    Assert-Absent $c (Join-Path $c.Local 'Programs\askclean\askclean.exe')
    Assert-Clean $c $null
    Complete-Case $c

    $c = New-Case 'a version that does not exist says so'
    $c.Env['ASKCLEAN_VERSION'] = 'v1.0.0'
    Invoke-Installer $c
    Assert-Failed $c 'could not download'
    Assert-Clean $c $null
    Complete-Case $c

    $c = New-Case 'ASKCLEAN_VERSION that is not a version is refused before downloading'
    $c.Env['ASKCLEAN_VERSION'] = 'v1;calc'
    Invoke-Installer $c
    Assert-Failed $c 'is not a version number'
    Assert-NoRequests $c
    Complete-Case $c

    $c = New-Case 'ASKCLEAN_VERSION without the v'
    $c.Env['ASKCLEAN_VERSION'] = '9.9.8'
    Invoke-Installer $c
    Assert-Ok $c
    Assert-Out $c 'Installing askclean v9.9.8'
    Assert-Requested $c 'releases/download/v9.9.8/askclean_9.9.8_windows_'
    Complete-Case $c

    $c = New-Case 'ASKCLEAN_INSTALL_DIR must be a full path'
    $c.Env['ASKCLEAN_INSTALL_DIR'] = 'relative\bin'
    Invoke-Installer $c
    Assert-Failed $c 'must be a full path'
    Complete-Case $c

    $c = New-Case 'an existing askclean.exe is replaced'
    $dir = Join-Path $c.Local 'Programs\askclean'
    [void][System.IO.Directory]::CreateDirectory($dir)
    [System.IO.File]::WriteAllText((Join-Path $dir 'askclean.exe'), 'old')
    Invoke-Installer $c
    Assert-Ok $c
    if ((Get-Item -LiteralPath (Join-Path $dir 'askclean.exe')).Length -le 3) { Add-Problem $c 'the old askclean.exe was not replaced' }
    Assert-Clean $c $dir
    Complete-Case $c

    $c = New-Case 'run as a script file: exit code 0 when it worked'
    Invoke-Installer $c -AsFile
    Assert-Ok $c
    if ($c.Exit -ne 0) { Add-Problem $c "exit code $($c.Exit), want 0" }
    Complete-Case $c

    $c = New-Case 'run as a script file: exit code 1 when it failed'
    $c.Env['FAKE_SERVER'] = Join-Path $work 'server-badsum'
    Invoke-Installer $c -AsFile
    Assert-Failed $c 'checksum mismatch'
    if ($c.Exit -ne 1) { Add-Problem $c "exit code $($c.Exit), want 1" }
    Complete-Case $c

    # Changing the user PATH writes to the registry, so it only runs on a
    # throw-away GitHub Actions machine, and the old value is put back.
    if ($onCI) {
        $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
        $hadPath = $key.GetValueNames() -contains 'Path'
        $oldKind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        $oldRaw = $null
        if ($hadPath) {
            $oldKind = $key.GetValueKind('Path')
            $oldRaw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        }
        try {
            $keep = '%USERPROFILE%\askclean-test-keep'
            $start = $keep
            if ($oldRaw) { $start = $keep + ';' + $oldRaw }
            $key.SetValue('Path', $start, [Microsoft.Win32.RegistryValueKind]::ExpandString)

            $c = New-Case 'adds the folder to the user PATH and keeps %VARIABLES% as they are'
            $c.Env['ASKCLEAN_NO_MODIFY_PATH'] = $null
            Invoke-Installer $c
            $dir = Join-Path $c.Local 'Programs\askclean'
            Assert-Ok $c
            Assert-Out $c "added $dir to your user PATH"
            Assert-Out $c "To uninstall later, delete the folder $dir and remove it from your user PATH."
            $raw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            if (-not $raw.StartsWith($keep + ';')) { Add-Problem $c "user PATH lost its %USERPROFILE% entry: $raw" }
            if (-not $raw.EndsWith(';' + $dir)) { Add-Problem $c "user PATH does not end with the folder: $raw" }
            if ($key.GetValueKind('Path') -ne [Microsoft.Win32.RegistryValueKind]::ExpandString) { Add-Problem $c 'user PATH is no longer REG_EXPAND_SZ' }
            Complete-Case $c

            $again = New-Case 'running it again does not add the folder twice'
            $again.Env['ASKCLEAN_NO_MODIFY_PATH'] = $null
            $again.Env['LOCALAPPDATA'] = $c.Local
            Invoke-Installer $again
            Assert-Ok $again
            Assert-Out $again 'is already on your user PATH'
            $raw2 = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            if ($raw2 -ne $raw) { Add-Problem $again "user PATH changed again: $raw2" }
            Complete-Case $again

            $c = New-Case 'shared folder added to PATH: advice keeps the folder and the other entries'
            $tools = Join-Path $c.Dir 'Tools'
            [void][System.IO.Directory]::CreateDirectory($tools)
            $c.Env['ASKCLEAN_NO_MODIFY_PATH'] = $null
            $c.Env['ASKCLEAN_INSTALL_DIR'] = $tools
            Invoke-Installer $c
            Assert-Ok $c
            Assert-Out $c "To uninstall later, delete $(Join-Path $tools 'askclean.exe')"
            Assert-Out $c "If nothing else in $tools needs it"
            Assert-NoOut $c 'delete the folder'
            Complete-Case $c
        } finally {
            if ($hadPath) {
                $key.SetValue('Path', $oldRaw, $oldKind)
            } else {
                $key.DeleteValue('Path', $false)
            }
            $key.Close()
        }
    } else {
        Write-Host 'skip changing the user PATH (only on GitHub Actions)'
    }

    if ($env:ASKCLEAN_TEST_NETWORK -eq '1') {
        $c = New-Case "redirect fallback with a real github.com redirect ($edition)"
        $c.Env['FAKE_API'] = 'fail'
        $c.Env['FAKE_REDIRECT'] = 'network'
        Invoke-Installer $c
        # The tag comes from PowerShell's own releases, which the fake
        # release does not have, so the download itself then fails.
        if ($c.Out -notmatch 'Installing askclean v7\.[0-9]+\.[0-9]+ for windows/') {
            Add-Problem $c 'the tag was not read from the redirect'
        }
        Assert-NoOut $c 'could not find the latest askclean release'
        Complete-Case $c
    }
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Host ''
if ($script:failed.Count -gt 0) {
    Write-Host "$($script:passed) of $($script:cases) cases passed. Failed:"
    foreach ($name in $script:failed) { Write-Host "  $name" }
    exit 1
}
Write-Host "All $($script:cases) cases passed."
exit 0
