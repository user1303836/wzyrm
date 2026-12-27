package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
	"golang.org/x/text/unicode/norm"
)

func recallPost(t *testing.T, d *DB, input CreateItemInput) *model.Item {
	t.Helper()
	ch, err := d.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	input.ChannelID = ch.ID
	item, _, err := d.CreateItem(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// The UI tests translate the same phrases with January 5, 2026 as the local date.
func TestRecallPhraseQueries(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	for _, sample := range []struct {
		kind, name, day, body string
		duration              int64
	}{
		{"image", "station.png", "2026-01-04", "Morning", 0},
		{"image", "Screenshot-01.png", "2026-01-05", "Pricing", 0},
		{"image", "cover.jpg", "2026-01-05", "Album cover", 0},
		{"audio", "loop.wav", "2025-12-30", "Bass synth", 10000},
		{"audio", "old.wav", "2025-12-29", "Before last week", 900000},
		{"video", "modular.mp4", "2026-01-05", "Synth https://youtu.be/demo", 590000},
		{"video", "set.webm", "2026-01-05", "Live https://www.youtube.com/watch?v=set", 600000},
	} {
		item := recallPost(t, d, CreateItemInput{
			Body: sample.body, SourceDevice: "Galaxy S25",
			Attachments: []CreateAttachmentInput{{Kind: sample.kind, Filename: sample.name, DurationMs: &sample.duration}},
		})
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET created_at=? WHERE id=?`, sample.day+"T12:00:00Z", item.ID); err != nil {
			t.Fatal(err)
		}
		if sample.name == "cover.jpg" {
			w, h := 120, 170
			if err := d.SaveAttachmentMetadata(ctx, item.Attachments[0].ID, MediaMetaUpdate{
				Width: &w, Height: &h, Metadata: map[string]any{"dominant_colors": []string{"#255bbf"}},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	data, err := os.ReadFile("testdata/recall_phrases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Phrase, Structured, Filename string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Phrase, func(t *testing.T) {
			hits, err := d.Search(ctx, ParseSearchQuery(tc.Structured))
			if err != nil || len(hits) != 1 || len(hits[0].Attachments) != 1 || hits[0].Attachments[0].Filename != tc.Filename {
				t.Fatalf("%q: expected only %s, got %+v, %v", tc.Structured, tc.Filename, hits, err)
			}
			if q := ParseSearchQuery(tc.Phrase); q.Text != tc.Phrase {
				t.Errorf("literal search lost %q", tc.Phrase)
			}
		})
	}
}

func TestRecallFiltersTargetOneAttachmentBeforePaging(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	for _, device := range []string{"iPhone mini", "s25", "work-mac"} {
		post := recallPost(t, d, CreateItemInput{Body: "Pricing", SourceDevice: device, Tags: []string{"kit"}, Attachments: []CreateAttachmentInput{
			{Kind: "image", Filename: "red.png"}, {Kind: "image", Filename: "Screenshot 2026.png"}, {Kind: "image", Filename: "tile.jpg"},
		}})
		for i, a := range post.Attachments {
			width, height := []int{200, 100, 80}[i], []int{100, 200, 80}[i]
			err := d.SaveAttachmentMetadata(ctx, a.ID, MediaMetaUpdate{Width: &width, Height: &height, Metadata: map[string]any{
				"dominant_colors": []string{[]string{"#ff0011", "#3264eb", "#888888"}[i]},
			}})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		query, name string
		count       int
	}{
		{"type:image color:Blue orient:portrait is:screenshot pricing", "Screenshot 2026.png", 3},
		{"device:phone is:screenshot", "Screenshot 2026.png", 2},
		{"device:S25 color:#3265ed ext:PNG in:#general tag:kit", "Screenshot 2026.png", 1},
		{"device:\"phone mini\" aspect:portrait", "Screenshot 2026.png", 1},
		{"orient:square color:gray", "tile.jpg", 3},
		{"orient:landscape color:#f00", "red.png", 3},
		{"color:red orient:portrait", "", 0},
		{"is:screenshot ext:jpg", "", 0},
		{"type:video color:blue", "", 0},
	} {
		hits, err := d.Search(ctx, ParseSearchQuery(tc.query))
		if err != nil || len(hits) != tc.count {
			t.Errorf("%q got %d, want %d, err=%v", tc.query, len(hits), tc.count, err)
			continue
		}
		for _, hit := range hits {
			if len(hit.MatchedAttachmentIDs) != 1 {
				t.Fatal(hit.MatchedAttachmentIDs)
			}
			for _, a := range hit.Attachments {
				if a.ID == hit.MatchedAttachmentIDs[0] && a.Filename != tc.name {
					t.Errorf("%s matched %s", tc.query, a.Filename)
				}
			}
		}
	}
	q := ParseSearchQuery("color:blue")
	q.Limit, q.Offset = 1, 1
	hits, err := d.Search(ctx, q)
	if err != nil || len(hits) != 1 || hits[0].SourceDevice != "s25" {
		t.Fatalf("offset: %+v %v", hits, err)
	}
}

func TestDeviceFilterPreservesAliasesAndLiteralWildcards(t *testing.T) {
	d := openTestDB(t)
	for _, device := range []string{"S25 Ultra", "s10", "S2", "ANDROID", "Pixel", "Galaxy", "iPhone", "MAC%_1", "macXX1"} {
		recallPost(t, d, CreateItemInput{Body: "Studio", SourceDevice: device})
	}
	for query, want := range map[string]int{"device:phone": 6, "device:mac%_1": 1, "device:MAC": 2} {
		items, total, err := d.SearchPage(t.Context(), ParseSearchQuery(query))
		if err != nil || total != want || len(items) != want {
			t.Fatalf("%s: got %d items, total %d, want %d, err %v", query, len(items), total, want, err)
		}
	}
}

func TestSearchKeepsUnrecognizedAndIncompleteFiltersLiteral(t *testing.T) {
	d := openTestDB(t)
	recallPost(t, d, CreateItemInput{Body: "unrelated"})
	for _, raw := range []string{`type:unknown`, `type:note,unknown`, `pinned:maybe`, `device:"Studio`, `after:9999999w`, `ext:.`} {
		q := ParseSearchQuery(raw)
		if q.Text != raw {
			t.Errorf("%q was consumed as a filter: %+v", raw, q)
		}
		if hits, total, err := d.SearchPage(t.Context(), q); err != nil || total != 0 || len(hits) != 0 {
			t.Errorf("unexpected hits for %q: %d, %v", raw, total, err)
		}
	}
}

func TestSearchPastedWhitespaceAndQuotedOperators(t *testing.T) {
	d := openTestDB(t)
	want := recallPost(t, d, CreateItemInput{Body: "café OR 合成", SourceDevice: "Studio Mac"})
	recallPost(t, d, CreateItemInput{Body: "café OR 合成", SourceDevice: "Phone"})
	for _, sep := range []string{"\r\n", "\u00a0", "\u3000", "\t"} {
		raw := `"café OR 合成"` + sep + `device:"Studio Mac"`
		hits, total, err := d.SearchPage(t.Context(), ParseSearchQuery(raw))
		if err != nil || total != 1 || len(hits) != 1 || hits[0].ID != want.ID {
			t.Errorf("%q: got %d, want Studio Mac only, err %v", raw, total, err)
		}
	}
}

func TestDeviceAndAuthorFiltersMatchUnicodeCase(t *testing.T) {
	d := openTestDB(t)
	want := recallPost(t, d, CreateItemInput{Body: "session", SourceDevice: "Élodie Studio", AuthorName: "Алина"})
	recallPost(t, d, CreateItemInput{Body: "unrelated", SourceDevice: "Phone"})
	for _, raw := range []string{`device:Élodie`, `device:élod`, `from:"Élodie Studio"`, `from:алина`} {
		hits, total, err := d.SearchPage(t.Context(), ParseSearchQuery(raw))
		if err != nil || total != 1 || len(hits) != 1 || hits[0].ID != want.ID {
			t.Errorf("%q: got %d, want one matching device or author, err %v", raw, total, err)
		}
	}
}

func TestRecallDurationAndLiteralQualifiers(t *testing.T) {
	d := openTestDB(t)
	for _, ms := range []int64{5900, 600000, 600001} {
		recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "video", Filename: "test.mp4", DurationMs: &ms}}})
	}
	for query, n := range map[string]int{"duration:>10m": 1, "type:video duration:>=10min": 2, "duration:<6s": 1, "duration:<=600": 2, "duration:10minutes": 1, "duration:>1s duration:<0.5m": 1} {
		hits, err := d.Search(t.Context(), ParseSearchQuery(query))
		if err != nil || len(hits) != n {
			t.Errorf("%s got %d, %v", query, len(hits), err)
		}
	}
	const literal = `"is:screenshot" color:noise orient:slanted is:custom duration:forever`
	if q := ParseSearchQuery(literal); q.Text != literal {
		t.Errorf("lost literal text %q", q.Text)
	}
}

