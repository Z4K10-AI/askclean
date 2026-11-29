package rules

import (
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// windowsRules are the rules that only make sense on Windows. Patterns use
// forward slashes; they are converted to backslashes when matched.
func windowsRules() []Rule {
	win := func(r Rule) Rule {
		r.OS = onOS(winOS)
		return r
	}
	const storageSettings = "Settings > System > Storage > Temporary files"
	return []Rule{
		win(Rule{
			// The Temp folder itself must stay: apps expect it to exist. So
			// the item covers everything inside it, but only what nothing
			// touched for a week: documents opened from a zip file or an
			// email are unpacked here, and people edit and save them there.
			ID: "win-temp", Title: "Temporary files older than a week",
			Paths:    []string{"%LOCALAPPDATA%/Temp/*"},
			MinAge:   7 * 24 * time.Hour,
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Temporary files that apps and installers created and nothing has changed for at least a week. Many apps never remove theirs.",
			Effect: "Apps create new temporary files when they need them. Anything created or changed in the last 7 days is left out, because an app may still use it or you may have saved a document opened from a zip file there. A file an app still has open cannot be moved to the Recycle Bin; skip it when askclean asks.",
			Reason: "Windows' own clean-up removes the same kind of files, and it also leaves the last week's alone.",
			Advice: "Close other apps first. " + storageSettings + " does the same.",
		}),
		win(Rule{
			ID: "win-crash-dumps", Title: "App crash dumps",
			Paths:    []string{"%LOCALAPPDATA%/CrashDumps/*"},
			Category: core.CatLogs, Risk: core.RiskSafe, Regen: core.RegenNo, Recommend: core.RecDelete,
			What:   "Memory snapshots saved when an app crashed. Only useful to developers investigating the crash.",
			Effect: "You can no longer send those old crashes to a developer.",
			Reason: "They are rarely needed and can be hundreds of MB each.",
		}),
		win(Rule{
			ID: "win-error-reports", Title: "Windows error reports",
			Paths:    []string{"%LOCALAPPDATA%/Microsoft/Windows/WER/*"},
			Category: core.CatLogs, Risk: core.RiskSafe, Regen: core.RegenNo, Recommend: core.RecDelete,
			What:   "Problem reports Windows Error Reporting collected about crashed or hung apps.",
			Effect: "Old reports are gone; new problems are still reported.",
			Reason: "They are only useful for troubleshooting and pile up over time.",
		}),
		win(Rule{
			ID: "win-system-error-reports", Title: "System error reports",
			Paths:    []string{"%ProgramData%/Microsoft/Windows/WER"},
			Category: core.CatLogs, Risk: core.RiskSafe, Regen: core.RegenNo, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Problem reports and memory dumps Windows collected for the whole computer.",
			Effect: "Old reports are gone; new problems are still reported.",
			Reason: "It is a system folder, so it needs administrator rights to clean.",
			Advice: storageSettings + " (tick 'Windows error reports and feedback diagnostics'), or Disk Cleanup > Clean up system files.",
		}),
		win(Rule{
			ID: "win-thumbnail-cache", Title: "Thumbnail cache",
			Paths:    []string{"%LOCALAPPDATA%/Microsoft/Windows/Explorer/thumbcache_*.db"},
			Kind:     FileKind,
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Small preview pictures File Explorer made of your photos, videos and documents.",
			Effect: "Previews are made again when you open a folder.",
			Reason: "File Explorer keeps these files open, so they cannot be removed directly.",
			Advice: "Open Disk Cleanup (search for it in Start), tick 'Thumbnails' and click OK.",
		}),
		win(Rule{
			ID: "win-shader-caches", Title: "Graphics shader caches",
			Paths: []string{"%LOCALAPPDATA%/D3DSCache", "%LOCALAPPDATA%/NVIDIA/DXCache", "%LOCALAPPDATA%/NVIDIA/GLCache",
				"~/AppData/LocalLow/NVIDIA/PerDriverVersion/DXCache", "~/AppData/LocalLow/NVIDIA/PerDriverVersion/GLCache",
				"%LOCALAPPDATA%/AMD/DxCache", "%LOCALAPPDATA%/AMD/DxcCache", "%LOCALAPPDATA%/AMD/VkCache", "%LOCALAPPDATA%/AMD/GLCache"},
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Pre-compiled graphics code (shaders) that DirectX and your graphics driver keep so games and apps start faster.",
			Effect: "Games may stutter a little the first time they run again while the shaders are rebuilt.",
			Reason: reasonCache,
			Advice: "Close games and 3D apps first.",
		}),
		win(Rule{
			ID: "win-inet-cache", Title: "Internet Explorer and Office web cache",
			Paths:    []string{"%LOCALAPPDATA%/Microsoft/Windows/INetCache"},
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Web pages and files cached by Windows' older web engine, which Office, Outlook and many other apps still use.",
			Effect: "Pages and add-ins load a little slower the first time. Outlook also keeps attachments you opened here, so an attachment you edited and saved only here would be lost.",
			Reason: "Windows keeps these files in use and in hidden folders, so its own clean-up should remove them.",
			Advice: storageSettings + " (tick 'Temporary Internet Files'), or Disk Cleanup. If you edited an Outlook attachment you opened, save it somewhere else first.",
		}),
		win(Rule{
			ID: "win-system-temp", Title: "Windows temporary files",
			Paths:    []string{"%SystemRoot%/Temp"},
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Temporary files Windows itself, its updates and installers made, kept in the Windows folder.",
			Effect: "Windows creates new ones when it needs them.",
			Reason: "It is a system folder, so it needs administrator rights and Windows' own clean-up.",
			Advice: storageSettings + " (tick 'Temporary files'), or Disk Cleanup > Clean up system files.",
		}),
		win(Rule{
			ID: "win-visual-studio-packages", Title: "Visual Studio installer cache",
			Paths:    []string{"%ProgramData%/Microsoft/VisualStudio/Packages"},
			Category: core.CatInstaller, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Setup files the Visual Studio Installer keeps after installing Visual Studio or Build Tools, so it can repair and update them.",
			Effect: "Visual Studio keeps working; a repair or an update downloads the files it needs again.",
			Reason: "The installer owns this folder and needs administrator rights to change it, so let it remove the files.",
			Advice: "Open the Visual Studio Installer, choose Modify, and on the Installation locations tab turn off keeping the download cache (tick 'Remove downloaded setup files after installation'), then Modify again.",
		}),
		win(Rule{
			ID: "win-installers-downloads", Title: "Installers in Downloads", Group: "Installers in Downloads",
			Paths: []string{"~/Downloads/*.exe", "~/Downloads/*.msi", "~/Downloads/*.msix", "~/Downloads/*.msixbundle",
				"~/Downloads/*.appx", "~/Downloads/*.appxbundle", "~/Downloads/*.iso"},
			Each: true, Kind: FileKind,
			Category: core.CatInstaller, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   whatInstaller,
			Effect: effectInstaller,
			Reason: reasonInstaller,
			Advice: "If this is a portable program you run straight from Downloads (not an installer), keep it or move it somewhere else first.",
		}),
		win(Rule{
			ID: "win-ios-backups", Title: "iPhone and iPad backups", Group: "iPhone and iPad backups",
			Paths: []string{"%APPDATA%/Apple Computer/MobileSync/Backup/*", "~/Apple/MobileSync/Backup/*"},
			Each:  true, Kind: DirKind, Label: iosBackupLabel,
			Category: core.CatMedia, Risk: core.RiskCareful, Regen: core.RegenNo, Recommend: core.RecReview,
			What:   "A full backup of an iPhone or iPad made by iTunes or Apple Devices: photos, messages, app data and settings.",
			Effect: "This backup is gone for good. If it is the only copy of a device's data (for example an old phone you no longer have), that data is lost.",
			Reason: "Old backups of devices you no longer use can be large, but check you do not need them first. Moving it to an external drive is a good middle way.",
			Advice: "iTunes > Edit > Preferences > Devices (or the Apple Devices app) shows each backup's date and can delete it.",
		}),
		win(Rule{
			ID: "win-ios-updates", Title: "iPhone and iPad software updates", Group: "iPhone and iPad software updates",
			Paths: []string{"%APPDATA%/Apple Computer/iTunes/iPhone Software Updates/*.ipsw",
				"%APPDATA%/Apple Computer/iTunes/iPad Software Updates/*.ipsw"},
			Each: true, Kind: FileKind,
			Category: core.CatInstaller, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "A copy of iOS or iPadOS that iTunes downloaded to update or restore a device.",
			Effect: "iTunes downloads it again if you update or restore a device with it.",
			Reason: reasonInstaller,
		}),
		win(Rule{
			ID: "win-recycle-bin", Title: "Recycle Bin",
			Paths:    []string{"%SystemDrive%/$Recycle.Bin"},
			Category: core.CatTrash, Risk: core.RiskCaution, Regen: core.RegenNo, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Files you already deleted. They still take space until the Recycle Bin is emptied.",
			Effect: "Emptying the Recycle Bin removes these files for good.",
			Reason: "Look through it once before emptying, in case something was deleted by mistake.",
			Advice: "Right-click the Recycle Bin on the desktop > Empty Recycle Bin. Only your own deleted files can be measured, so the real size may be bigger.",
		}),
		win(Rule{
			ID: "win-windows-old", Title: "Previous Windows installation",
			Paths:    []string{"%SystemDrive%/Windows.old"},
			Category: core.CatInstaller, Risk: core.RiskCaution, Regen: core.RegenNo, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Your previous version of Windows, kept after a big Windows update so you can go back to it.",
			Effect: "You can no longer go back to the previous version of Windows. Windows removes it by itself after about 10 days.",
			Reason: "It needs Windows' own clean-up; it cannot be deleted like a normal folder.",
			Advice: storageSettings + " > tick 'Previous Windows installation(s)', or Disk Cleanup > Clean up system files.",
		}),
		win(Rule{
			ID: "win-update-cache", Title: "Windows Update downloads",
			Paths:    []string{"%SystemRoot%/SoftwareDistribution/Download"},
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Update files Windows Update downloaded. Installed updates no longer need them.",
			Effect: "Windows downloads updates again if it still needs them.",
			Reason: "It is a system folder, so it needs Windows' own clean-up.",
			Advice: storageSettings + " > tick 'Windows Update Cleanup', or Disk Cleanup > Clean up system files.",
		}),
		win(Rule{
			ID: "win-delivery-optimization", Title: "Delivery Optimization files",
			Paths:    []string{"%SystemRoot%/ServiceProfiles/NetworkService/AppData/Local/Microsoft/Windows/DeliveryOptimization"},
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Pieces of updates Windows keeps to share with other computers on your network.",
			Effect: "Nothing you use changes.",
			Reason: "It is a system folder, so it needs Windows' own clean-up.",
			Advice: storageSettings + " > tick 'Delivery Optimization Files'.",
		}),
		win(Rule{
			ID: "win-hibernation-file", Title: "Hibernation file",
			Paths:    []string{"%SystemDrive%/hiberfil.sys"},
			Kind:     FileKind,
			Category: core.CatCache, Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "The file where Windows saves your open apps when the computer hibernates. It is often as big as a large part of your memory (RAM).",
			Effect: "Hibernation and Fast Startup stop working until you turn them back on.",
			Reason: "Only worth removing if you never use hibernation.",
			Advice: "In a terminal opened as administrator run `powercfg /hibernate off` (and `powercfg /hibernate on` to undo).",
		}),
		win(Rule{
			ID: "win-docker-desktop", Title: "Docker Desktop disk",
			Paths:    []string{"%LOCALAPPDATA%/Docker/wsl"},
			Category: core.CatVM, Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "The virtual disk where Docker Desktop keeps all your images, containers, volumes and build cache.",
			Effect: "Deleting it by hand removes every container, image and volume, including any databases stored in volumes.",
			Reason: "Docker can remove only what is unused, which is safer.",
			Advice: "Run `docker system df` to see what uses space, then `docker system prune -a` to remove stopped containers, unused images and build cache (add `--volumes` only if you do not need the data in unused volumes). The disk file may not shrink by itself afterwards: quit Docker Desktop, run `wsl --shutdown`, then compact the .vhdx file in this folder with `Optimize-VHD -Path <file> -Mode Full` in an administrator PowerShell (or with diskpart's `compact vdisk`). Do not use Troubleshoot > Clean / Purge data or Reset to factory defaults to free space: they erase every image, container and volume.",
		}),
		win(Rule{
			ID: "win-wsl-disks", Title: "WSL Linux disks", Group: "WSL Linux disks",
			Paths: []string{"%LOCALAPPDATA%/Packages/*/LocalState/ext4.vhdx", "%LOCALAPPDATA%/wsl/*/ext4.vhdx"},
			Each:  true, Kind: FileKind, Label: wslLabel,
			Category: core.CatVM, Risk: core.RiskCareful, Regen: core.RegenNo, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "The virtual disk of a Linux distribution installed with WSL, holding all its files.",
			Effect: "Unregistering a distribution deletes everything inside it for good.",
			Reason: "WSL must remove its own disks. The disk also does not shrink by itself when you delete files inside Linux.",
			Advice: "List distributions with `wsl --list --verbose`. Remove one you no longer need with `wsl --unregister <name>` (this deletes all its files). To shrink a disk after cleaning inside Linux, run `wsl --shutdown` and then `wsl --manage <name> --set-sparse true`.",
		}),
		win(Rule{
			ID: "win-nvidia-installers", Title: "NVIDIA driver installers",
			Paths:    []string{"%ProgramData%/NVIDIA Corporation/Downloader"},
			Category: core.CatInstaller, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Graphics driver installers NVIDIA's app downloaded and kept after updating.",
			Effect: "The installed driver keeps working.",
			Reason: "It is a system folder, so it needs administrator rights to clean.",
			Advice: "Open this folder in File Explorer and delete the folders inside it (Windows asks for administrator permission).",
		}),
		win(Rule{
			ID: "win-storage-sense", Title: "Windows clean-up tools",
			Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
			What:   "Windows' own clean-up for system files askclean leaves alone.",
			Effect: "Windows shows what each option removes before doing it.",
			Reason: "System files need administrator rights and Windows' own tools.",
			Advice: storageSettings + ", or Disk Cleanup > Clean up system files, removes Windows Update leftovers, old Windows installations, Delivery Optimization files and more. Storage Sense (same page) can do it automatically.",
		}),
	}
}
