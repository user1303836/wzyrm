package media

import "testing"

func TestClipFilename(t *testing.T) {
	for raw, want := range map[string]string{
		"../../design v2.mov":         "design v2",
		"C:\\samples\\kick:<one>.mp4": "kick__one_",
		"..":                          "video",
		"demo\r\n.mkv":                "demo__",
	} {
		if got := clipFilename(raw, 120, 230); got != want+"_clip_120-230.mp4" {
			t.Errorf("%q -> %q", raw, got)
		}
	}
}
