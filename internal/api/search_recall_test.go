package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"golang.org/x/text/unicode/norm"
)

func TestSimilarImageSearch(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	data := makeTestPNG(t, 135, 90)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var jpegCopy bytes.Buffer
	if err = jpeg.Encode(&jpegCopy, img, &jpeg.Options{Quality: 82}); err != nil {
		t.Fatal(err)
	}
	original := uploadFileItem(t, h, "general", "chart.png", data, "original")
	if err = d.SaveAttachmentMetadata(t.Context(), original.Attachments[0].ID, db.MediaMetaUpdate{
		Metadata: map[string]any{"screenshot": true, "original_source": "legacy"},
	}); err != nil {
		t.Fatal(err)
	}
	dupe := uploadFileItem(t, h, "general", "backup.png", data, "duplicate")
	near := uploadFileItem(t, h, "general", "compressed.jpg", jpegCopy.Bytes(), "reencoded")
	plain := image.NewGray(image.Rect(0, 0, 35, 50))
	var buf bytes.Buffer
	for y := 0; y < 50; y++ {
		for x := 0; x < 35; x++ {
			plain.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	if err = png.Encode(&buf, plain); err != nil {
		t.Fatal(err)
	}
	unrelated := uploadFileItem(t, h, "general", "snow.png", buf.Bytes(), "white")
	deleted := uploadFileItem(t, h, "general", "removed.png", data, "removed")
	if _, err = d.SoftDeleteItem(t.Context(), deleted.ID, "tester"); err != nil {
		t.Fatal(err)
	}

	similar := func(target, contentType string, data []byte) ([]model.Item, model.ImageSignature) {
		t.Helper()
		method := http.MethodPost
		if data == nil {
			method = http.MethodGet
		}
		rec := doReq(h, method, target, bytes.NewReader(data), map[string]string{"Content-Type": contentType})
		var out struct {
			Results   []model.Item
			Signature model.ImageSignature
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("%s %d %s", target, rec.Code, rec.Body.String())
		}
		return out.Results, out.Signature
	}
	const endpoint = "/api/v1/search/similar"
	hits, sig := similar(endpoint, "image/png", data)
	if len(hits) != 3 || !hits[0].Similarity.Exact || !hits[1].Similarity.Exact || hits[2].ID != near.ID || hits[2].Similarity.Exact ||
		hits[2].Similarity.AttachmentID != near.Attachments[0].ID || sig.BlobHash != original.Attachments[0].BlobHash || len(sig.DHash) != 16 {
		t.Fatalf("expected two duplicates before compressed copy: %+v, sig %+v", hits, sig)
	}
	att, _ := d.GetAttachment(t.Context(), original.Attachments[0].ID)
	if att.Metadata["dhash"] != sig.DHash || att.Width == nil || *att.Width != 135 {
		t.Fatalf("missing lazy backfill %+v", att)
	}
	if att.Metadata["screenshot"] != true || att.Metadata["original_source"] != "legacy" {
		t.Fatalf("lost metadata during backfill: %v", att.Metadata)
	}
	if _, err = d.UpdateAttachmentMediaDetails(t.Context(), att.ID, db.MediaMetaUpdate{
		Metadata: map[string]any{"format": "PNG"},
	}); err != nil {
		t.Fatal(err)
	}
	att, err = d.GetAttachment(t.Context(), att.ID)
	if err != nil || att.Metadata["dhash"] != sig.DHash || att.Metadata["screenshot"] != true {
		t.Fatalf("lost visual metadata during re-probe: %v %v", att, err)
	}
	get := "/api/v1/attachments/" + att.ID + "/similar"
	hits, _ = similar(get, "", nil)
	if len(hits) != 2 || hits[0].ID != dupe.ID || !hits[0].Similarity.Exact || hits[1].ID != near.ID {
		t.Fatalf("expected exact,similar and excluded self: %+v", hits)
	}
	hits, _ = similar(get+"?limit=1&offset=1", "", nil)
	if len(hits) != 1 || hits[0].ID != near.ID {
		t.Fatal("similarity pagination applied before ranking")
	}
	ref, _ := json.Marshal(sig)
	hits, _ = similar(endpoint+"?q=ext:jpg+color:blue+reenc", "application/json", ref)
	if len(hits) != 1 || hits[0].ID != near.ID || hits[0].MatchContext.Source != "body" {
		t.Fatalf("expected filtered copy %+v", hits)
	}
	var form bytes.Buffer
	m := multipart.NewWriter(&form)
	m.WriteField("name", "snow")
	file, _ := m.CreateFormFile("image", "drop.png")
	file.Write(buf.Bytes())
	m.Close()
	hits, _ = similar(endpoint, m.FormDataContentType(), form.Bytes())
	if len(hits) != 1 || hits[0].ID != unrelated.ID || !hits[0].Similarity.Exact {
		t.Fatalf("multipart image search %+v", hits)
	}
	if files, err := filepath.Glob(filepath.Join(s.store.TempDir, "search-image-*")); err != nil || len(files) != 0 {
		t.Fatalf("transient files left behind: %v %v", files, err)
	}
}

func TestVisualSearchExactWithoutDecoder(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><circle cx="8" cy="8" r="4"/></svg>`)
	item := uploadFileItem(t, h, "general", "dot.svg", svg, "")
	uploadFileItem(t, h, "general", "different.svg", append(svg, '\n'), "")
	payload := svg
	for _, kind := range []string{"image/svg+xml", "application/json"} {
		rec := doReq(h, "POST", "/api/v1/search/similar", bytes.NewReader(payload), map[string]string{"Content-Type": kind})
		var out struct {
			Results   []model.Item
			Signature model.ImageSignature
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Results) != 1 ||
			out.Results[0].ID != item.ID || !out.Results[0].Similarity.Exact || out.Signature.DHash != "" {
			t.Fatalf("expected just the matching SVG: %d %s", rec.Code, rec.Body.String())
		}
		payload, _ = json.Marshal(out.Signature)
	}
}

func TestImageSearchErrorsAndScope(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := uploadFileItem(t, h, "general", "note.txt", []byte("test"), "")
	const endpoint = "/api/v1/search/similar"
	attachment := "/api/v1/attachments/" + item.Attachments[0].ID + "/similar"
	token := createTokenForTest(t, h, "limited", []string{"channels:read"})
	for _, tc := range []struct {
		method, target, kind, token string
		want                        int
	}{
		{"GET", attachment, "", "", 400}, {"GET", "/api/v1/attachments/gone/similar", "", "", 404},
		{"POST", endpoint, "image/png", "", 422}, {"POST", endpoint, "application/json", "", 400},
		{"POST", endpoint, "multipart/form-data", "", 400}, {"GET", attachment, "", token, 403}, {"POST", endpoint, "image/png", token, 403},
	} {
		head := map[string]string{"Content-Type": tc.kind}
		if tc.token != "" {
			head["Authorization"] = "Bearer " + tc.token
		}
		rec := doReq(h, tc.method, tc.target, strings.NewReader("invalid input"), head)
		if rec.Code != tc.want {
			t.Errorf("%s %s got %d, want %d", tc.method, tc.target, rec.Code, tc.want)
		}
	}
}

func TestAttachmentTimedTextAPI(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := uploadFileItem(t, h, "general", "captions.srt", []byte("text"), "https://youtu.be/someid")
	path := "/api/v1/attachments/" + item.Attachments[0].ID + "/text"
	for _, tc := range []struct {
		raw  string
		code int
	}{
		{`{"transcript_cues":[{"start_ms":-5,"text":"no"}]}`, 400},
		{`{"extracted_text":"other","transcript_cues":[{"start_ms":50,"text":"no"}]}`, 400},
		{`{"transcript_cues":[{"start_ms":872000,"text":"precise     words"}]}`, 200},
	} {
		rec := doReq(h, "PATCH", path, strings.NewReader(tc.raw), nil)
		if rec.Code != tc.code {
			t.Errorf("%d %s", rec.Code, rec.Body.String())
		}
	}
	rec := doReq(h, "GET", "/api/v1/search?q=precise+words", nil, nil)
	var out struct{ Results []model.Item }
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Results) != 1 || out.Results[0].MatchContext == nil ||
		out.Results[0].MatchContext.Label != "YouTube · 14:32" || out.Results[0].MatchContext.LinkID == "" || out.Results[0].Attachments[0].ExtractedText != "precise words" {
		t.Errorf("missing YouTube timestamp: %s", rec.Body.String())
	}
}

func TestVisualSearchReportsPendingBatches(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	data := makeTestPNG(t, 135, 90)
	for range 14 {
		uploadFileItem(t, h, "general", "chart.png", data, "catalog")
	}
	for i := range 4 {
		rec := doReq(h, "GET", "/api/v1/search?q=orient:landscape", nil, nil)
		var page struct {
			Results  []model.Item
			Indexing bool
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &page) != nil {
			t.Fatal(rec.Body.String())
		}
		if !page.Indexing {
			if i == 0 || len(page.Results) != 14 {
				t.Fatalf("finished after %d requests with %d results", i+1, len(page.Results))
			}
			if ids, err := d.UnhashedImages(t.Context(), "", 20); err != nil || len(ids) != 0 {
				t.Fatalf("unindexed images: %v, %v", ids, err)
			}
			return
		}
	}
	t.Fatal("batch indexer did not finish")
}

func TestSearchUnicodeNormalizationAPIRoundTrip(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()

	names := []struct {
		stem string
		nfc  string
		nfd  string
	}{
		{"がくせい", norm.NFC.String("がくせい-5.txt"), norm.NFD.String("がくせい-6.txt")},
		{"바람", norm.NFC.String("바람-1.txt"), norm.NFD.String("바람-2.txt")},
		{"κόσμος", norm.NFC.String("κόσμος-1.txt"), norm.NFD.String("κόσμος-2.txt")},
		{"Йога", norm.NFC.String("Йога-1.txt"), norm.NFD.String("Йога-2.txt")},
		{"Їжа", norm.NFC.String("Їжа-1.txt"), norm.NFD.String("Їжа-2.txt")},
		{"Café", norm.NFC.String("Café-1.txt"), norm.NFD.String("Café-2.txt")},
	}

	type uploaded struct {
		item     model.Item
		saved    string
		opposite string
	}
	var pairs []uploaded
	for _, tc := range names {
		nfcItem := uploadFileItem(t, h, "general", tc.nfc, []byte("nfc"), "")
		nfdItem := uploadFileItem(t, h, "general", tc.nfd, []byte("nfd"), "")
		if nfcItem.Attachments[0].Filename != tc.nfc {
			t.Fatalf("upload altered NFC filename: got %x, want %x", nfcItem.Attachments[0].Filename, tc.nfc)
		}
		if nfdItem.Attachments[0].Filename != tc.nfd {
			t.Fatalf("upload altered NFD filename: got %x, want %x", nfdItem.Attachments[0].Filename, tc.nfd)
		}
		pairs = append(pairs,
			uploaded{item: nfcItem, saved: tc.nfc, opposite: norm.NFD.String(tc.nfc)},
			uploaded{item: nfdItem, saved: tc.nfd, opposite: norm.NFC.String(tc.nfd)},
		)
	}

	for _, p := range pairs {
		rec := doReq(h, "GET", "/api/v1/search?q="+url.QueryEscape(p.opposite), nil, nil)
		var out struct {
			Results    []model.Item `json:"results"`
			TotalCount int          `json:"total_count"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("search %q failed: %d %s", p.opposite, rec.Code, rec.Body.String())
		}
		if len(out.Results) != 1 || out.Results[0].ID != p.item.ID {
			t.Fatalf("search %q for saved %q: got %d results (%+v)", p.opposite, p.saved, len(out.Results), out.Results)
		}
		if out.Results[0].Attachments[0].Filename != p.saved {
			t.Fatalf("search %q mutated filename: got %x, want %x", p.opposite, out.Results[0].Attachments[0].Filename, p.saved)
		}

		frec := doReq(h, "GET", "/api/v1/files?filename="+url.QueryEscape(p.opposite), nil, nil)
		var filesOut struct {
			Items      []model.Item `json:"items"`
			TotalCount int          `json:"total_count"`
		}
		if frec.Code != http.StatusOK || json.Unmarshal(frec.Body.Bytes(), &filesOut) != nil {
			t.Fatalf("files %q failed: %d %s", p.opposite, frec.Code, frec.Body.String())
		}
		if filesOut.TotalCount != 1 || len(filesOut.Items) != 1 || filesOut.Items[0].Attachments[0].Filename != p.saved {
			t.Fatalf("files %q for saved %q: got %+v", p.opposite, p.saved, filesOut)
		}
	}
}
