package model

func (a *Attachment) SupportsDisplayPreview() bool {
	if a.Kind != "image" {
		return false
	}
	switch a.MimeType {
	case "image/jpeg", "image/png", "image/webp":
		return true
	}
	return false
}

func LargeImage(bytes int64, width, height int) bool {
	const minPixels = 6_000_000
	return bytes >= 2<<20 || height > 0 && width > (minPixels-1)/height
}

func IsAIFF(kind, mime string) bool {
	return kind == "audio" && (mime == "audio/aiff" || mime == "audio/x-aiff")
}

func (a *Attachment) SetMediaURLs() {
	base := "/api/v1/attachments/" + a.ID
	a.ContentURL = base + "/content"
	var width, height int
	if a.Width != nil && a.Height != nil {
		width, height = *a.Width, *a.Height
	}
	if a.SupportsDisplayPreview() && LargeImage(a.SizeBytes, width, height) {
		a.PreviewURL = base + "/preview"
	}
	if a.ThumbPath != "" || a.Kind == "image" && a.PreviewURL != "" {
		a.ThumbURL = base + "/thumb"
	}
	if IsAIFF(a.Kind, a.MimeType) {
		a.PreviewURL = base + "/preview"
	}
	if a.SpritePath != "" {
		a.SpriteURL = base + "/sprite?v=3"
	}
}
