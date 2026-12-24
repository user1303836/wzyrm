package version

import "strings"

var (
	Version = "0.4.27"
	Commit  = ""
	Date    = ""
)

func Normalized() string {
	v := strings.TrimPrefix(strings.TrimSpace(Version), "v")
	if v == "" {
		return "0.2.0"
	}
	return v
}

func String(binary string) string {
	v := Normalized()
	var meta []string
	if c := strings.TrimSpace(Commit); c != "" {
		meta = append(meta, c)
	}
	if d := strings.TrimSpace(Date); d != "" {
		meta = append(meta, d)
	}
	if len(meta) == 0 {
		return binary + " v" + v
	}
	return binary + " v" + v + " (" + strings.Join(meta, ", ") + ")"
}
