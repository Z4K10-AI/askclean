# askclean installer for Windows (Windows PowerShell 5.1 and PowerShell 7).
#
# Open PowerShell (no administrator rights needed) and run:
#
#   irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex
#
# Or, from Command Prompt (cmd.exe):
#
#   powershell -NoProfile -Command "irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex"
#
# What it does, step by step:
#   1. Works out your processor (64-bit Intel/AMD or ARM). On Windows 7, 8
#      and 8.1 it picks the separate build made for them (64-bit Intel/AMD),
#      and it stops on anything older, where askclean cannot run.
#   2. Downloads the matching askclean release and its checksums.txt from
#      GitHub into a temporary folder.
#   3. Checks the download's SHA-256 checksum. If it does not match, it stops
#      and installs nothing.
#   4. Copies askclean.exe into %LOCALAPPDATA%\Programs\askclean and adds
#      that folder to your user PATH (only yours, not the whole computer's),
#      unless it is already there.
#
# Settings (environment variables, all optional):
#   ASKCLEAN_VERSION          install this version, e.g. v1.2.3 (default: latest)
#   ASKCLEAN_INSTALL_DIR      install into this folder instead
#   ASKCLEAN_NO_MODIFY_PATH   set to 1 to leave your PATH alone
#
# Example with a setting:
#   $env:ASKCLEAN_VERSION = 'v1.2.3'; irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex
#
# Uninstall: delete askclean.exe. If it is in the default folder
# (%LOCALAPPDATA%\Programs\askclean), delete that folder and remove it from
# your user PATH (Start menu > "Edit environment variables for your
# account"). A folder you chose with ASKCLEAN_INSTALL_DIR may hold other
# programs: delete only askclean.exe there.

