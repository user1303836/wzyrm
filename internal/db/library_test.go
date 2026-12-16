package db

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func libraryPage(t *testing.T, d *DB, q FileQuery) FilePage {
	t.Helper()
	page, err := d.ListFiles(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestFilesLensTypes(t *testing.T) {
	d := openTestDB(t)
	expected := map[string]string{}
	for _, kind := range []string{"image", "video", "audio", "document", "file"} {
		item := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: kind, Filename: kind}}})
		if kind == "file" {
			kind = "other"
		}
		expected[kind] = item.ID
	}
	for kind, id := range expected {
		feed, err := d.ListItemsPage(t.Context(), ListItemsFilter{Lens: "files", Type: kind})
		if err != nil || feed.TotalCount != 1 || feed.Items[0].ID != id {
			t.Errorf("feed %s: %d matching posts, %v", kind, feed.TotalCount, err)
		}
		list := libraryPage(t, d, FileQuery{Kind: kind})
		if list.TotalCount != 1 || list.Items[0].ID != id {
			t.Errorf("list %s: %+v", kind, list.Rows)
		}
	}
	feed, err := d.ListItemsPage(t.Context(), ListItemsFilter{Lens: "files"})
	if err != nil || feed.TotalCount != len(expected) || libraryPage(t, d, FileQuery{}).TotalCount != len(expected) {
		t.Fatal("All should include every standalone attachment", err)
	}
	if libraryPage(t, d, FileQuery{Kind: "file"}).TotalCount != 2 {
		t.Fatal("legacy file filter should still include documents")
	}
}

func TestGlobalLensCountsLivePostsOnce(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	files := []CreateAttachmentInput{
		{Kind: "image", Filename: "a.png"}, {Kind: "image", Filename: "b.png"},
		{Kind: "video", Filename: "c.mp4"}, {Kind: "audio", Filename: "d.wav"},
	}
	mixed := recallPost(t, d, CreateItemInput{
		Body: "https://one.example/a https://two.example/b", Attachments: files, Pinned: true,
	})
	video := recallPost(t, d, CreateItemInput{Attachments: files[2:3]})
	kept := recallPost(t, d, CreateItemInput{Body: "keep", Attachments: files[:1]})
	trash := recallPost(t, d, CreateItemInput{Attachments: files, Pinned: true})
	if _, _, err := d.DeleteAttachment(ctx, kept.Attachments[0].ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, trash.ID, "me"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter         ListItemsFilter
		total, archive int
	}{
		{ListItemsFilter{Lens: "media", BeforeID: video.ID}, 2, 2},
		{ListItemsFilter{Lens: "media", Type: "image", AroundID: mixed.ID}, 1, 2},
		{ListItemsFilter{Lens: "media", Type: "audio"}, 1, 2},
		{ListItemsFilter{Lens: "video", BeforeID: video.ID}, 2, 2},
		{ListItemsFilter{Type: "audio"}, 1, 3},
		{ListItemsFilter{Lens: "link"}, 1, 1},
		{ListItemsFilter{Lens: "pinned"}, 1, 1},
	} {
		page, err := d.ListItemsPage(ctx, tc.filter)
		if err != nil || page.TotalCount != tc.total || page.ArchiveCount != tc.archive ||
			page.HasOlder || page.HasNewer != (tc.total > 1) || len(page.Items) != 1 || page.Items[0].ID != mixed.ID {
			t.Fatalf("%+v: total %d, archive %d, older %t, newer %t, items %d, err %v", tc.filter,
				page.TotalCount, page.ArchiveCount, page.HasOlder, page.HasNewer, len(page.Items), err)
		}
	}
}

