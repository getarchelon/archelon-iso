package main

// USB sticks the image can go on. Each OS lists them its own way (disks_<os>.go); only
// removable or USB disks are offered, never the disk the running system is on.

import (
	"fmt"
	"strconv"
)

type Disk struct {
	ID    string `json:"id"`    // what the helper is given: /dev/sdb, /dev/disk4, or a Windows disk number
	Name  string `json:"name"`  // vendor and model, as the OS reports it
	Size  int64  `json:"size"`  // bytes
	Bus   string `json:"bus"`   // usb, sd, ...
	Label string `json:"label"` // shown to the user
}

func (d *Disk) describe() {
	name := d.Name
	if name == "" {
		name = "USB disk"
	}
	d.Label = fmt.Sprintf("%s, %s (%s)", name, humanSize(d.Size), d.ID)
}

func humanSize(b int64) string {
	const unit = 1000 // disks are sold in decimal sizes; match the label on the stick
	if b < unit {
		return strconv.FormatInt(b, 10) + " B"
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "kMGTPE"[exp])
}

func findDisk(id string) (*Disk, error) {
	disks, err := listDisks()
	if err != nil {
		return nil, err
	}
	for i := range disks {
		if disks[i].ID == id {
			return &disks[i], nil
		}
	}
	return nil, fmt.Errorf("%s isn't a USB stick this app will write to (unplugged?)", id)
}
