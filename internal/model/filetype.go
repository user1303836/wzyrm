package model

import "strings"

func FileExtension(filename string) string {
	base := strings.TrimSpace(filename)
	base = base[strings.LastIndexAny(base, `/\`)+1:]
	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		return strings.ToLower(base[dot+1:])
	}
	return ""
}

var friendlyFileTypes = map[string]string{
	"xrns":      "Renoise Song",
	"xrni":      "Renoise Instrument",
	"xrnt":      "Renoise DSP Chain",
	"als":       "Ableton Live Set",
	"alc":       "Ableton Live Clip",
	"alp":       "Ableton Live Pack",
	"rpp":       "REAPER Project",
	"flp":       "FL Studio Project",
	"logicx":    "Logic Pro Project",
	"ptx":       "Pro Tools Session",
	"cpr":       "Cubase Project",
	"bwproject": "Bitwig Studio Project",
	"psd":       "Adobe Photoshop Document",
	"psb":       "Adobe Photoshop Large Document",
	"ai":        "Adobe Illustrator",
	"indd":      "Adobe InDesign Document",
	"aep":       "Adobe After Effects Project",
	"prproj":    "Adobe Premiere Project",
	"blend":     "Blender Scene",
	"c4d":       "Cinema 4D Scene",
	"fig":       "Figma Design",
	"sketch":    "Sketch Document",
	"xd":        "Adobe XD Document",
	"vst":       "VST Plugin",
	"vst3":      "VST3 Plugin",
	"component": "Audio Unit Plugin",
	"clap":      "CLAP Audio Plugin",
	"sf2":       "SoundFont Bank",
	"sfz":       "SFZ Instrument",
	"mid":       "MIDI Sequence",
	"midi":      "MIDI Sequence",
	"nki":       "Kontakt Instrument",
	"fxp":       "Synth Preset",
	"fxb":       "Synth Preset Bank",
	"pdf":       "PDF Document",
	"epub":      "EPUB Book",
	"zip":       "ZIP Archive",
	"tar":       "TAR Archive",
	"gz":        "Gzip Archive",
	"tgz":       "Gzip TAR Archive",
	"7z":        "7-Zip Archive",
	"rar":       "RAR Archive",
	"dmg":       "macOS Disk Image",
	"pkg":       "macOS Installer Package",
	"exe":       "Windows Executable",
	"msi":       "Windows Installer",
	"apk":       "Android Package",
	"deb":       "Debian Package",
	"appimage":  "Linux AppImage",
	"wav":       "WAV Audio",
	"wave":      "WAV Audio",
	"flac":      "FLAC Audio",
	"aif":       "AIFF Audio",
	"aiff":      "AIFF Audio",
	"mp3":       "MP3 Audio",
	"m4a":       "MPEG-4 Audio",
	"ogg":       "Ogg Audio",
	"opus":      "Opus Audio",
	"mp4":       "MP4 Video",
	"m4v":       "MP4 Video",
	"mov":       "QuickTime Movie",
	"webm":      "WebM Video",
	"mkv":       "Matroska Video",
	"png":       "PNG Image",
	"jpg":       "JPEG Image",
	"jpeg":      "JPEG Image",
	"webp":      "WebP Image",
	"gif":       "GIF Image",
	"svg":       "SVG Vector Image",
	"heic":      "HEIC Image",
	"heif":      "HEIF Image",
	"avif":      "AVIF Image",
	"md":        "Markdown Document",
	"markdown":  "Markdown Document",
	"json":      "JSON Data",
	"toml":      "TOML Config",
	"yaml":      "YAML Document",
	"yml":       "YAML Document",
	"csv":       "CSV Spreadsheet",
	"txt":       "Plain Text",
	"go":        "Go Source",
	"rs":        "Rust Source",
	"ts":        "TypeScript Source",
	"tsx":       "TypeScript JSX",
	"js":        "JavaScript Source",
	"jsx":       "JavaScript JSX",
	"py":        "Python Script",
	"sh":        "Shell Script",
	"sql":       "SQL Script",
	"ttf":       "TrueType Font",
	"otf":       "OpenType Font",
	"woff":      "Web Font",
	"woff2":     "Web Font",
	"glb":       "glTF 3D Model",
	"gltf":      "glTF 3D Model",
	"obj":       "Wavefront 3D Model",
	"fbx":       "FBX 3D Model",
	"stl":       "STL 3D Mesh",
}

func FriendlyFileType(ext, mimeType string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "webm" && strings.HasPrefix(mimeType, "audio/") {
		return "WebM Audio"
	}
	if (ext == "mp4" || ext == "m4v") && strings.HasPrefix(mimeType, "audio/") {
		return "MP4 Audio"
	}
	if label, ok := friendlyFileTypes[ext]; ok {
		return label
	}
	if ext != "" {
		return strings.ToUpper(ext) + " File"
	}
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch {
	case strings.HasPrefix(mt, "image/"):
		return "Image"
	case strings.HasPrefix(mt, "audio/"):
		return "Audio"
	case strings.HasPrefix(mt, "video/"):
		return "Video"
	case strings.HasPrefix(mt, "text/"):
		return "Text Document"
	default:
		return "Binary File"
	}
}