func TestFilesBeyondFirstHundred(t *testing.T) {
	d := openTestDB(t)
	archive := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
		{Kind: "file", Filename: "Archive.zip", SizeBytes: 1 << 30},
	}})
	for i := range 100 {
		ext := []string{"txt", "csv"}[i%2]
		recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
			{Kind: "file", Filename: fmt.Sprintf("small%d.%s", i, ext), SizeBytes: int64(1000 + i)},
		}})
	}
	head, err := d.ListItems(t.Context(), ListItemsFilter{Lens: "file", Limit: 100})
	if err != nil || len(head) != 100 || head[0].Attachments[0].SizeBytes != 1099 || head[99].ID == archive.ID {
		t.Fatal("invalid feed fixture", err)
	}
	for _, sort := range []string{"size_desc", "name_asc", "date_asc", "type_desc"} {
		page := libraryPage(t, d, FileQuery{Sort: sort, Limit: 1})
		if page.TotalCount != 101 || !page.HasMore || len(page.Items) != 1 || page.Items[0].ID != archive.ID ||
			!maps.Equal(page.Extensions, map[string]int{"txt": 50, "csv": 50, "zip": 1}) {
			t.Fatalf("%s: %+v", sort, page)
		}
	}
}

func TestAudioPageWaveformsMatchSingleFile(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	for _, raw := range []string{"", "[]", "[0.25,0.75,1]", "[1,null,0]", "[", "[0.5,]"} {
		post := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "audio", Filename: "loop.wav"}}})
		if _, err := d.sql.Exec("UPDATE attachments SET waveform_json=? WHERE item_id=?", raw, post.ID); err != nil {
			t.Fatal(err)
		}
	}
	page := libraryPage(t, d, FileQuery{Audio: true})
	if len(page.Items) != 6 {
		t.Fatal(len(page.Items))
	}
	for _, item := range page.Items {
		file := item.Attachments[0]
		single, err := d.GetAttachment(ctx, file.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (single.Waveform == nil) != (file.Waveform == nil) || !slices.Equal(single.Waveform, file.Waveform) {
			t.Fatalf("waveform for %s: got %#v, want %#v", file.ID, file.Waveform, single.Waveform)
		}
	}
}

func TestAudioBeyondFirstHundred(t *testing.T) {
	d := openTestDB(t)
	first := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
		{Kind: "audio", Filename: "marimba_128bpm.wav"},
	}})
	for i := range 100 {
		recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
			{Kind: "audio", Filename: fmt.Sprintf("piano_%d_80bpm_Am.wav", i)},
		}})
	}
	head, err := d.ListItems(t.Context(), ListItemsFilter{Lens: "audio", Limit: 100})
	if err != nil || len(head) != 100 || head[99].ID == first.ID {
		t.Fatal("invalid audio feed fixture", err)
	}
	low, high := 125.0, 130.0
	for _, query := range []FileQuery{{Text: "marimba"}, {MinBPM: &low, MaxBPM: &high}, {Sort: "bpm_desc"}, {Sort: "name_asc"}} {
		query.Audio, query.Limit = true, 1
		page := libraryPage(t, d, query)
		if len(page.Rows) != 1 || page.Rows[0].AttachmentID != first.Attachments[0].ID || page.Rows[0].BPM != 128 {
			t.Fatalf("%+v: got %+v", query, page.Rows)
		}
	}
	last := libraryPage(t, d, FileQuery{Audio: true, Sort: "key_asc", Offset: 100})
	if last.TotalCount != 101 || len(last.Rows) != 1 || last.Rows[0].Key != "" || last.HasMore {
		t.Fatalf("last sample: %+v", last)
	}
}

