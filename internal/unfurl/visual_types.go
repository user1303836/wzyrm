package unfurl

const (
	VisualBundleSchema = "wzyrm.visual_bundle.v1"
	VisualBundleMIME   = "application/vnd.wzyrm.capsules+json"
	VisualStyleMIME    = "text/css"
	VisualStylePrefix  = "/* wzyrm-article-css-v1 */\n"
)

// StyleSheets retains the ordered sources for the browser. Styles is the
// precompiled fallback used by standalone SVGs and older clients.
type ExtractOptions struct {
	Styles         *CompiledStyleSheet
	HTMLTruncated  bool
	EnableCapsules bool
	StyleSheets    []StyleSheetInput
}

type ArticleExtract struct {
	Markdown            string
	PlainText           string
	InlineAssets        []InlineAsset
	Truncated           bool
	HasVisualCapsules   bool
	NeedsBrowserCapture bool
	CapsuleAssetURLs    []string
}

type visualBundle struct {
	Schema       string                   `json:"schema"`
	StyleBlobURL string                   `json:"style_blob_url"`
	ThemeSupport string                   `json:"theme_support"`
	ThemeHooks   visualThemeHooks         `json:"theme_hooks"`
	HTMLAttrs    map[string]string        `json:"html_attrs"`
	BodyAttrs    map[string]string        `json:"body_attrs"`
	Capsules     map[string]visualCapsule `json:"capsules"`
}

type visualThemeHooks struct {
	DarkAttrs    []visualThemeAttribute `json:"dark_attrs"`
	LightAttrs   []visualThemeAttribute `json:"light_attrs"`
	DarkClasses  []string               `json:"dark_classes"`
	LightClasses []string               `json:"light_classes"`
}

type visualThemeAttribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type visualCapsule struct {
	ID         string                 `json:"id"`
	Kind       string                 `json:"kind"`
	Alt        string                 `json:"alt"`
	Ancestors  []visualAncestor       `json:"ancestors"`
	HTML       string                 `json:"html"`
	Width      int                    `json:"width,omitempty"`
	Height     int                    `json:"height,omitempty"`
	HasDarkCSS bool                   `json:"has_dark_css"`
	Assets     map[string]visualAsset `json:"assets,omitempty"`
}

type visualAncestor struct {
	Tag   string            `json:"tag"`
	Attrs map[string]string `json:"attrs"`
}

type visualAsset struct {
	OriginalURL string `json:"original_url"`
	MimeType    string `json:"mime_type,omitempty"`
}
