package storage

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

func SafeFilename(raw string) string {
	base := raw[strings.LastIndexAny(raw, `/\`)+1:]
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(base))
	name = strings.TrimRight(name, ". ")
	if name == "" {
		return "attachment"
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch strings.TrimSpace(stem) {
	case "CON", "CONIN$", "CONOUT$", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		name = "_" + name
	}
	if len(name) > 200 {
		ext := path.Ext(name)
		if len(ext) > 33 {
			ext = ""
		}
		end := 200 - len(ext)
		for !utf8.RuneStart(name[end]) {
			end--
		}
		head := strings.TrimRight(name[:end], ". ")
		if head == "" {
			head = "attachment"
		}
		name = head + ext
	}
	return name
}