func TestStoredImageSignatureUsesLiveHashedCopy(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	file := CreateAttachmentInput{Kind: "image", Filename: "photo.png", BlobHash: strings.Repeat("a", 64)}
	save := func(hash string) *model.Item {
		t.Helper()
		it := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{file}})
		if hash != "" {
			meta := MediaMetaUpdate{Metadata: map[string]any{"dhash": hash}}
			if err := d.SaveAttachmentMetadata(ctx, it.Attachments[0].ID, meta); err != nil {
				t.Fatal(err)
			}
		}
		return it
	}
	live := save("0123456789abcdef")
	save("")
	if _, err := d.SoftDeleteItem(ctx, save("ffffffffffffffff").ID, "me"); err != nil {
		t.Fatal(err)
	}
	sig, err := d.StoredImageSignature(ctx, file.BlobHash)
	if err != nil || sig == nil || sig.DHash != "0123456789abcdef" || sig.BlobHash != file.BlobHash {
		t.Fatal(sig, err)
	}
	if _, err := d.SoftDeleteItem(ctx, live.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if sig, err = d.StoredImageSignature(ctx, file.BlobHash); err != nil || sig == nil || sig.DHash != "" {
		t.Fatal(sig, err)
	}
}

func TestRecallColorAndScreenHeuristics(t *testing.T) {
	for name, hex := range map[string]string{
		"red": "#e23332", "orange": "#ffa500", "yellow": "#ffdb01", "green": "#008000", "teal": "#008080", "blue": "#00f", "purple": "#8833cc", "pink": "#ff69b4", "brown": "#a52a2a", "black": "#000", "white": "#fff", "gray": "#8a8a8a",
	} {
		c, ok := parseColor(hex)
		if !ok || !colorMatch(name, []lab{c}) {
			t.Errorf("%s should match %s", name, hex)
		}
	}
	if !isScreenshot("Screen Shot 01.jpg", "", 0, 0, false) || !isScreenshot("IMG.png", "", 1170, 2532, false) ||
		!isScreenshot("IMG.jpg", "", 500, 250, true) || isScreenshot("sun.jpg", "", 1080, 2400, false) ||
		isScreenshot("tiny.png", "", 48, 48, false) {
		t.Error("screenshot classification")
	}
}

