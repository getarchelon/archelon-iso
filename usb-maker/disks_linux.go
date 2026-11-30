package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// lsblk prints booleans as true/false, "1"/"0" or 1/0 depending on its version.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), `"`)
	*b = s == "true" || s == "1"
	return nil
}

// flexInt: lsblk -b prints sizes as numbers, or as strings in some versions.
type flexInt int64

func (n *flexInt) UnmarshalJSON(data []byte) error {
	var v int64
	_, err := fmt.Sscan(strings.Trim(string(data), `"`), &v)
	*n = flexInt(v)
	return err
}

// Mount points that mean "this is the running system's disk".
var systemMounts = map[string]bool{"/": true, "/boot": true, "/boot/efi": true, "/efi": true,
	"/home": true, "/usr": true, "/var": true, "[SWAP]": true}

func listDisks() ([]Disk, error) {
	out, err := exec.Command("lsblk", "-J", "-b", "-d",
		"-o", "PATH,SIZE,MODEL,VENDOR,TRAN,RM,HOTPLUG,TYPE,RO").Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var res struct {
		Blockdevices []struct {
			Path    string   `json:"path"`
			Size    flexInt  `json:"size"`
			Model   string   `json:"model"`
			Vendor  string   `json:"vendor"`
			Tran    string   `json:"tran"`
			RM      flexBool `json:"rm"`
			Hotplug flexBool `json:"hotplug"`
			Type    string   `json:"type"`
			RO      flexBool `json:"ro"`
		} `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var disks []Disk
	for _, b := range res.Blockdevices {
		if b.Type != "disk" || b.RO || b.Size == 0 {
			continue
		}
		if b.Tran != "usb" && b.Tran != "mmc" && !(bool(b.RM) || bool(b.Hotplug)) {
			continue
		}
		if holdsSystem(b.Path) {
			continue
		}
		d := Disk{ID: b.Path, Size: int64(b.Size), Bus: b.Tran,
			Name: strings.TrimSpace(strings.TrimSpace(b.Vendor) + " " + strings.TrimSpace(b.Model))}
		d.describe()
		disks = append(disks, d)
	}
	return disks, nil
}

// holdsSystem: anything on the disk (partitions, LUKS, LVM) is mounted as the system.
func holdsSystem(dev string) bool {
	out, err := exec.Command("lsblk", "-ln", "-o", "MOUNTPOINT", dev).Output()
	if err != nil {
		return true // can't tell: don't offer it
	}
	for _, m := range strings.Split(string(out), "\n") {
		if systemMounts[strings.TrimSpace(m)] {
			return true
		}
	}
	return false
}

// prepareDisk unmounts everything on the stick.
func prepareDisk(d *Disk) error {
	out, err := exec.Command("lsblk", "-ln", "-o", "PATH,MOUNTPOINT", d.ID).Output()
	if err != nil {
		return fmt.Errorf("lsblk: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if f[1] == "[SWAP]" {
			_ = exec.Command("swapoff", f[0]).Run()
			continue
		}
		if b, err := exec.Command("umount", f[0]).CombinedOutput(); err != nil {
			return fmt.Errorf("couldn't unmount %s: %s", f[0], strings.TrimSpace(string(b)))
		}
	}
	return nil
}

func openDiskWrite(d *Disk) (*os.File, error) {
	// O_EXCL on a block device fails while anything still has it mounted.
	return os.OpenFile(d.ID, os.O_WRONLY|os.O_EXCL, 0)
}

func openDiskRead(d *Disk) (*os.File, error) {
	// Drop the kernel's cached copy so the check reads what is really on the stick.
	_ = exec.Command("blockdev", "--flushbufs", d.ID).Run()
	return os.Open(d.ID)
}

func finishDisk(d *Disk) {}

// syncDisk flushes what was written to the stick.
func syncDisk(f *os.File) error { return f.Sync() }
