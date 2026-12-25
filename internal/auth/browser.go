package auth

import (
	"fmt"
	"os/exec"
	"runtime"
)

// OpenBrowser opens url in the platform default browser.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if _, err := exec.LookPath("xdg-open"); err == nil {
			cmd = exec.Command("xdg-open", url)
		} else if _, err := exec.LookPath("gio"); err == nil {
			cmd = exec.Command("gio", "open", url)
		} else {
			return fmt.Errorf("no xdg-open/gio; open manually: %s", url)
		}
	}
	return cmd.Start()
}

// APIKeyConsoleURL returns the vendor API-key console URL for browser-assisted login.
func APIKeyConsoleURL(provider string) string {
	switch NormalizeProvider(provider) {
	case "openai":
		return "https://platform.openai.com/api-keys"
	case "anthropic":
		return "https://console.anthropic.com/settings/keys"
	case "xai":
		return "https://console.x.ai/"
	case "openrouter":
		return "https://openrouter.ai/settings/keys"
	case "google":
		return "https://aistudio.google.com/apikey"
	default:
		return ""
	}
}