func TestRankedPageCountsFilteredPostsAndKeepsFileTags(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	var ids []string
	for _, body := range []string{"wave field", "wave field", "wave wave wave"} {
		post := recallPost(t, d, CreateItemInput{Body: body, Attachments: []CreateAttachmentInput{
			{Kind: "audio", Filename: "loop.wav"}, {Kind: "image", Filename: "art.jpg"},
		}})
		id := post.Attachments[0].ID
		if _, _, err := d.ModifyAttachmentTags(ctx, id, []string{"pick"}, nil, "", "tester"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	recallPost(t, d, CreateItemInput{Body: "wave wave wave wave"})
	q := ParseSearchQuery("wave in:general tag:pick")
	q.Limit = 1
	for offset, want := range []string{ids[2], ids[1], ids[0], ""} {
		q.Offset = offset
		page, total, err := d.SearchPage(ctx, q)
		if err != nil || total != 3 || len(page) != min(1, 3-offset) {
			t.Fatalf("offset %d: got %d of %d, err %v", offset, len(page), total, err)
		}
		if want != "" && (len(page[0].MatchedAttachmentIDs) != 1 || page[0].MatchedAttachmentIDs[0] != want) {
			t.Fatalf("offset %d: got files %v, want %s", offset, page[0].MatchedAttachmentIDs, want)
		}
	}
}

func TestSearchMatchContextAndCueFallback(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	video := recallPost(t, d, CreateItemInput{
		Body: "https://www.youtube.com/watch?v=abc", Tags: []string{"patchbay"},
		Attachments: []CreateAttachmentInput{
			{Kind: "video", Filename: "drums.mkv", ExtractedText: "Intro sidechain compression on the kick. Later sidechain.",
				TranscriptCues: []model.TranscriptCue{
					{StartMs: 0, Text: "Intro"}, {StartMs: 872123, Text: "sidechain"},
					{StartMs: 874000, Text: "compression on the kick."}, {StartMs: 899000, Text: "Later sidechain."},
				}},
			{Kind: "image", Filename: "board-study.png", ExtractedText: "🌊 — Enable Résumé controls now"},
			{Kind: "video", Filename: "second.mp4", ExtractedText: "Untimed captions"},
		},
	})
	recallPost(t, d, CreateItemInput{Body: "Mixing notes\n" + strings.Repeat("further ", 30) + "🌟 Café noir with beans " + strings.Repeat("coda ", 44),
		ArchivedLink: &model.LinkEmbed{URL: "https://groove.example/post", Domain: "groove.example", Title: "Designing dynamics", Description: "Analog techniques", ArticleText: "A preface. A compander for recording.", ArticleMarkdown: "A **compander** for recording."}})
	if _, err := d.UpdateAttachmentMediaDetails(ctx, video.Attachments[0].ID, MediaMetaUpdate{Metadata: map[string]any{"video_codec": "H.264"}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query, source, label, first string
		timed                       int64
	}{
		{`"sidechain compression"`, "transcript", "YouTube · 14:32", "sidechain compression", 872123},
		{"intro type:video", "transcript", "YouTube · 0:00", "Intro", 0},
		{"untimed", "transcript", "Transcript", "Untimed", -1},
		{"resume type:image", "ocr", "Text in image", "Résumé", -1},
		{"compand", "article", "Article", "compander", -1},
		{`"cafe noir"`, "body", "#general", "Café noir", -1},
		{"board", "filename", "Filename", "board", -1},
		{"patchbay", "tag", "Tag", "patchbay", -1},
		{"dynamics", "title", "Title", "dynamics", -1},
		{"groove", "link", "Link", "groove", -1},
	} {
		q := ParseSearchQuery(tc.query)
		for _, q.NewestFirst = range []bool{false, true} {
			hits, err := d.Search(ctx, q)
			if err != nil || len(hits) != 1 || hits[0].MatchContext == nil {
				t.Fatalf("%s missing context: %v %v", tc.query, hits, err)
			}
			m := hits[0].MatchContext
			if m.Source != tc.source || m.Label != tc.label || len(m.Highlights) == 0 || len([]rune(m.Snippet)) > 114 {
				t.Fatalf("%s: %+v", tc.query, m)
			}
			h := m.Highlights[0]
			if text := string([]rune(m.Snippet)[h.Start:h.End]); text != tc.first {
				t.Errorf("%s highlight %q, want %q", tc.query, text, tc.first)
			}
			if (tc.timed < 0) != (m.TimestampMs == nil) || (m.TimestampMs != nil && *m.TimestampMs != tc.timed) {
				t.Errorf("unexpected timestamp %s %+v", tc.query, m)
			}
			if (m.Source == "article" || m.Source == "title" || m.Source == "link" || tc.timed >= 0) && m.LinkID == "" {
				t.Errorf("missing link: %+v", m)
			}
			if (m.Source == "transcript" || m.Source == "ocr" || m.Source == "filename") && m.AttachmentID == "" {
				t.Errorf("missing attachment: %+v", m)
			}
		}
	}
	if _, err := d.UpdateAttachmentExtractedText(ctx, video.Attachments[0].ID, "Replacement intro", "tester"); err != nil {
		t.Fatal(err)
	}
	hits, err := d.Search(ctx, ParseSearchQuery("intro"))
	if err != nil || len(hits) != 1 || hits[0].MatchContext.TimestampMs != nil {
		t.Error("stale timestamp after transcript edit")
	}
	hits, err = d.Search(ctx, ParseSearchQuery("type:image"))
	if err != nil || len(hits) != 1 || hits[0].MatchContext != nil {
		t.Error("filter-only searches need no excerpt")
	}
	raw, _ := json.Marshal(hits[0])
	if strings.Contains(string(raw), "transcript_cues") {
		t.Fatal("timings leaked into normal item payload")
	}
}

func TestSearchRecallMigrationPreservesOlderAttachments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	item := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "video", Filename: "legacy.mp4", ExtractedText: "legacy words"}}})
	if _, err := d.sql.Exec(`DROP INDEX idx_attachments_visual; ALTER TABLE attachments DROP COLUMN transcript_cues_json`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for range 2 {
		d, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		hits, err := d.Search(t.Context(), ParseSearchQuery("legacy words"))
		if err != nil || len(hits) != 1 || hits[0].ID != item.ID || hits[0].MatchContext == nil || hits[0].MatchContext.TimestampMs != nil {
			t.Fatalf("legacy search: %+v %v", hits, err)
		}
		d.Close()
	}
}