func TestFilePagesAndScope(t *testing.T) {
	d := openTestDB(t)
	post := recallPost(t, d, CreateItemInput{Body: "Proofs", Tags: []string{"collection"}, Attachments: []CreateAttachmentInput{
		{Kind: "file", Filename: "Cover 10.PSD", SizeBytes: 5},
		{Kind: "file", Filename: "cover 2.psd", SizeBytes: 5},
		{Kind: "document", Filename: "a_100%.pdf", SizeBytes: 5},
		{Kind: "file", Filename: ".gitignore", SizeBytes: 5},
	}})
	extra := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
		{Kind: "image", Filename: "Cover 3.png", SizeBytes: 5},
		{Kind: "video", Filename: "demo.mp4", SizeBytes: 5},
		{Kind: "file", Filename: "dir.a/README", SizeBytes: 5},
		{Kind: "file", Filename: `dir.bt\mix.tar.gz`, SizeBytes: 5},
	}})
	for _, sort := range []string{"date_asc", "date_desc", "type_asc", "type_desc", "size_asc", "size_desc", "channel_asc", "channel_desc", "name_asc", "name_desc"} {
		seen := map[string]bool{}
		for _, offset := range []int{0, 3, 6, 9} {
			page := libraryPage(t, d, FileQuery{Sort: sort, Limit: 3, Offset: offset})
			if page.TotalCount != 8 || page.TotalFiles != 8 || page.HasMore != (offset < 6) || len(page.Rows) != max(0, min(8-offset, 3)) ||
				page.Extensions[""] != 2 || page.Extensions["gz"] != 1 || page.Extensions["psd"] != 2 {
				t.Fatalf("%s %d: %+v", sort, offset, page)
			}
			for _, match := range page.Rows {
				if seen[match.AttachmentID] {
					t.Fatalf("%s duplicate %s", sort, match.AttachmentID)
				}
				seen[match.AttachmentID] = true
			}
		}
	}
	for _, tc := range []struct {
		query FileQuery
		want  []string
	}{
		{FileQuery{Sort: "name_asc", Filename: "coVER"}, []string{"cover 2.psd", "Cover 3.png", "Cover 10.PSD"}},
		{FileQuery{Sort: "name_desc", Filename: "Cover"}, []string{"Cover 10.PSD", "Cover 3.png", "cover 2.psd"}},
		{FileQuery{Filename: "_100%"}, []string{"a_100%.pdf"}},
		{FileQuery{Kind: "image"}, []string{"Cover 3.png"}},
		{FileQuery{Scope: "in:general #collection proofs type:document"}, []string{"a_100%.pdf"}},
		{FileQuery{Scope: "ext:png,mp4 type:image"}, []string{"Cover 3.png"}},
		{FileQuery{Channel: "notes"}, nil},
		{FileQuery{Before: new(time.Time)}, nil},
		{FileQuery{After: &extra.CreatedAt, Kind: "video"}, []string{"demo.mp4"}},
	} {
		page := libraryPage(t, d, tc.query)
		names := map[string]string{}
		for _, it := range page.Items {
			for _, att := range it.Attachments {
				names[att.ID] = att.Filename
			}
		}
		var got []string
		for _, row := range page.Rows {
			got = append(got, names[row.AttachmentID])
		}
		if !slices.Equal(got, tc.want) || page.TotalCount != len(tc.want) {
			t.Errorf("%+v: got %v", tc.query, got)
		}
	}
	ext := ""
	if page := libraryPage(t, d, FileQuery{Extension: &ext}); page.TotalCount != 2 || page.TotalFiles != 8 {
		t.Fatal(page)
	}
	if hits, total, err := d.SearchPage(t.Context(), ParseSearchQuery("type:image ext:mp4")); err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("mixed sibling predicates matched %d items: %v", total, err)
	}
	pick := post.Attachments[1].ID
	if _, _, err := d.ModifyAttachmentTags(t.Context(), pick, []string{"pick"}, nil, "", "me"); err != nil {
		t.Fatal(err)
	}
	if page := libraryPage(t, d, FileQuery{Scope: "#collection #pick"}); page.TotalCount != 1 || page.Rows[0].AttachmentID != pick || len(page.Items[0].Attachments) != 4 {
		t.Fatal(page)
	}
	if err := d.RecordUsage(t.Context(), post.ID, model.AssetUsage{AttachmentID: pick, Action: "copy"}); err != nil {
		t.Fatal(err)
	}
	if page := libraryPage(t, d, FileQuery{Scope: "used:copy"}); page.TotalCount != 1 || page.Rows[0].AttachmentID != pick {
		t.Fatal(page)
	}
}

