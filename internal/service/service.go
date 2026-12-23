package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Install registers OS-native host reboot recovery (O15):
// - Linux: systemd unit rem-cluster.service (+ enables docker.service)
// - Windows: Task Scheduler startup/logon task
// - macOS: ~/Library/LaunchAgents/com.stargazer.rem.plist
func Install(remHome string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		exe = "remctl"
	}

	switch runtime.GOOS {
	case "linux":
		unit := fmt.Sprintf(`[Unit]
Description=Project Rem Star Cluster Orchestrator
After=docker.service network-online.target
Requires=docker.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%s --dir %s up --wait
ExecStop=%s --dir %s down
TimeoutStartSec=300

[Install]
WantedBy=multi-user.target
`, exe, remHome, exe, remHome)
		unitPath := "/etc/systemd/system/rem-cluster.service"
		if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
			return "", fmt.Errorf("write systemd unit (try running with sudo): %w", err)
		}
		_ = exec.Command("systemctl", "daemon-reload").Run()
		_ = exec.Command("systemctl", "enable", "docker.service").Run()
		if err := exec.Command("systemctl", "enable", "rem-cluster.service").Run(); err != nil {
			return "", fmt.Errorf("systemctl enable rem-cluster.service: %w", err)
		}
		return "Installed and enabled systemd unit /etc/systemd/system/rem-cluster.service", nil

	case "darwin":
		home, _ := os.UserHomeDir()
		plistDir := filepath.Join(home, "Library", "LaunchAgents")
		_ = os.MkdirAll(plistDir, 0o755)
		plistPath := filepath.Join(plistDir, "com.stargazer.rem.plist")
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key><string>com.stargazer.rem</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>--dir</string>
        <string>%s</string>
        <string>up</string>
        <string>--wait</string>
    </array>
    <key>RunAtLoad</key><true/>
</dict>
</plist>
`, exe, remHome)
		if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
			return "", err
		}
		_ = exec.Command("launchctl", "load", "-w", plistPath).Run()
		return "Installed macOS LaunchAgent " + plistPath, nil

	case "windows":
		taskCmd := fmt.Sprintf(`"%s" --dir "%s" up --wait`, exe, remHome)
		cmd := exec.Command("schtasks", "/Create", "/F", "/SC", "ONLOGON", "/TN", "ProjectRemCluster", "/TR", taskCmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("schtasks create failed: %s (%w)", string(out), err)
		}
		return "Registered Windows Task Scheduler auto-start task 'ProjectRemCluster'", nil

	default:
		return "", fmt.Errorf("unsupported OS for service installation: %s", runtime.GOOS)
	}
}

func Uninstall() (string, error) {
	switch runtime.GOOS {
	case "linux":
		_ = exec.Command("systemctl", "disable", "rem-cluster.service").Run()
		_ = os.Remove("/etc/systemd/system/rem-cluster.service")
		_ = exec.Command("systemctl", "daemon-reload").Run()
		return "Removed systemd unit rem-cluster.service", nil
	case "darwin":
		home, _ := os.UserHomeDir()
		plistPath := filepath.Join(home, "Library", "LaunchAgents", "com.stargazer.rem.plist")
		_ = exec.Command("launchctl", "unload", "-w", plistPath).Run()
		_ = os.Remove(plistPath)
		return "Removed macOS LaunchAgent", nil
	case "windows":
		_ = exec.Command("schtasks", "/Delete", "/F", "/TN", "ProjectRemCluster").Run()
		return "Removed Windows Task Scheduler task 'ProjectRemCluster'", nil
	default:
		return "", fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
}
