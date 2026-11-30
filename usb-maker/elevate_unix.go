//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// runElevated runs this program again with the given arguments as root and waits.
func runElevated(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return exec.Command(exe, args...).Run()
	}
	if runtime.GOOS == "darwin" {
		// The standard macOS password dialog.
		quoted := []string{shellQuote(exe)}
		for _, a := range args {
			quoted = append(quoted, shellQuote(a))
		}
		script := `do shell script "` + appleEscape(strings.Join(quoted, " ")) + `" with administrator privileges ` +
			`with prompt "Archelon USB Maker needs your password to write to the USB stick."`
		return exec.Command("osascript", "-e", script).Run()
	}
	if _, err := exec.LookPath("pkexec"); err != nil {
		return errors.New("writing needs root and pkexec isn't installed: run this app with sudo")
	}
	return exec.Command("pkexec", append([]string{exe}, args...)...).Run()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func appleEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
