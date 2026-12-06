package main

import (
	"fmt"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Muting happens at the source (the app's own settings or macOS's
// per-app Notifications pane), never by writing to usernoted's db.

// statusMsg is a one-shot line shown in place of the help footer.
type statusMsg string

// bundleID strips the "_system_center_:" prefix usernoted puts on some
// system agents, leaving a plain bundle identifier.
func bundleID(app string) string {
	return strings.TrimPrefix(app, "_system_center_:")
}

func isFirefox(bundle string) bool {
	return strings.HasPrefix(bundle, "org.mozilla.firefox")
}

// firefoxSite pulls the site out of a Firefox web notification, whose
// subtitle is "via example.com".
func firefoxSite(n notification) string {
	return strings.TrimSpace(strings.TrimPrefix(n.Subtitle, "via "))
}

// systemSettingsCmd opens macOS System Settings > Notifications on the
// given app, where its notifications can be turned off.
func systemSettingsCmd(n notification) tea.Cmd {
	bundle := bundleID(n.App)
	return func() tea.Msg {
		url := "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=" + bundle
		if err := exec.Command("open", url).Run(); err != nil {
			return statusMsg("could not open System Settings: " + err.Error())
		}
		return statusMsg("opened System Settings › Notifications for " + bundle)
	}
}

// muteSourceCmd opens the most specific place to stop this kind of
// notification. Firefox web notifications are per-site, so it opens
// Firefox's privacy prefs (Permissions › Notifications › Settings…) and
// copies the site to the clipboard for its search box. Everything else
// goes to the app's macOS Notifications settings.
func muteSourceCmd(n notification) tea.Cmd {
	bundle := bundleID(n.App)
	if !isFirefox(bundle) {
		return systemSettingsCmd(n)
	}
	site := firefoxSite(n)
	return func() tea.Msg {
		if err := exec.Command("open", "-b", bundle, "about:preferences#privacy").Run(); err != nil {
			return statusMsg("could not open Firefox settings: " + err.Error())
		}
		if site == "" {
			return statusMsg("Firefox: Permissions › Notifications › Settings… to block the site")
		}
		pb := exec.Command("pbcopy")
		pb.Stdin = strings.NewReader(site)
		if err := pb.Run(); err != nil {
			return statusMsg(fmt.Sprintf("Firefox: Permissions › Notifications › Settings… → block %s", site))
		}
		return statusMsg(fmt.Sprintf("Firefox: Permissions › Notifications › Settings… → paste %s (copied), set Block", site))
	}
}
