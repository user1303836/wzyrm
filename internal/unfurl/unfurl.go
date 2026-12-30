package unfurl

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/sync/singleflight"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const maxArticleHTMLBytes = 2 * 1024 * 1024

var (
	ErrUnfurlDisabled           = errors.New("link archiving is disabled")
	ErrRefreshFetchFailed       = errors.New("could not fetch article from source")
	ErrRefreshEmptyArticle      = errors.New("refreshed page did not contain an extractable article")
	ErrRefreshCaptureIncomplete = errors.New("could not capture dynamic visuals; kept previous archived copy")
	ErrRefreshPersistFailed     = errors.New("could not save archived article assets; kept previous archived copy")
)

type Worker struct {
	db           *db.DB
	store        *storage.Manager
	bus          *events.Bus
	client       *http.Client
	capturer     BrowserCapturer
	fxAPIBase    string
	enabled      bool
	notify       chan struct{}
	hydrateGroup singleflight.Group
	refreshGroup singleflight.Group
}

// RefreshOptions configures an explicit link refresh / re-archive request.
type RefreshOptions struct {
	PreferBrowser bool
}

func NewWorker(enabled bool, database *db.DB, store *storage.Manager, bus *events.Bus) *Worker {
	transport := &http.Transport{
		DialContext:     safeDialContext,
		MaxIdleConns:    16,
		IdleConnTimeout: 30 * time.Second,
	}
	return &Worker{
		db:        database,
		store:     store,
		bus:       bus,
		capturer:  NewAutoBrowserCapturer(),
		fxAPIBase: defaultFxAPIBase,
		enabled:   enabled,
		notify:    make(chan struct{}, 16),
		client: &http.Client{
			Transport: transport,
			Timeout:   12 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("unsupported redirect scheme")
				}
				return nil
			},
		},
	}
}

func (w *Worker) SetBrowserCapturer(c BrowserCapturer) {
	if w != nil {
		w.capturer = c
	}
}

func (w *Worker) SetFxAPIBase(base string) {
	if w != nil {
		w.fxAPIBase = strings.TrimRight(strings.TrimSpace(base), "/")
	}
}

func (w *Worker) SetHTTPClient(c *http.Client) {
	if w != nil && c != nil {
		w.client = c
	}
}

func (w *Worker) Trigger() {
	if !w.enabled {
		return
	}
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *Worker) Start(ctx context.Context) {
	if !w.enabled {
		return
	}
	go func() {
		w.drain(ctx)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.notify:
				w.drain(ctx)
			case <-ticker.C:
				w.drain(ctx)
			}
		}
	}()
}

func (w *Worker) drain(ctx context.Context) {
	const maxConcurrency = 3
	for {
		if ctx.Err() != nil {
			return
		}
		links, err := w.db.ListPendingLinks(ctx, 30)
		if err != nil || len(links) == 0 {
			return
		}
		sem := make(chan struct{}, maxConcurrency)
		var wg sync.WaitGroup
		for _, l := range links {
			if ctx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(link model.LinkEmbed) {
				defer wg.Done()
				defer func() { <-sem }()
				w.processLink(ctx, link)
			}(l)
		}
		wg.Wait()
	}
}

func (w *Worker) processLink(ctx context.Context, l model.LinkEmbed) {
	if user, id, canon, ok := parseXStatusURL(l.URL); ok {
		if w.processXStatusLink(ctx, l, user, id, canon) {
			return
		}
	}

	fetched, isHTML, err := w.fetchAndExtractLink(ctx, l.URL)
	if err != nil {
		l.Status = "failed"
		ev, _ := w.db.FinishUnfurl(ctx, l)
		w.bus.Publish(ev)
		return
	}
	l.CanonicalURL, l.Domain, l.Status = fetched.CanonicalURL, fetched.Domain, "ready"
	if !isHTML {
		ev, _ := w.db.FinishUnfurl(ctx, l)
		w.bus.Publish(ev)
		return
	}

	l.ArticleMarkdown, l.ArticleText = fetched.ArticleMarkdown, fetched.ArticleText
	l.ArchiveVersion, l.CaptureMode = fetched.ArchiveVersion, fetched.CaptureMode
	l.Title, l.Description = fetched.Title, fetched.Description

	defer w.store.BeginIngest()()
	if fetched.ImageURL != "" {
		l.ImageBlobHash = w.cacheRemoteImage(ctx, fetched.ImageURL, 4*1024*1024)
	}
	if fetched.FaviconURL != "" {
		l.FaviconHash = w.cacheRemoteImage(ctx, fetched.FaviconURL, 512*1024)
	}
	if l.ArticleMarkdown != "" || len(fetched.InlineAssets) > 0 || len(fetched.CapsuleAssetURLs) > 0 {
		l.Media, _ = w.archiveExtractedMedia(ctx, fetched.InlineAssets, l.ArticleMarkdown, fetched.CapsuleAssetURLs, nil)
	}
	l.MediaHydrated = true

	ev, err := w.db.FinishUnfurl(ctx, l)
	if err == nil && ev != nil {
		w.publishLinkReadyAndUpdated(ctx, ev, l.ItemID)
	}
}

