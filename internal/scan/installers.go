package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// installerRules are the rules that list installers in the Downloads folder.
var installerRules = map[string]bool{
	"mac-installers-downloads":  true,
	"win-installers-downloads":  true,
	"unix-installers-downloads": true,
}

// checkInstalledApps: only on macOS can askclean tell from an installer's
// name whether its app is installed; tests turn it on elsewhere.
var checkInstalledApps = runtime.GOOS == "darwin"

// DescribeInstallers makes the notes of the "Installers in Downloads" items
// from rules.Detect more useful: each says when it was downloaded, and on
// macOS a .dmg or .pkg also says whether its app is installed. Installed:
// the suggestion stays "delete". Not installed: "keep" if it was downloaded
// within the last year (it may not be installed yet), else "review".
func DescribeInstallers(items []core.Item, home string) {
	for i := range items {
		it := &items[i]
		if !installerRules[it.RuleID] || len(it.Paths) != 1 {
			continue
		}
		fi, err := os.Lstat(it.Paths[0])
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		month := fi.ModTime().Format("January 2006")
		it.What += " Downloaded in " + month + "."
		name := filepath.Base(it.Paths[0])
		ext := strings.ToLower(filepath.Ext(name))
		if !checkInstalledApps || (ext != ".dmg" && ext != ".pkg") {
			continue
		}
		app := installerAppName(name)
		if where, ok := installedApp(app+".app", home); ok {
			it.What += fmt.Sprintf(" %s is already installed in %s.", app, display(filepath.Dir(where), home))
			it.Reason = app + " is installed, so its installer is no longer needed; it can be downloaded again if you ever need it."
			continue
		}
		if now().Sub(fi.ModTime()) <= staleAfter {
			it.Recommend = core.RecKeep
			it.Reason = fmt.Sprintf("askclean found no installed app called %s, and you downloaded this in %s, so you may still want to install it. Delete it if you no longer do.", app, month)
		} else {
			it.Recommend = core.RecReview
			it.Reason = fmt.Sprintf("askclean found no installed app called %s, and you downloaded this in %s, over a year ago. If you no longer want the app, delete it.", app, month)
		}
	}
}
