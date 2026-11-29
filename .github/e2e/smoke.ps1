# End-to-end smoke test for Windows: runs the real askclean.exe with a
# throwaway user profile, really moves a fake npm cache to the Recycle Bin,
# checks nothing else changed, and puts it back with `askclean undo`.
# Works in Windows PowerShell 5.1 and PowerShell 7.
# Usage: smoke.ps1 -Bin C:\path\to\askclean.exe
param([Parameter(Mandatory = $true)][string]$Bin)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$work = Join-Path ([IO.Path]::GetTempPath()) ("askclean-smoke-" + [guid]::NewGuid())
$profileDir = Join-Path $work 'home'
New-Item -ItemType Directory -Force -Path $profileDir | Out-Null
$env:USERPROFILE = $profileDir
$env:HOME = $profileDir
$env:LOCALAPPDATA = Join-Path $profileDir 'AppData\Local'
$env:APPDATA = Join-Path $profileDir 'AppData\Roaming'
New-Item -ItemType Directory -Force -Path $env:LOCALAPPDATA, $env:APPDATA | Out-Null

$cache = Join-Path $env:LOCALAPPDATA 'npm-cache'
New-Item -ItemType Directory -Force -Path $cache | Out-Null
$blob = Join-Path $cache 'blob'
[IO.File]::WriteAllBytes($blob, (New-Object byte[] (3MB)))
$keep = Join-Path $profileDir 'Documents\keep.txt'
New-Item -ItemType Directory -Force -Path (Split-Path $keep) | Out-Null
Set-Content -Path $keep -Value 'must stay'

function Fail([string]$why) { throw "SMOKE FAIL: $why" }
$script:out = ''
function Run([string]$stdin, [string[]]$argList) {
	$script:out = ($stdin | & $Bin @argList 2>&1 | Out-String)
	$code = $LASTEXITCODE
	Write-Output $script:out
	if ($code -ne 0) { Fail "askclean $($argList -join ' ') exited with $code" }
}
function Has([string]$text) { if (-not $script:out.Contains($text)) { Fail "output lacks: $text" } }

try {
	Write-Output '== read-only commands'
	Run '' @('version')
	Run '' @('help'); Has 'never deletes anything without asking'
	Run '' @('rules') | Out-Null
	Run '' @('status')
	Run '' @('scan', '--min-size', '1MB'); Has 'npm'

	Write-Output '== dry run changes nothing'
	Run "d`nyes`n" @('--dry-run', '--min-size', '1MB'); Has 'DRY RUN'
	if (-not (Test-Path $blob)) { Fail 'a dry run removed the cache' }

	Write-Output '== anything but yes cancels'
	Run "d`ny`n" @('--min-size', '1MB')
	if (-not (Test-Path $blob)) { Fail "'y' was taken as yes" }

	Write-Output '== yes moves it to the Recycle Bin'
	Run "d`nyes`n" @('--min-size', '1MB'); Has 'Recycle Bin'
	if (Test-Path $cache) { Fail 'the cache is still there after yes' }
	if (-not (Test-Path $keep)) { Fail 'a file that was not chosen is gone' }

	Write-Output '== undo puts it back'
	Run "all`nyes`n" @('undo')
	if (-not (Test-Path $blob)) { Fail 'undo did not put the cache back' }
	Write-Output 'SMOKE OK'
}
finally {
	Remove-Item -Recurse -Force -Path $work -ErrorAction SilentlyContinue
}