type fetchedPage struct {
	CanonicalURL             string
	Domain                   string
	Title                    string
	Description              string
	ImageURL                 string
	FaviconURL               string
	ArticleMarkdown          string
	ArticleText              string
	InlineAssets             []InlineAsset
	CapsuleAssetURLs         []string
	HasVisualCapsules        bool
	NeedsBrowserCapture      bool
	BrowserCaptureNeeded     bool
	BrowserCaptureErr        error
	BrowserFailedSubresources int
	StyleStats               stylesheetCollectionStats
	ArchiveVersion           int
	CaptureMode              string
}

func (w *Worker) fetchAndExtractLink(ctx context.Context, rawURL string) (fetchedPage, bool, error) {
	return w.fetchAndExtractLinkWithOptions(ctx, rawURL, false)
}

func (w *Worker) fetchAndExtractLinkWithOptions(ctx context.Context, rawURL string, preferBrowser bool) (fetchedPage, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fetchedPage{}, false, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/1.0; +https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")

	resp, err := w.client.Do(req)
	if err != nil {
		return fetchedPage{}, false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK || strings.TrimSpace(resp.Header.Get("Content-Range")) != "" {
		return fetchedPage{}, false, errors.New("upstream HTTP error")
	}

	finalURL := resp.Request.URL
	out := fetchedPage{
		CanonicalURL: finalURL.String(),
		Domain:       cleanDomain(finalURL),
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") {
		return out, false, nil
	}

	rawHTML, err := io.ReadAll(io.LimitReader(resp.Body, maxArticleHTMLBytes+1))
	if err != nil {
		return out, false, err
	}
	htmlTruncated := len(rawHTML) > maxArticleHTMLBytes
	if htmlTruncated {
		rawHTML = rawHTML[:maxArticleHTMLBytes]
	} else if resp.ContentLength > 0 && int64(len(rawHTML)) != resp.ContentLength {
		return out, false, errors.New("incomplete upstream HTML response")
	}

	doc, err := html.Parse(bytes.NewReader(rawHTML))
	if err != nil {
		return out, false, err
	}

	meta := parseHTMLMetaNode(doc, finalURL)
	if meta.CanonicalURL != "" {
		out.CanonicalURL = meta.CanonicalURL
	}

	extract, styleStats := w.extractContentForURLWithStats(ctx, doc, req.URL, finalURL, &meta, htmlTruncated)
	captureMode := "static"

	// Tier-2 selective browser capture when static HTML signals JS-hydrated visuals
	// (or explicit preferBrowser) and the page carries executable script.
	browserNeeded := !isYouTubeURL(req.URL) && !isYouTubeURL(finalURL) &&
		(preferBrowser || (hasExecutableScript(doc) && (extract.NeedsBrowserCapture || looksLikeEmptySPAShell(doc, extract))))
	out.BrowserCaptureNeeded = browserNeeded
	if browserNeeded {
		if w.capturer == nil || !w.capturer.Available() {
			out.BrowserCaptureErr = ErrBrowserUnavailable
		} else {
			captured, capErr := w.capturer.Capture(ctx, finalURL.String(), w.client)
			if capErr != nil {
				out.BrowserCaptureErr = capErr
			} else if captured == nil || len(captured.HTML) == 0 {
				out.BrowserCaptureErr = ErrBrowserCapture
			} else {
				out.BrowserFailedSubresources = captured.FailedSubresources
				capURL := finalURL
				if parsed, perr := url.Parse(captured.FinalURL); perr == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" {
					capURL = parsed
				}
				capDoc, perr := html.Parse(bytes.NewReader(captured.HTML))
				if perr != nil {
					out.BrowserCaptureErr = ErrBrowserCapture
				} else {
					capMeta := parseHTMLMetaNode(capDoc, capURL)
					if capMeta.Title == "" {
						capMeta.Title = meta.Title
					}
					if capMeta.Description == "" {
						capMeta.Description = meta.Description
					}
					if capMeta.ImageURL == "" {
						capMeta.ImageURL = meta.ImageURL
					}
					if capMeta.FaviconURL == "" {
						capMeta.FaviconURL = meta.FaviconURL
					}
					capExtract, capStyleStats := w.extractContentForURLWithStats(ctx, capDoc, req.URL, capURL, &capMeta, len(captured.HTML) >= maxArticleHTMLBytes)
					hasCapContent := strings.TrimSpace(capExtract.Markdown) != "" || strings.TrimSpace(capExtract.PlainText) != ""
					// Accept post-hydration capture if static was empty, canvases/capsules were captured, or prose was preserved.
					if hasCapContent && (strings.TrimSpace(extract.PlainText) == "" ||
						captured.CanvasCount > 0 ||
						capExtract.HasVisualCapsules ||
						len(capExtract.PlainText) >= len(extract.PlainText)/2) {
						extract = capExtract
						styleStats = capStyleStats
						meta = capMeta
						if capMeta.CanonicalURL != "" {
							out.CanonicalURL = capMeta.CanonicalURL
						}
						captureMode = "browser"
					} else {
						out.BrowserCaptureErr = ErrBrowserCapture
					}
				}
			}
		}
	}

	out.Title = meta.Title
	out.Description = meta.Description
	out.ImageURL = meta.ImageURL
	out.FaviconURL = meta.FaviconURL
	out.ArticleMarkdown = extract.Markdown
	out.ArticleText = extract.PlainText
	out.InlineAssets = extract.InlineAssets
	out.CapsuleAssetURLs = extract.CapsuleAssetURLs
	out.HasVisualCapsules = extract.HasVisualCapsules
	out.NeedsBrowserCapture = extract.NeedsBrowserCapture
	out.StyleStats = styleStats
	if strings.TrimSpace(out.ArticleMarkdown) != "" || strings.TrimSpace(out.ArticleText) != "" || len(out.InlineAssets) > 0 {
		out.ArchiveVersion = 2
		out.CaptureMode = captureMode
	}
	return out, true, nil
}

