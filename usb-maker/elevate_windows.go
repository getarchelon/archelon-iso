package main

import (
	"os"
	"strings"
	"syscall"
)

// runElevated runs this program again with the given arguments as administrator (the
// UAC prompt) and waits for it.
func runElevated(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var cmdline []string
	for _, a := range args {
		cmdline = append(cmdline, syscall.EscapeArg(a))
	}
	ps := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "$p = Start-Process -FilePath " + ps(exe) + " -ArgumentList " + ps(strings.Join(cmdline, " ")) +
		" -Verb RunAs -Wait -PassThru -WindowStyle Hidden; exit $p.ExitCode"
	return powershell(script).Run()
}
