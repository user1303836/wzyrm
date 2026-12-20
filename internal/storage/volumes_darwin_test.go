//go:build darwin

package storage

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestDarwinMountDiscoverySkipsNonDestinations(t *testing.T) {
	for _, path := range []string{"/", t.TempDir(), t.TempDir() + "/missing"} {
		if kind := classifyDarwinMount(path); kind != "" {
			t.Errorf("%s classified as %q", path, kind)
		}
	}
	const recovery = "/Volumes/Recovery"
	var fs unix.Statfs_t
	if unix.Statfs(recovery, &fs) == nil && fs.Flags&unix.MNT_DONTBROWSE != 0 {
		if kind := classifyDarwinMount(recovery); kind != "" {
			t.Errorf("hidden Recovery volume classified as %q", kind)
		}
	}
}

func TestDarwinMountKind(t *testing.T) {
	const mount = "/Volumes/Archive"
	internal, external := true, false
	disk := darwinDiskInfo{Internal: &external, Writable: true, DeviceIdentifier: "disk4s1", RecoveryDeviceIdentifier: "disk4s3", BooterDeviceIdentifier: "disk4s2"}
	for _, tc := range []struct {
		name   string
		fsType string
		flags  uint32
		modify func(*darwinDiskInfo)
		want   string
	}{
		{"external APFS", "apfs", 0, nil, "external"},
		{"external ExFAT", "exfat", 0, nil, "external"},
		{"network share", "smbfs", 0, nil, "network"},
		{"hidden Recovery", "apfs", unix.MNT_DONTBROWSE, nil, ""},
		{"read only", "apfs", unix.MNT_RDONLY, nil, ""},
		{"internal writable", "apfs", 0, func(d *darwinDiskInfo) { d.Internal = &internal }, ""},
		{"unknown location", "apfs", 0, func(d *darwinDiskInfo) { d.Internal = nil }, ""},
		{"OS media", "apfs", 0, func(d *darwinDiskInfo) { d.OSInternalMedia = true }, ""},
		{"system image", "apfs", 0, func(d *darwinDiskInfo) { d.SystemImage = true }, ""},
		{"Recovery on external disk", "apfs", 0, func(d *darwinDiskInfo) { d.DeviceIdentifier = "disk4s3" }, ""},
		{"Preboot on external disk", "apfs", 0, func(d *darwinDiskInfo) { d.DeviceIdentifier = "disk4s2" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := unix.Statfs_t{Flags: tc.flags}
			copy(fs.Mntonname[:], mount)
			copy(fs.Fstypename[:], tc.fsType)
			got := darwinMountKind(mount, &fs, func(path string) (darwinDiskInfo, error) {
				if tc.flags != 0 || tc.want == "network" || path != mount {
					t.Fatalf("unexpected disk probe for %s", path)
				}
				info := disk
				if tc.modify != nil {
					tc.modify(&info)
				}
				return info, nil
			})
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
