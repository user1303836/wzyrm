package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const VolumeMarkerFile = ".wzyrm-volume-id"

var ErrVolumeOffline = errors.New("storage volume offline")

func generateVolumeID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "vol_" + hex.EncodeToString(b[:])
}

func ReadVolumeMarker(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, VolumeMarkerFile))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// WriteVolumeMarker writes .wzyrm-volume-id into an already-existing directory without creating parent dirs.
func WriteVolumeMarker(dir, volumeID string) error {
	volumeID = strings.TrimSpace(volumeID)
	if volumeID == "" {
		return errors.New("volume_id required")
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	tmp, err := os.CreateTemp(dir, ".wzyrm-volume-id-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(volumeID + "\n"); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, filepath.Join(dir, VolumeMarkerFile)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// VolumeGuard verifies that an external/custom blob_dir mount exists and matches its .wzyrm-volume-id
// before any read or write, preventing phantom directories from being created on unmounted paths.
type VolumeGuard struct {
	mu            sync.RWMutex
	root          string
	external      bool
	configuredID  string
	expectedID    string
	label         string
	available     bool
	offlineReason string
}

func NewVolumeGuard(root string, external bool, volumeID, volumeLabel string) *VolumeGuard {
	vid := strings.TrimSpace(volumeID)
	g := &VolumeGuard{
		root:         filepath.Clean(root),
		external:     external || vid != "",
		configuredID: vid,
		expectedID:   vid,
		label:        strings.TrimSpace(volumeLabel),
		available:    true,
	}
	g.Check()
	return g
}

func (g *VolumeGuard) IsExternal() bool {
	if g == nil {
		return false
	}
	return g.external
}

func (g *VolumeGuard) Check() (available bool, reason string) {
	if g == nil || !g.external {
		return true, ""
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st, err := os.Stat(g.root)
	if err != nil {
		g.available = false
		if os.IsNotExist(err) {
			g.offlineReason = "storage volume not mounted"
		} else {
			g.offlineReason = "storage volume unreachable: " + err.Error()
		}
		return false, g.offlineReason
	}
	if !st.IsDir() {
		g.available = false
		g.offlineReason = "storage path is not a directory"
		return false, g.offlineReason
	}

	marker, err := ReadVolumeMarker(g.root)
	if g.expectedID != "" {
		if err != nil {
			g.available = false
			if os.IsNotExist(err) {
				g.offlineReason = "volume identity marker (.wzyrm-volume-id) missing"
			} else {
				g.offlineReason = "cannot read volume identity marker: " + err.Error()
			}
			return false, g.offlineReason
		}
		if marker != g.expectedID {
			g.available = false
			g.offlineReason = fmt.Sprintf("volume identity mismatch (expected %s)", g.expectedID)
			return false, g.offlineReason
		}
		g.available = true
		g.offlineReason = ""
		return true, ""
	}

	// External path without explicit volume_id in config: adopt existing marker or initialize once.
	if err == nil && marker != "" {
		g.expectedID = marker
		g.available = true
		g.offlineReason = ""
		return true, ""
	}
	if err != nil && !os.IsNotExist(err) {
		g.available = false
		g.offlineReason = "cannot read volume identity marker: " + err.Error()
		return false, g.offlineReason
	}

	newID := generateVolumeID()
	if werr := WriteVolumeMarker(g.root, newID); werr != nil {
		g.available = false
		g.offlineReason = "storage volume not writable: " + werr.Error()
		return false, g.offlineReason
	}
	g.expectedID = newID
	g.available = true
	g.offlineReason = ""
	return true, ""
}

func (g *VolumeGuard) Status(refresh bool) (volumeID, volumeLabel string, available bool, offlineReason string) {
	if g == nil {
		return "", "", true, ""
	}
	if refresh {
		g.Check()
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.expectedID, g.label, g.available, g.offlineReason
}