func TestSearchUnicodeNormalizationNFCAndNFD(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	cases := []struct {
		label string
		stem  string
		file  string
	}{
		{"Japanese", "がくせい", "がくせい-5.txt"},
		{"Korean", "바람", "바람.txt"},
		{"Greek", "κόσμος", "κόσμος.txt"},
		{"Cyrillic-Yo", "Йога", "Йога.txt"},
		{"Cyrillic-Yi", "Їжа", "Їжа.txt"},
		{"Latin-French", "Café", "Café.txt"},
		{"Latin-Vietnamese", "biển", "biển.txt"},
		{"Latin-Nordic", "Ångström", "Ångström.txt"},
		{"Latin-Spanish", "mañana", "mañana.txt"},
		{"Latin-Cedilla", "Français", "Français.txt"},
	}

	for _, tc := range cases {
		nfcName := norm.NFC.String(tc.file)
		nfdName := norm.NFD.String(tc.file)
		if nfcName == nfdName {
			t.Fatalf("%s fixture %q must differ between NFC and NFD", tc.label, tc.file)
		}
		nfcStem := norm.NFC.String(tc.stem)
		nfdStem := norm.NFD.String(tc.stem)

		for _, dir := range []struct {
			name, savedFile, queryFull, queryStem string
			wantNFC                               bool
		}{
			{"NFC_saved_NFD_query", nfcName, nfdName, nfdStem, true},
			{"NFD_saved_NFC_query", nfdName, nfcName, nfcStem, false},
		} {
			t.Run(tc.label+"/"+dir.name, func(t *testing.T) {
				sub := openTestDB(t)
				post := recallPost(t, sub, CreateItemInput{
					Attachments: []CreateAttachmentInput{{Kind: "file", Filename: dir.savedFile}},
				})

				// Exact original filename bytes/codepoints must be preserved in storage.
				if got := post.Attachments[0].Filename; got != dir.savedFile {
					t.Fatalf("saved filename mutated: got %x, want %x", got, dir.savedFile)
				}
				if norm.NFC.IsNormalString(post.Attachments[0].Filename) != dir.wantNFC {
					t.Fatalf("saved filename NFC=%v, want %v", norm.NFC.IsNormalString(post.Attachments[0].Filename), dir.wantNFC)
				}

				// Full filename, quoted filename, and stem queries in opposite normalization form must all match.
				for _, q := range []string{dir.queryFull, `"` + dir.queryFull + `"`, dir.queryStem} {
					hits, err := sub.Search(ctx, ParseSearchQuery(q))
					if err != nil || len(hits) != 1 || hits[0].ID != post.ID {
						t.Fatalf("Search(%q) for saved %q: got %d hits (%+v), err=%v", q, dir.savedFile, len(hits), hits, err)
					}
					if hits[0].Attachments[0].Filename != dir.savedFile {
						t.Fatalf("Search(%q) altered returned filename: got %x, want %x", q, hits[0].Attachments[0].Filename, dir.savedFile)
					}
					if hits[0].MatchContext == nil || hits[0].MatchContext.AttachmentID != post.Attachments[0].ID {
						t.Fatalf("Search(%q) missing attachment match context: %+v", q, hits[0].MatchContext)
					}
				}

				// Files view (file_index) substring search must also match across NFC/NFD while returning original filename.
				page, err := sub.ListFiles(ctx, FileQuery{Filename: dir.queryStem, Limit: 10})
				if err != nil || page.TotalCount != 1 || len(page.Rows) != 1 || page.Rows[0].AttachmentID != post.Attachments[0].ID {
					t.Fatalf("ListFiles(Filename=%q): got %+v, err=%v", dir.queryStem, page, err)
				}
				if page.Items[0].Attachments[0].Filename != dir.savedFile {
					t.Fatalf("ListFiles altered returned filename: got %x, want %x", page.Items[0].Attachments[0].Filename, dir.savedFile)
				}
			})
		}
	}

	// Mixed-attachment post: exact canonical match beats distractor without dakuten/diacritic,
	// and preserves exact original NFD/NFC filenames on sibling attachments.
	jpPlain := "かくせい-5.txt"
	jpNFD := norm.NFD.String("がくせい-5.txt")
	koNFC := norm.NFC.String("바람-5.txt")
	cyPlain := "Иога.txt"
	cyNFD := norm.NFD.String("Йога.txt")
	mixed := recallPost(t, d, CreateItemInput{
		Body: "Mixed notes with " + norm.NFD.String("κόσμος"),
		Tags: []string{norm.NFD.String("がくせい")},
		ArchivedLink: &model.LinkEmbed{
			URL:   "https://example.invalid/unicode",
			Title: norm.NFD.String("Їжа Guide"),
		},
		SourceDevice: norm.NFD.String("Élodie Studio"),
		AuthorName:   norm.NFD.String("Йога"),
		Attachments: []CreateAttachmentInput{
			{Kind: "file", Filename: jpPlain},
			{Kind: "file", Filename: jpNFD},
			{Kind: "file", Filename: koNFC},
			{Kind: "file", Filename: cyPlain},
			{Kind: "file", Filename: cyNFD},
		},
	})

	for _, tc := range []struct {
		query  string
		wantID string
		wantFn string
	}{
		{norm.NFC.String("がくせい-5.txt"), mixed.Attachments[1].ID, jpNFD},
		{norm.NFC.String("がくせい"), mixed.Attachments[1].ID, jpNFD},
		{norm.NFD.String("바람-5.txt"), mixed.Attachments[2].ID, koNFC},
		{norm.NFD.String("바"), mixed.Attachments[2].ID, koNFC},
		{norm.NFC.String("Йога"), mixed.Attachments[4].ID, cyNFD},
	} {
		hits, err := d.Search(ctx, ParseSearchQuery(tc.query))
		if err != nil || len(hits) != 1 || hits[0].MatchContext == nil {
			t.Fatalf("mixed Search(%q): %+v, err=%v", tc.query, hits, err)
		}
		if hits[0].MatchContext.AttachmentID != tc.wantID {
			t.Fatalf("mixed Search(%q) attributed to %q, want %q (%+v)", tc.query, hits[0].MatchContext.AttachmentID, tc.wantID, hits[0].MatchContext)
		}
		if hits[0].MatchContext.Snippet != tc.wantFn {
			t.Fatalf("mixed Search(%q) snippet %x, want original %x", tc.query, hits[0].MatchContext.Snippet, tc.wantFn)
		}
	}

	// Body, link title, tag filter, device filter, and from filter across NFC/NFD.
	for _, q := range []string{
		norm.NFC.String("κόσμος"),
		norm.NFC.String("Їжа"),
		"#" + norm.NFC.String("がくせい"),
		"tag:" + norm.NFC.String("がくせい"),
		"device:" + norm.NFC.String("Élodie"),
		"from:" + norm.NFC.String("Йога"),
	} {
		hits, err := d.Search(ctx, ParseSearchQuery(q))
		if err != nil || len(hits) != 1 || hits[0].ID != mixed.ID {
			t.Fatalf("field Search(%q): got %d hits, err=%v", q, len(hits), err)
		}
	}
}