func TestAudioFilenameAndTags(t *testing.T) {
	for _, tc := range []struct {
		name string
		bpm  float64
		key  string
	}{
		{"acid_loop_128_Am.wav", 128, "Am"}, {"bass_v4_120_Fm.wav", 120, "Fm"}, {"pad_128bpm_F#m.flac", 128, "F#m"},
		{"Dmaj - 140 BPM.webm", 140, "D"}, {"piano (Cmin) 97.5BPM.m4a", 97.5, "Cm"},
		{"Drum_BPM-85.ogg", 85, ""}, {"loop_128.wav", 128, ""}, {"snare_120.wav", 0, ""}, {"track_A_v4.wav", 0, ""},
		{"sounds_am_lovely.mp3", 0, ""}, {"2024-02-01.wav", 0, ""}, {"Guitar Jam 03.wav", 0, ""},
		{"12345bpm.wav", 0, ""}, {"take-24bit.wav", 0, ""}, {"sample_128bpm_C.wav", 128, "C"},
		{"beat_401bpm_G♭m.wav", 0, "Gbm"}, {"test_key_D♯M.wav", 0, "D#"},
	} {
		if got := filenameMusic(tc.name); got.BPM != tc.bpm || got.Key != tc.key {
			t.Errorf("%s: got %+v", tc.name, got)
		}
	}
	if got := audioInfo("test.wav", map[string]any{"TBPM": "142 BPM", "TKEY": "Db major"}, nil); got.BPM != 142 || got.Key != "Db" {
		t.Fatal(got)
	}
}