func hasExecutableScript(doc *html.Node) bool {
	if doc == nil {
		return false
	}
	found := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found || n == nil {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "script") {
			typ := strings.ToLower(strings.TrimSpace(strings.Split(getAttr(n, "type"), ";")[0]))
			switch typ {
			case "", "text/javascript", "application/javascript", "module", "text/ecmascript", "application/ecmascript":
				if strings.TrimSpace(getAttr(n, "src")) != "" {
					found = true
					return
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == html.TextNode && strings.TrimSpace(c.Data) != "" {
						found = true
						return
					}
				}
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

func looksLikeEmptySPAShell(doc *html.Node, extract ArticleExtract) bool {
	if strings.TrimSpace(extract.Markdown) != "" || strings.TrimSpace(extract.PlainText) != "" || len(extract.InlineAssets) > 0 {
		return false
	}
	if doc == nil {
		return false
	}
	found := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found || n == nil {
			return
		}
		if n.Type == html.ElementNode {
			id := strings.ToLower(strings.TrimSpace(getAttr(n, "id")))
			if id == "root" || id == "__next" || id == "app" || id == "__nuxt" || hasAttr(n, "data-reactroot") {
				found = true
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

func (w *Worker) archiveExtractedMedia(ctx context.Context, inlineAssets []InlineAsset, articleMD string, capsuleAssetURLs []string, previousMedia []model.LinkMedia) ([]model.LinkMedia, bool) {
	budgetCtx, cancel := context.WithTimeout(ctx, articleImageBudget)
	defer cancel()

	var merged []model.LinkMedia
	seen := make(map[string]bool)
	requiredInlineKeys := make(map[string]bool)
	for _, a := range inlineAssets {
		if a.KeyURL != "" && len(a.Bytes) > 0 {
			requiredInlineKeys[a.KeyURL] = true
		}
	}
	for _, m := range w.commitInlineAssets(budgetCtx, inlineAssets) {
		if m.URL != "" && !seen[m.URL] {
			seen[m.URL] = true
			merged = append(merged, m)
		}
	}
	visualOK := true
	for k := range requiredInlineKeys {
		if !seen[k] {
			visualOK = false
			break
		}
	}

	referenced := make(map[string]bool)
	var remoteURLs []string
	addRemote := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || referenced[raw] || db.IsReservedFigureURL(raw) {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return
		}
		if len(remoteURLs) >= maxArticleImages {
			return
		}
		referenced[raw] = true
		remoteURLs = append(remoteURLs, raw)
	}
	if articleMD != "" {
		for _, u := range ExtractMarkdownImageURLs(articleMD, maxArticleImages) {
			addRemote(u)
		}
	}
	for _, u := range capsuleAssetURLs {
		addRemote(u)
	}
	if len(remoteURLs) > 0 {
		cachedRemote, remotePersistErr := w.cacheArticleImageURLsWithErr(budgetCtx, remoteURLs)
		if remotePersistErr {
			visualOK = false
		}
		for _, m := range cachedRemote {
			if m.URL != "" && !seen[m.URL] {
				seen[m.URL] = true
				merged = append(merged, m)
			}
		}
	}

	// On refresh, retain verified existing cached blobs for unchanged, still-referenced
	// remote URLs if their re-fetch temporarily failed, while dropping removed URLs.
	if len(previousMedia) > 0 && w.store != nil {
		for _, prev := range previousMedia {
			if prev.URL == "" || prev.BlobHash == "" || seen[prev.URL] || !referenced[prev.URL] || db.IsReservedFigureURL(prev.URL) {
				continue
			}
			if rc, _, err := w.store.Store.Open(budgetCtx, prev.BlobHash); err == nil {
				_ = rc.Close()
				seen[prev.URL] = true
				merged = append(merged, prev)
			}
		}
	}
	return merged, visualOK
}

// RefreshLink re-fetches and re-archives an existing saved link using the stored URL.
// Fail-closed: network, HTTP, or empty-extraction errors leave the existing archive intact.
// Callers MUST verify channel write authorization before invoking RefreshLink.
func (w *Worker) RefreshLink(ctx context.Context, linkID, actorID string) (*model.LinkEmbed, error) {
	return w.RefreshLinkWithOptions(ctx, linkID, actorID, RefreshOptions{})
}

// RefreshLinkWithOptions re-fetches and re-archives an existing saved link with optional capture hints.
func (w *Worker) RefreshLinkWithOptions(ctx context.Context, linkID, actorID string, opts RefreshOptions) (*model.LinkEmbed, error) {
	if w == nil || w.db == nil || !w.enabled {
		return nil, ErrUnfurlDisabled
	}
	res, err, _ := w.refreshGroup.Do(linkID, func() (any, error) {
		opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), articleImageBudget+15*time.Second)
		defer cancel()

		existing, err := w.db.GetLinkEmbed(opCtx, linkID)
		if err != nil {
			return nil, err
		}
		u, err := url.Parse(strings.TrimSpace(existing.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return nil, ErrRefreshFetchFailed
		}

		fetched, isHTML, err := w.fetchAndExtractLinkWithOptions(opCtx, existing.URL, opts.PreferBrowser)
		if err != nil || !isHTML {
			return nil, ErrRefreshFetchFailed
		}

		hadArticle := strings.TrimSpace(existing.ArticleMarkdown) != "" || strings.TrimSpace(existing.ArticleText) != ""
		hasFreshArticle := strings.TrimSpace(fetched.ArticleMarkdown) != "" || strings.TrimSpace(fetched.ArticleText) != ""
		if hadArticle && !hasFreshArticle {
			return nil, ErrRefreshEmptyArticle
		}
		if !hasFreshArticle && strings.TrimSpace(fetched.Title) == "" && strings.TrimSpace(fetched.Description) == "" {
			return nil, ErrRefreshEmptyArticle
		}

		// Fail closed before replacing an intact archive if required dynamic capture or
		// external stylesheet dependencies failed and would downgrade visuals into omissions.
		if isIncompleteRefreshReplacement(existing, fetched, opts) {
			return nil, ErrRefreshCaptureIncomplete
		}

		defer w.store.BeginIngest()()
		fresh := model.LinkEmbed{
			ID:              existing.ID,
			ItemID:          existing.ItemID,
			URL:             existing.URL,
			CanonicalURL:    fetched.CanonicalURL,
			Domain:          fetched.Domain,
			Title:           fetched.Title,
			Description:     fetched.Description,
			ArticleMarkdown: fetched.ArticleMarkdown,
			ArticleText:     fetched.ArticleText,
			ArchiveVersion:  fetched.ArchiveVersion,
			CaptureMode:     fetched.CaptureMode,
			MediaHydrated:   true,
			Status:          "ready",
		}
		if fetched.ImageURL != "" {
			fresh.ImageBlobHash = w.cacheRemoteImage(opCtx, fetched.ImageURL, 4*1024*1024)
		}
		if fetched.FaviconURL != "" {
			fresh.FaviconHash = w.cacheRemoteImage(opCtx, fetched.FaviconURL, 512*1024)
		}
		if fresh.ArticleMarkdown != "" || len(fetched.InlineAssets) > 0 || len(fetched.CapsuleAssetURLs) > 0 {
			mediaRows, visualOK := w.archiveExtractedMedia(opCtx, fetched.InlineAssets, fresh.ArticleMarkdown, fetched.CapsuleAssetURLs, existing.Media)
			if !visualOK {
				return nil, ErrRefreshPersistFailed
			}
			fresh.Media = mediaRows
		}

		updated, ev, err := w.db.RefreshLinkEmbed(opCtx, db.RefreshLinkInput{
			LinkID:       existing.ID,
			ExpectedItem: existing.ItemID,
			ExpectedURL:  existing.URL,
			ActorID:      actorID,
			Link:         fresh,
		})
		if err != nil {
			return nil, err
		}
		if ev != nil {
			w.publishLinkReadyAndUpdated(opCtx, ev, existing.ItemID)
		}
		return updated, nil
	})
	if err != nil {
		return nil, err
	}
	return res.(*model.LinkEmbed), nil
}

func countDynamicVisualOmissions(oms []model.ArticleOmission) int {
	n := 0
	for _, o := range oms {
		switch o.Kind {
		case "canvas", "interactive_chart", "svg_failed":
			n++
		}
	}
	return n
}

func isIncompleteRefreshReplacement(existing *model.LinkEmbed, fetched fetchedPage, opts RefreshOptions) bool {
	if existing == nil {
		return false
	}
	if opts.PreferBrowser && fetched.BrowserCaptureErr != nil {
		return true
	}
	hadArchive := strings.TrimSpace(existing.ArticleMarkdown) != "" || strings.TrimSpace(existing.ArticleText) != ""
	if !hadArchive {
		return false
	}
	hadVisuals := existing.CaptureMode == "browser" ||
		strings.TrimSpace(existing.VisualBundleURL) != "" ||
		len(existing.Media) > 0

	// Fail closed when refreshing an existing visual/browser archive whose source still
	// requires JS/browser hydration, but browser capture is absent, timed out, or failed.
	if hadVisuals && fetched.BrowserCaptureNeeded && fetched.BrowserCaptureErr != nil {
		return true
	}

	// Compare dynamic visual omissions (canvas/interactive_chart/svg_failed) between the
	// existing working copy and the fresh candidate before committing.
	freshPreview := model.LinkEmbed{
		URL:             existing.URL,
		CanonicalURL:    fetched.CanonicalURL,
		ArticleMarkdown: fetched.ArticleMarkdown,
		Status:          "ready",
	}
	for _, a := range fetched.InlineAssets {
		switch {
		case db.IsVisualBundleURL(a.KeyURL):
			freshPreview.VisualBundleURL = "/api/v1/blobs/pending"
		case db.IsVisualStyleURL(a.KeyURL):
			freshPreview.VisualStyleURL = "/api/v1/blobs/pending"
		default:
			freshPreview.Media = append(freshPreview.Media, model.LinkMedia{URL: a.KeyURL, BlobHash: "pending"})
		}
	}
	existingDynOms := countDynamicVisualOmissions(existing.Omissions)
	freshDynOms := countDynamicVisualOmissions(db.ParseArticleOmissions(freshPreview))

	// Fail closed when blocked/failed dependent browser subresources or incomplete hydration
	// degrade a previously working browser/visual archive into new visual omissions.
	if hadVisuals && fetched.BrowserFailedSubresources > 0 && (fetched.NeedsBrowserCapture || freshDynOms > existingDynOms) {
		return true
	}
	if existing.CaptureMode == "browser" && fetched.BrowserCaptureNeeded && (fetched.NeedsBrowserCapture || freshDynOms > existingDynOms) {
		return true
	}

	// Fail closed when a previously styled capsule archive loses every declared external stylesheet.
	if strings.TrimSpace(existing.VisualStyleURL) != "" && fetched.StyleStats.declaredExternal > 0 && fetched.StyleStats.fetchedExternal == 0 {
		return true
	}
	return false
}

func (w *Worker) extractContentForURL(ctx context.Context, doc *html.Node, reqURL, finalURL *url.URL, meta *pageMeta, htmlTruncated bool) ArticleExtract {
	extract, _ := w.extractContentForURLWithStats(ctx, doc, reqURL, finalURL, meta, htmlTruncated)
	return extract
}

func (w *Worker) extractContentForURLWithStats(ctx context.Context, doc *html.Node, reqURL, finalURL *url.URL, meta *pageMeta, htmlTruncated bool) (ArticleExtract, stylesheetCollectionStats) {
	if isYouTubeURL(reqURL) || isYouTubeURL(finalURL) {
		// Never run HTML readability over YouTube's SPA shell (which only exposes footer chrome).
		ytTitle, _, ytDesc, ytImg := extractYouTubeDetails(doc)
		if ytTitle != "" {
			meta.Title = ytTitle
		}
		if ytImg != "" && meta.ImageURL == "" {
			meta.ImageURL = ytImg
		}
		if ytDesc != "" {
			meta.Description = buildConcisePreview(ytDesc, 240)
			return ArticleExtract{Markdown: ytDesc, PlainText: ytDesc}, stylesheetCollectionStats{}
		}
		return ArticleExtract{}, stylesheetCollectionStats{}
	}

	// Collect bounded document stylesheets ONCE for ALL HTML pages (including pure HTML/CSS
	// layout diagrams without any candidate SVG) so visual capsules preserve full CSS cascade.
	sheets, stats := collectDocumentStylesheetsWithStats(ctx, doc, meta.baseURL, w.client)
	var styles *CompiledStyleSheet
	if len(sheets) > 0 {
		styles = CompileDocumentStyles(sheets)
	}
	return extractArticleRichFromNode(doc, meta.baseURL, meta.Title, ExtractOptions{
		Styles:         styles,
		StyleSheets:    sheets,
		HTMLTruncated:  htmlTruncated,
		EnableCapsules: true,
	}), stats
}

func extractContentForURL(doc *html.Node, reqURL, finalURL *url.URL, meta *pageMeta) (articleMD, articleText string) {
	if isYouTubeURL(reqURL) || isYouTubeURL(finalURL) {
		ytTitle, _, ytDesc, ytImg := extractYouTubeDetails(doc)
		if ytTitle != "" {
			meta.Title = ytTitle
		}
		if ytImg != "" && meta.ImageURL == "" {
			meta.ImageURL = ytImg
		}
		if ytDesc != "" {
			meta.Description = buildConcisePreview(ytDesc, 240)
			return ytDesc, ytDesc
		}
		return "", ""
	}
	return extractArticleFromNode(doc, meta.baseURL, meta.Title)
}

func (w *Worker) cacheRemoteImage(ctx context.Context, rawURL string, maxBytes int64) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/1.0)")
	resp, err := w.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(resp.Header.Get("Content-Range")) != "" || resp.ContentLength > maxBytes {
		return ""
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.HasPrefix(ct, "image/") && !strings.Contains(ct, "icon") {
		return ""
	}
	// A size breach must abort the write, not look like a successful EOF.
	body := bufio.NewReader(http.MaxBytesReader(nil, resp.Body, maxBytes))
	head, peekErr := body.Peek(512)
	if peekErr != nil && len(head) == 0 {
		return ""
	}
	if strings.Contains(ct, "svg") || isSVGMagic(head) {
		rawSVG, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
		if err != nil || len(rawSVG) == 0 || int64(len(rawSVG)) > maxBytes {
			return ""
		}
		compiled, err := SanitizeStandaloneSVG(rawSVG, int(maxBytes))
		if err != nil || len(compiled.Bytes) == 0 {
			return ""
		}
		hash, _, err := w.store.Store.Put(ctx, bytes.NewReader(compiled.Bytes))
		if err != nil {
			return ""
		}
		return hash
	}
	hash, _, err := w.store.Store.Put(ctx, body)
	if err != nil {
		return ""
	}
	return hash
}

type pageMeta struct {
	baseURL      *url.URL
	CanonicalURL string
	Title        string
	Description  string
	ImageURL     string
	FaviconURL   string
}

func parseHTMLMeta(r io.Reader, base *url.URL) pageMeta {
	doc, err := html.Parse(r)
	if err != nil {
		return pageMeta{}
	}
	return parseHTMLMetaNode(doc, base)
}

func documentBaseURL(doc *html.Node, page *url.URL) *url.URL {
	if head := findFirstElement(doc, "head"); head != nil {
		for n := head.FirstChild; n != nil; n = n.NextSibling {
			if n.Type != html.ElementNode || n.Data != "base" || !hasAttr(n, "href") {
				continue
			}
			raw := resolveURL(page, strings.TrimSpace(getAttr(n, "href")))
			if u, err := url.Parse(raw); err == nil && u.Host != "" && u.User == nil {
				return u
			}
			break
		}
	}
	return page
}

func parseHTMLMetaNode(doc *html.Node, page *url.URL) pageMeta {
	base := documentBaseURL(doc, page)
	m := pageMeta{baseURL: base}

	var fallbackTitle string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "title":
				if n.FirstChild != nil && fallbackTitle == "" {
					fallbackTitle = strings.TrimSpace(n.FirstChild.Data)
				}
			case "meta":
				prop := strings.ToLower(getAttr(n, "property"))
				name := strings.ToLower(getAttr(n, "name"))
				content := strings.TrimSpace(getAttr(n, "content"))
				if content == "" {
					break
				}
				switch {
				case prop == "og:title" || (name == "twitter:title" && m.Title == ""):
					m.Title = content
				case prop == "og:description" || ((name == "description" || name == "twitter:description") && m.Description == ""):
					m.Description = content
				case prop == "og:image" || (name == "twitter:image" && m.ImageURL == ""):
					m.ImageURL = resolveURL(base, content)
				}
			case "link":
				rel := strings.ToLower(getAttr(n, "rel"))
				href := strings.TrimSpace(getAttr(n, "href"))
				if href == "" {
					break
				}
				if rel == "canonical" && m.CanonicalURL == "" {
					m.CanonicalURL = resolveURL(base, href)
				} else if strings.Contains(rel, "icon") && m.FaviconURL == "" {
					m.FaviconURL = resolveURL(base, href)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if m.Title == "" {
		m.Title = fallbackTitle
	}
	if m.FaviconURL == "" && page != nil {
		m.FaviconURL = resolveURL(page, "/favicon.ico")
	}
	m.Title = limitText(m.Title, 300)
	m.Description = limitText(m.Description, 600)
	return m
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func resolveURL(base *url.URL, raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

func cleanDomain(u *url.URL) string {
	if u == nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// safeDialContext prevents SSRF against loopback, RFC1918, link-local, or CGNAT (Tailscale 100.64.0.0/10) addresses.
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("no ip addresses resolved")
	}
	for _, ipAddr := range ips {
		if isBlockedIP(ipAddr.IP) {
			return nil, errors.New("blocked private/internal address")
		}
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
}

var (
	cgnatNet = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("100.64.0.0/10")
		return n
	}()
	thisNet = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("0.0.0.0/8")
		return n
	}()
	nat64Net = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("64:ff9b::/96")
		return n
	}()
)

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Equal(net.IPv4bcast) {
		return true
	}
	if cgnatNet != nil && cgnatNet.Contains(ip) {
		return true
	}
	if thisNet != nil && thisNet.Contains(ip) {
		return true
	}
	if nat64Net != nil && nat64Net.Contains(ip) {
		return true
	}
	return false
}