func TestSearchUnicodeNormalizationMigrationReindexesExistingDB(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy-nfd.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	nfdJP := norm.NFD.String("がくせい-5.txt")
	nfdKO := norm.NFD.String("바람.txt")
	nfdGR := norm.NFD.String("κόσμος.txt")
	nfdCY1 := norm.NFD.String("Йога.txt")
	nfdCY2 := norm.NFD.String("Їжа.wav")

	jpItem := recallPost(t, d, CreateItemInput{
		Body:        norm.NFD.String("日本語メモ がくせい"),
		Attachments: []CreateAttachmentInput{{Kind: "file", Filename: nfdJP}},
	})
	koItem := recallPost(t, d, CreateItemInput{
		Attachments: []CreateAttachmentInput{{Kind: "file", Filename: nfdKO}},
	})
	grItem := recallPost(t, d, CreateItemInput{
		Attachments: []CreateAttachmentInput{{Kind: "file", Filename: nfdGR}},
	})
	cyItem := recallPost(t, d, CreateItemInput{
		Attachments: []CreateAttachmentInput{{Kind: "file", Filename: nfdCY1}},
	})
	audioItem := recallPost(t, d, CreateItemInput{
		Attachments: []CreateAttachmentInput{{Kind: "audio", Filename: nfdCY2}},
	})

	// Simulate a pre-NFC database: raw NFD rows in items_fts and file_index,
	// a legacy row with NULL optional columns, and no search_nfc_version marker.
	if _, err := d.sql.ExecContext(ctx, `DELETE FROM items_fts`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, body, fn string
	}{
		{jpItem.ID, norm.NFD.String("日本語メモ がくせい"), nfdJP},
		{koItem.ID, "", nfdKO},
		{grItem.ID, "", nfdGR},
		{cyItem.ID, "", nfdCY1},
		{audioItem.ID, "", nfdCY2},
	} {
		if _, err := d.sql.ExecContext(ctx,
			`INSERT INTO items_fts (item_id, body, filenames, extracted_text, link_text, tags) VALUES (?, ?, ?, '', '', '')`,
			row.id, row.body, row.fn); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.sql.ExecContext(ctx, `INSERT INTO items_fts (item_id, body) VALUES ('legacy-null-cols', ?)`, norm.NFD.String("がくせい")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE file_index SET filename = ? WHERE id = ?`, strings.ToLower(nfdJP), jpItem.Attachments[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE file_index SET filename = ?, audio_text = ? WHERE id = ?`, strings.ToLower(nfdCY2), strings.ToLower(nfdCY2), audioItem.Attachments[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `DELETE FROM meta WHERE key = 'search_nfc_version'`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen twice to verify migration runs cleanly and is idempotent on subsequent startups.
	for run := range 2 {
		d, err = Open(path)
		if err != nil {
			t.Fatalf("reopen run %d: %v", run, err)
		}
		if ver, _, err := d.GetMeta(ctx, "search_nfc_version"); err != nil || ver != searchNFCVersion {
			t.Fatalf("run %d: search_nfc_version = %q, err = %v", run, ver, err)
		}
		if ver, _, err := d.GetMeta(ctx, "schema_version"); err != nil || ver != "9" {
			t.Fatalf("run %d: schema_version = %q, err = %v", run, ver, err)
		}

		for _, tc := range []struct {
			query  string
			wantID string
			wantFn string
		}{
			{norm.NFC.String("がくせい-5.txt"), jpItem.ID, nfdJP},
			{norm.NFD.String("がくせい-5.txt"), jpItem.ID, nfdJP},
			{norm.NFC.String("바람.txt"), koItem.ID, nfdKO},
			{norm.NFC.String("κόσμος.txt"), grItem.ID, nfdGR},
			{norm.NFC.String("Йога.txt"), cyItem.ID, nfdCY1},
			{norm.NFC.String("Їжа.wav"), audioItem.ID, nfdCY2},
		} {
			hits, err := d.Search(ctx, ParseSearchQuery(tc.query))
			if err != nil || len(hits) != 1 || hits[0].ID != tc.wantID {
				t.Fatalf("run %d migrated Search(%q): got %d hits (%+v), err=%v", run, tc.query, len(hits), hits, err)
			}
			if hits[0].Attachments[0].Filename != tc.wantFn {
				t.Fatalf("run %d migrated filename mutated: got %x, want %x", run, hits[0].Attachments[0].Filename, tc.wantFn)
			}
		}

		// Files & Audio index queries also work after migration.
		page, err := d.ListFiles(ctx, FileQuery{Filename: norm.NFC.String("がくせい"), Limit: 10})
		if err != nil || page.TotalCount != 1 || page.Rows[0].AttachmentID != jpItem.Attachments[0].ID {
			t.Fatalf("run %d migrated ListFiles(Filename): %+v, err=%v", run, page, err)
		}
		audioPage, err := d.ListFiles(ctx, FileQuery{Audio: true, Text: norm.NFC.String("Їжа"), Limit: 10})
		if err != nil || audioPage.TotalCount != 1 || audioPage.Rows[0].AttachmentID != audioItem.Attachments[0].ID {
			t.Fatalf("run %d migrated ListFiles(Audio): %+v, err=%v", run, audioPage, err)
		}

		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkVisualSearch(b *testing.B) {
	d := benchmarkInbox(b)
	_, err := d.sql.Exec(`INSERT INTO attachments(id,item_id,kind,filename,mime_type,size_bytes,blob_hash,width,height,metadata_json,created_at)
		SELECT 'study-'||seq||'-'||side,id,'image','study-'||seq||'.jpg','image/jpeg',12345,printf('%064x',100000+2*seq+side),
		       800,1200,json_object('dhash',printf('%016x',seq*1234567891+side),'dominant_colors',json_array('#255bbf','#fcddb8','#172554')),created_at
		FROM items CROSS JOIN (SELECT 0 side UNION ALL SELECT 1) WHERE seq<=5000`)
	if err != nil {
		b.Fatal(err)
	}
	for _, query := range []string{"color:blue orient:portrait", "color:red", "similar"} {
		b.Run(query, func(b *testing.B) {
			q := ParseSearchQuery(query)
			if query == "similar" {
				q = model.SearchQuery{SimilarTo: &model.ImageSignature{DHash: "00000000499602d3", Colors: []string{"#255bbf", "#fcddb8"}}}
			}
			measureInbox(b, func() error {
				hits, err := d.Search(b.Context(), q)
				if err == nil && (len(hits) == 0) != (query == "color:red") {
					b.Fatalf("unexpected result count: %d", len(hits))
				}
				return err
			})
		})
	}
}