func TestAudioIndexChangesAndFacets(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	info := func(q FileQuery) FilePage { q.Audio = true; return libraryPage(t, d, q) }
	post := recallPost(t, d, CreateItemInput{Body: "Copper room", Tags: []string{"live"}, Attachments: []CreateAttachmentInput{
		{Kind: "audio", Filename: "drums_128_Am.wav"},
		{Kind: "audio", Filename: "snare.wav"},
		{Kind: "file", Filename: "other.txt"},
	}})
	drums, snare := post.Attachments[0].ID, post.Attachments[1].ID
	if _, _, err := d.ModifyAttachmentTags(ctx, drums, []string{"bpm:137.5", "key:F#m", "steely"}, nil, "", "me"); err != nil {
		t.Fatal(err)
	}
	page := info(FileQuery{Text: "steely live #general copper"})
	if len(page.Rows) != 1 || page.Rows[0].BPM != 137.5 || page.Rows[0].Key != "F#m" {
		t.Fatal(page)
	}
	if err := d.SaveAttachmentMetadata(ctx, drums, MediaMetaUpdate{Metadata: map[string]any{"bpm": 92, "key": "Bb minor", "audio_codec": "PCM 24-bit"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{MetadataPatch: map[string]any{
		"audio_regions": map[string]any{drums: map[string]any{"intro": map[string]any{"name": "Intro / Fill", "start_ms": 0, "end_ms": 400}}},
	}}, "me"); err != nil {
		t.Fatal(err)
	}
	page = info(FileQuery{Text: "PCM Intro fill 92 Bbm", Key: "Bbm"})
	if len(page.Rows) != 1 || page.Rows[0].BPM != 92 || page.Rows[0].Key != "Bbm" {
		t.Fatal(page)
	}
	if page := info(FileQuery{Text: "snare intro"}); page.TotalCount != 0 {
		t.Fatal("sibling region leak", page)
	}
	estimates := map[string]MusicInfo{snare: {BPM: 130, Key: "Am"}, drums: {BPM: 160, Key: "C"}}
	page = info(FileQuery{Estimates: estimates, Key: "Am"})
	if page.TotalCount != 1 || page.Rows[0].BPM != 130 || page.Rows[0].AttachmentID != snare || page.Keys["Bbm"] != 1 || page.Keys["Am"] != 1 {
		t.Fatal(page)
	}
	if got := info(FileQuery{Key: "Am"}); got.TotalCount != 0 {
		t.Fatal("estimate persisted", got)
	}
	if _, err := d.UpdateAttachmentMediaDetails(ctx, snare, MediaMetaUpdate{Metadata: map[string]any{"TBPM": "95 bpm", "initialkey": "C♯ minor"}}); err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{ChannelID: &notes.ID}, "me"); err != nil {
		t.Fatal(err)
	}
	recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "audio", Filename: "bass_128_Am.wav"}}})
	page = info(FileQuery{Channel: "notes"})
	if page.TotalCount != 2 || page.Channels["general"] != 1 || page.Channels["notes"] != 2 || page.Keys["C#m"] != 1 || page.Keys["Am"] != 0 {
		t.Fatal(page)
	}
	if _, _, err := d.DeleteAttachment(ctx, drums, "me"); err != nil {
		t.Fatal(err)
	}
	if got := info(FileQuery{Channel: "notes"}); got.TotalCount != 1 || got.Keys["Bbm"] != 0 {
		t.Fatal(got)
	}
	if _, _, err := d.Restore(ctx, "attachment", drums, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, post.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if got := info(FileQuery{}); got.TotalCount != 1 || got.Channels["notes"] != 0 {
		t.Fatal(got)
	}
	if _, _, err := d.Restore(ctx, "item", post.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if got := info(FileQuery{Text: "#notes"}); got.TotalCount != 2 || got.Keys["Bbm"] != 1 {
		t.Fatal(got)
	}
}

func TestLibraryFollowsEditsAndChannelLifecycle(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Takes", Slug: "takes"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	post, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "rehearsal", Tags: []string{"135bpm", "key:Am"}})
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := d.AddAttachmentToItem(ctx, post.ID, CreateAttachmentInput{Kind: "audio", Filename: "studio.wav"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentExtractedText(ctx, file.ID, "timpani solo", "me"); err != nil {
		t.Fatal(err)
	}
	if got := libraryPage(t, d, FileQuery{Audio: true, Text: "rehearsal timpani #takes"}); got.TotalCount != 1 ||
		got.Rows[0].BPM != 135 || got.Rows[0].Key != "Am" {
		t.Fatal(got)
	}
	body, slug, name := "performance", "studio", "Studio"
	if _, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{Body: &body}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.UpdateChannel(ctx, ch.ID, UpdateChannelInput{Slug: &slug, Name: &name}, "me"); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"rehearsal", "#takes"} {
		if got := libraryPage(t, d, FileQuery{Audio: true, Text: old}); got.TotalCount != 0 {
			t.Fatal(got)
		}
	}
	if got := libraryPage(t, d, FileQuery{Audio: true, Text: "performance #studio", Channel: ch.ID}); got.TotalCount != 1 || got.Channels[slug] != 1 {
		t.Fatal(got)
	}
	if _, err := d.DeleteChannel(ctx, ch.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if got := libraryPage(t, d, FileQuery{}); got.TotalCount != 0 || len(got.Extensions) != 0 {
		t.Fatal(got)
	}
}

func TestFileIndexUpgradeAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "audio", Filename: "lead_130_Fm.wav"}}})
	if _, err := d.sql.Exec(`DROP TABLE file_index; UPDATE meta SET value='6' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	check := func() {
		p := libraryPage(t, d, FileQuery{})
		if len(p.Rows) != 1 || p.Rows[0].AttachmentID != post.Attachments[0].ID || p.Rows[0].BPM != 130 {
			t.Fatal(p)
		}
	}
	check()
	snap := filepath.Join(t.TempDir(), "snapshot.db")
	if err := d.VacuumInto(ctx, snap); err != nil {
		t.Fatal(err)
	}
	recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "file", Filename: "extra.zip"}}})
	if _, err := d.RestoreFromSnapshot(ctx, snap, ""); err != nil {
		t.Fatal(err)
	}
	check()
}
