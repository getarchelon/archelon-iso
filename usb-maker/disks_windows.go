package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func powershell(script string) *exec.Cmd {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

func listDisks() ([]Disk, error) {
	// USB and SD disks that Windows doesn't boot or run from.
	out, err := powershell(`$ErrorActionPreference = 'Stop'
ConvertTo-Json -Compress -InputObject @(Get-Disk | Where-Object {
  -not $_.IsBoot -and -not $_.IsSystem -and -not $_.IsReadOnly -and
  @('USB', 'SD', 'MMC') -contains "$($_.BusType)"
} | ForEach-Object { @{ Number = $_.Number; Name = "$($_.FriendlyName)"; Size = $_.Size; Bus = "$($_.BusType)" } })`).Output()
	if err != nil {
		return nil, fmt.Errorf("Get-Disk: %w", err)
	}
	var raw []struct {
		Number int
		Name   string
		Size   int64
		Bus    string
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		if err := json.Unmarshal([]byte(s), &raw); err != nil {
			return nil, fmt.Errorf("Get-Disk: %w", err)
		}
	}
	var disks []Disk
	for _, r := range raw {
		if r.Size == 0 {
			continue
		}
		d := Disk{ID: fmt.Sprint(r.Number), Name: r.Name, Size: r.Size, Bus: strings.ToLower(r.Bus)}
		d.describe()
		d.Label = fmt.Sprintf("%s, %s (disk %d)", strings.TrimSpace(r.Name), humanSize(r.Size), r.Number)
		disks = append(disks, d)
	}
	return disks, nil
}

// prepareDisk removes the stick's partitions, so Windows has no volume mounted on it
// that would block raw writes. (Clear-Disk refuses a disk that was never initialised;
// that one has nothing mounted anyway.)
func prepareDisk(d *Disk) error {
	_ = powershell("Clear-Disk -Number " + d.ID + " -RemoveData -RemoveOEM -Confirm:$false").Run()
	return nil
}

func physical(d *Disk) string { return `\\.\PhysicalDrive` + d.ID }

func openDiskWrite(d *Disk) (*os.File, error) { return os.OpenFile(physical(d), os.O_RDWR, 0) }
func openDiskRead(d *Disk) (*os.File, error)  { return os.Open(physical(d)) }

// Let Windows read the new partition table, so the stick shows up straight away.
func finishDisk(d *Disk) { _ = powershell("Update-Disk -Number " + d.ID).Run() }

// syncDisk flushes what was written to the stick.
func syncDisk(f *os.File) error { return f.Sync() }
