//go:build !linux

package notify

import "errors"

// StatDisk is only implemented on Linux; elsewhere the disk check stays off.
func StatDisk(string) (Disk, error) {
	return Disk{}, errors.New("disk check not supported on this system")
}