# Everything runs inside this script block so that, when piped into
# Invoke-Expression, none of its settings or helper functions are left behind
# in your PowerShell window.
& {
    Set-StrictMode -Version Latest
    $ErrorActionPreference = 'Stop'
    # The progress bar makes downloads many times slower in Windows PowerShell 5.1.
    $ProgressPreference = 'SilentlyContinue'

    $Repo = 'Z4K10-AI/askclean'
    $GitHub = "https://github.com/$Repo"
    $ApiLatest = "https://api.github.com/repos/$Repo/releases/latest"
    $UserAgent = 'askclean-installer'

    function Write-Note([string]$Message) {
        Write-Host $Message
    }

    function Write-Problem([string]$Message) {
        if ($env:NO_COLOR) {
            Write-Host "askclean installer: error: $Message"
        } else {
            Write-Host "askclean installer: error: $Message" -ForegroundColor Red
        }
    }

    # Get-Arch returns amd64 or arm64 for this computer's processor.
    function Get-Arch {
        # The machine-wide value names the real processor even when this
        # PowerShell runs as an emulated x64 or 32-bit program.
        $candidates = @(
            [Environment]::GetEnvironmentVariable('PROCESSOR_ARCHITECTURE', 'Machine'),
            $env:PROCESSOR_ARCHITEW6432,
            $env:PROCESSOR_ARCHITECTURE
        )
        foreach ($candidate in $candidates) {
            if ([string]::IsNullOrWhiteSpace($candidate)) { continue }
            switch ($candidate.Trim().ToUpperInvariant()) {
                'AMD64' { return 'amd64' }
                'ARM64' { return 'arm64' }
            }
        }
        throw "there is no ready-made askclean download for this processor ($env:PROCESSOR_ARCHITECTURE). askclean needs 64-bit Windows (Intel/AMD or ARM)."
    }

    # Test-Windows10OrNewer reports whether this is Windows 10 / Windows Server
    # 2016 or newer, the oldest Windows the Go version askclean is built with
    # supports. Only Windows 10 and newer have CurrentMajorVersionNumber in the
    # registry; it is checked as well because Windows can report an older
    # version number to a program that does not declare it knows Windows 10.
    function Test-Windows10OrNewer {
        if ([Environment]::OSVersion.Version.Major -ge 10) { return $true }
        try {
            $major = [Microsoft.Win32.Registry]::GetValue('HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows NT\CurrentVersion', 'CurrentMajorVersionNumber', $null)
            if ($null -ne $major -and [int]$major -ge 10) { return $true }
        } catch {
            # Unreadable: the version number above decides.
        }
        return $false
    }

    # Test-Tag reports whether $Tag looks like a release tag (v1.2.3, v1.2.3-rc.1),
    # which also makes it safe to use in a URL and a file name.
    function Test-Tag([string]$Tag) {
        return ($Tag -cmatch '\Av[0-9][0-9A-Za-z.+-]*\z')
    }

    # Get-LatestTag asks GitHub for the newest release, or returns $null.
    function Get-LatestTag {
        try {
            $release = Invoke-RestMethod -Uri $ApiLatest -UserAgent $UserAgent -UseBasicParsing
            if ($null -ne $release -and $release.PSObject.Properties['tag_name']) {
                $tag = [string]$release.tag_name
                if (Test-Tag $tag) { return $tag }
            }
        } catch {
            # The GitHub API allows 60 requests an hour per network address.
            # Fall through to the redirect below.
        }
        try {
            # github.com/<repo>/releases/latest redirects to .../releases/tag/<tag>.
            $response = Invoke-WebRequest -Uri "$GitHub/releases/latest" -Method Head -UserAgent $UserAgent -UseBasicParsing
            $base = $response.BaseResponse
            $final = $null
            if ($base.PSObject.Properties['ResponseUri'] -and $null -ne $base.ResponseUri) {
                # Windows PowerShell 5.1 (HttpWebResponse)
                $final = $base.ResponseUri.AbsoluteUri
            } elseif ($base.PSObject.Properties['RequestMessage'] -and $null -ne $base.RequestMessage) {
                # PowerShell 7 (HttpResponseMessage)
                $final = $base.RequestMessage.RequestUri.AbsoluteUri
            }
            if ($final) {
                $tag = ($final -split '/')[-1]
                if (Test-Tag $tag) { return $tag }
            }
        } catch {
            # Reported by the caller.
        }
        return $null
    }

    function Save-Url([string]$Url, [string]$OutFile) {
        try {
            Invoke-WebRequest -Uri $Url -OutFile $OutFile -UserAgent $UserAgent -UseBasicParsing
        } catch {
            throw "could not download $Url ($($_.Exception.Message)). Check your internet connection, and that the version exists at $GitHub/releases"
        }
    }

    # Get-ExpectedHash returns the lowercase SHA-256 listed for $FileName in a
    # checksums.txt file ("<hash>  <file name>" per line), or $null.
    function Get-ExpectedHash([string]$SumsFile, [string]$FileName) {
        foreach ($line in (Get-Content -LiteralPath $SumsFile)) {
            $parts = $line.Trim() -split '\s+'
            if ($parts.Count -ge 2 -and $parts[1].TrimStart('*') -ceq $FileName) {
                $hash = $parts[0].ToLowerInvariant()
                if ($hash -cmatch '\A[0-9a-f]{64}\z') { return $hash }
                return $null
            }
        }
        return $null
    }

    # Test-OnPath reports whether $Dir is one of the ;-separated entries in
    # $PathValue. Entries may contain %VARIABLES% and trailing backslashes.
    function Test-OnPath([string]$PathValue, [string]$Dir) {
        if ([string]::IsNullOrEmpty($PathValue)) { return $false }
        $want = $Dir.TrimEnd('\')
        foreach ($entry in ($PathValue -split ';')) {
            if ([string]::IsNullOrWhiteSpace($entry)) { continue }
            $expanded = [Environment]::ExpandEnvironmentVariables($entry.Trim().Trim('"')).TrimEnd('\')
            if ($expanded -ieq $want) { return $true }
        }
        return $false
    }

    # Add-UserPath appends $Dir to the current user's PATH unless it is
    # already there. It returns $true if it changed anything.
    function Add-UserPath([string]$Dir) {
        # The user PATH is read and written straight from the registry so
        # entries such as %USERPROFILE%\bin stay as they are. (Reading it with
        # [Environment]::GetEnvironmentVariable would expand them, and writing
        # it back would save them expanded.)
        $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
        try {
            $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
            $raw = ''
            if ($key.GetValueNames() -contains 'Path') {
                $kind = $key.GetValueKind('Path')
                $raw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            }
            if (Test-OnPath $raw $Dir) { return $false }
            if ($kind -ne [Microsoft.Win32.RegistryValueKind]::String -and $kind -ne [Microsoft.Win32.RegistryValueKind]::ExpandString) {
                throw "your user PATH is stored in an unexpected format ($kind), so it was not changed"
            }
            if ([string]::IsNullOrEmpty($raw)) {
                $new = $Dir
            } elseif ($raw.EndsWith(';')) {
                $new = $raw + $Dir
            } else {
                $new = $raw + ';' + $Dir
            }
            $key.SetValue('Path', $new, $kind)
        } finally {
            $key.Close()
        }
        # Tell Windows (Explorer, new terminals) that the environment changed.
        # [Environment]::SetEnvironmentVariable(..., 'User') sends that
        # notification; a short-lived variable is used so PATH itself is
        # not rewritten in expanded form.
        [Environment]::SetEnvironmentVariable('ASKCLEAN_INSTALLER_REFRESH', '1', 'User')
        [Environment]::SetEnvironmentVariable('ASKCLEAN_INSTALLER_REFRESH', $null, 'User')
        return $true
    }

    $tmp = $null
    $partial = $null
    try {
        if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
            throw "this installer is for Windows. On macOS, Linux and FreeBSD run:`n  curl -fsSL https://raw.githubusercontent.com/$Repo/main/install.sh | sh"
        }
        if ($PSVersionTable.PSVersion.Major -lt 5) {
            throw "PowerShell 5.1 or newer is needed (this is $($PSVersionTable.PSVersion)). Download askclean by hand from $GitHub/releases instead."
        }
        # Windows 7, 8 and 8.1 (and Server 2008 R2 to 2012 R2) get the
        # separate build made for them (64-bit Intel/AMD only).
        $legacy = -not (Test-Windows10OrNewer)
        if ($legacy -and [Environment]::OSVersion.Version -lt [Version]'6.1') {
            throw "askclean needs Windows 7 or newer (64-bit Intel/AMD on Windows 7, 8 and 8.1), and this computer has Windows $([Environment]::OSVersion.Version). Nothing was installed."
        }

        # GitHub only accepts TLS 1.2 or newer. Windows PowerShell 5.1 may not
        # offer it by default; add it without removing anything already on.
        try {
            [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
        } catch {
            # Very old .NET without TLS 1.2: the download below will explain.
        }

        $arch = Get-Arch
        if ($legacy -and $arch -ne 'amd64') {
            throw "on Windows 7, 8 and 8.1 askclean needs 64-bit Intel/AMD Windows. Nothing was installed."
        }

        $wanted = $env:ASKCLEAN_VERSION
        if ($null -ne $wanted) { $wanted = $wanted.Trim() }
        if ([string]::IsNullOrEmpty($wanted) -or $wanted -eq 'latest') {
            $tag = Get-LatestTag
            if (-not $tag) {
                throw "could not find the latest askclean release on GitHub. Check your internet connection, or pick a version from $GitHub/releases and run:`n  `$env:ASKCLEAN_VERSION = 'v1.2.3'; irm https://raw.githubusercontent.com/$Repo/main/install.ps1 | iex"
            }
        } elseif ($wanted.StartsWith('v')) {
            $tag = $wanted
        } else {
            $tag = "v$wanted"
        }
        if (-not (Test-Tag $tag)) {
            throw "ASKCLEAN_VERSION=$wanted is not a version number like v1.2.3"
        }
        $version = $tag.Substring(1)

        $installDir = $env:ASKCLEAN_INSTALL_DIR
        # $ownFolder is true for the default folder, which is askclean's alone,
        # so the uninstall advice may say to delete it. A folder chosen with
        # ASKCLEAN_INSTALL_DIR may hold other programs and files: the advice
        # then names only askclean.exe.
        $ownFolder = $false
        if ([string]::IsNullOrWhiteSpace($installDir)) {
            if ([string]::IsNullOrWhiteSpace($env:LOCALAPPDATA)) {
                throw 'LOCALAPPDATA is not set. Choose a folder with $env:ASKCLEAN_INSTALL_DIR = ''C:\full\path'''
            }
            $installDir = Join-Path $env:LOCALAPPDATA 'Programs\askclean'
            $ownFolder = $true
        } else {
            $installDir = $installDir.Trim().Trim('"')
            if (-not [System.IO.Path]::IsPathRooted($installDir)) {
                throw "ASKCLEAN_INSTALL_DIR must be a full path such as C:\Tools\askclean (got: $installDir)"
            }
        }
        $installDir = [System.IO.Path]::GetFullPath($installDir)
        if ($installDir.Length -gt 3) { $installDir = $installDir.TrimEnd('\') }

        $archive = "askclean_${version}_windows_${arch}.zip"
        if ($legacy) { $archive = "askclean_${version}_windows-legacy_${arch}.zip" }
        $base = "$GitHub/releases/download/$tag"

        $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('askclean-install-' + [Guid]::NewGuid().ToString('N'))
        [void][System.IO.Directory]::CreateDirectory($tmp)

        Write-Note "Installing askclean $tag for windows/$arch"
        Write-Note "  downloading $base/$archive"
        $zipPath = Join-Path $tmp $archive
        $sumsPath = Join-Path $tmp 'checksums.txt'
        Save-Url "$base/$archive" $zipPath
        Save-Url "$base/checksums.txt" $sumsPath

        $expected = Get-ExpectedHash $sumsPath $archive
        if (-not $expected) {
            throw "checksums.txt from $base has no valid entry for $archive. Nothing was installed."
        }
        $actual = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -cne $expected) {
            throw "checksum mismatch for ${archive}: the download is damaged or was changed on the way.`n  expected: $expected`n  got:      $actual`nNothing was installed. Please try again later."
        }
        Write-Note "  checksum OK (SHA-256 $actual)"

        $extractDir = Join-Path $tmp 'extract'
        Expand-Archive -LiteralPath $zipPath -DestinationPath $extractDir -Force
        $exe = Join-Path $extractDir 'askclean.exe'
        if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) {
            throw "$archive does not contain askclean.exe. Nothing was installed."
        }

        if (Test-Path -LiteralPath $installDir -PathType Leaf) {
            throw "$installDir is a file, not a folder. Nothing was installed."
        }
        [void][System.IO.Directory]::CreateDirectory($installDir)
        $dest = Join-Path $installDir 'askclean.exe'
        if (Test-Path -LiteralPath $dest -PathType Container) {
            throw "$dest is a folder, so askclean cannot be installed there. Nothing was changed."
        }

        # Copy next to the destination, then swap it into place, so an
        # interrupted install never leaves a half-written askclean.exe.
        $partial = Join-Path $installDir ('.askclean-install-' + [Guid]::NewGuid().ToString('N') + '.tmp')
        try {
            Copy-Item -LiteralPath $exe -Destination $partial
            Move-Item -LiteralPath $partial -Destination $dest -Force
            $partial = $null
        } catch {
            throw "could not put askclean.exe into $installDir. If askclean is running, close it and run the installer again. ($($_.Exception.Message))"
        }
        try {
            Unblock-File -LiteralPath $dest
        } catch {
            # Not marked as downloaded from the internet; nothing to do.
        }

        Write-Note ''
        Write-Note "askclean was installed to $dest"
        try {
            $reported = & $dest version
            if ($LASTEXITCODE -eq 0 -and $reported) {
                Write-Note "  $(@($reported)[0])"
            } elseif ($LASTEXITCODE -ne 0) {
                Write-Warning "askclean was copied, but it did not start correctly (exit code $LASTEXITCODE). To remove it again, delete $dest"
            }
        } catch {
            Write-Warning "askclean was copied, but it did not start on this computer: $($_.Exception.Message). To remove it again, delete $dest"
        }

        # $pathState: 'kept' (the person asked to leave PATH alone), 'added'
        # (this installer added the folder) or 'there' (it was already on it).
        if ($env:ASKCLEAN_NO_MODIFY_PATH -eq '1') {
            $pathState = 'kept'
            Write-Note ''
            Write-Note "Your PATH was not changed (ASKCLEAN_NO_MODIFY_PATH=1). Add this folder to it to run askclean from anywhere:"
            Write-Note "  $installDir"
        } elseif (Add-UserPath $installDir) {
            $pathState = 'added'
            Write-Note "  added $installDir to your user PATH"
        } else {
            $pathState = 'there'
            Write-Note "  $installDir is already on your user PATH"
        }

        # Let this window find askclean too.
        $sessionPath = [string]$env:Path
        if (-not (Test-OnPath $sessionPath $installDir)) {
            $env:Path = $sessionPath.TrimEnd(';') + ';' + $installDir
        }
        $found = Get-Command askclean -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($null -ne $found -and $found.Path -and -not ([System.IO.Path]::GetFullPath($found.Path) -ieq $dest)) {
            Write-Warning "another askclean at $($found.Path) comes first on your PATH, so typing askclean runs that one. Remove it, or run this one as: $dest"
        }

        Write-Note ''
        if ($pathState -eq 'added') {
            Write-Note 'Open a new terminal window so it picks up the new PATH.'
        }
        if ($ownFolder) {
            if ($pathState -eq 'kept') {
                Write-Note "To uninstall later, delete the folder $installDir"
            } else {
                Write-Note "To uninstall later, delete the folder $installDir and remove it from your user PATH."
            }
        } else {
            # Never advise deleting a folder the person chose: it may hold
            # their other programs and files.
            Write-Note "To uninstall later, delete $dest"
            if ($pathState -eq 'added') {
                Write-Note "If nothing else in $installDir needs it, you can also remove that folder from your user PATH."
            }
        }
        Write-Note ''
        Write-Note 'askclean never deletes anything without asking you first. Run: askclean'
    } catch {
        Write-Problem $_.Exception.Message
        # Exit with an error code when run as a script file
        # (powershell -File install.ps1). When piped into Invoke-Expression,
        # `exit` would close the PowerShell window, so it just stops instead.
        $scriptFile = Get-Variable -Name PSCommandPath -ValueOnly -ErrorAction SilentlyContinue
        if ($scriptFile) { exit 1 }
    } finally {
        if ($partial -and (Test-Path -LiteralPath $partial)) {
            Remove-Item -LiteralPath $partial -Force -ErrorAction SilentlyContinue
        }
        if ($tmp -and (Test-Path -LiteralPath $tmp)) {
            Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}
