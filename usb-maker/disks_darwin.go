package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var (
	diskLineRe = regexp.MustCompile(`(?m)^(/dev/disk\d+) \(external, physical\):`)
	bytesRe    = regexp.MustCompile(`\((\d+) Bytes\)`)
)

func diskInfo(dev string) map[string]string {
	out, err := exec.Command("diskutil", "info", dev).Output()
	info := map[string]string{}
	if err != nil {
		return info
	}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			info[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return info
}

func listDisks() ([]Disk, error) {
	out, err := exec.Command("diskutil", "list", "external", "physical").Output()
	if err != nil {
		return nil, fmt.Errorf("diskutil: %w", err)
	}
	// The disk macOS itself runs from, even when that is an external drive.
	boot := diskInfo("/")["Part of Whole"]
	var disks []Disk
	for _, m := range diskLineRe.FindAllStringSubmatch(string(out), -1) {
		dev := m[1]
		if boot != "" && "/dev/"+boot == dev {
			continue
		}
		info := diskInfo(dev)
		if info["Read-Only Media"] == "Yes" {
			continue
		}
		var size int64
		if b := bytesRe.FindStringSubmatch(info["Disk Size"]); b != nil {
			size, _ = strconv.ParseInt(b[1], 10, 64)
		}
		if size == 0 {
			continue
		}
		d := Disk{ID: dev, Size: size, Bus: strings.ToLower(info["Protocol"]), Name: info["Device / Media Name"]}
		d.describe()
		disks = append(disks, d)
	}
	return disks, nil
}

func prepareDisk(d *Disk) error {
	if b, err := exec.Command("diskutil", "unmountDisk", "force", d.ID).CombinedOutput(); err != nil {
		return fmt.Errorf("couldn't unmount %s: %s", d.ID, strings.TrimSpace(string(b)))
	}
	return nil
}

// The raw device (/dev/rdiskN) skips the buffer cache: far faster, and reads come
// from the stick itself.
func rawPath(d *Disk) string { return strings.Replace(d.ID, "/dev/disk", "/dev/rdisk", 1) }

func openDiskWrite(d *Disk) (*os.File, error) { return os.OpenFile(rawPath(d), os.O_WRONLY, 0) }
func openDiskRead(d *Disk) (*os.File, error)  { return os.Open(rawPath(d)) }

func finishDisk(d *Disk) { _ = exec.Command("diskutil", "eject", d.ID).Run() }
