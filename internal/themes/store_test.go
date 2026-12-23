package themes

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseHeaderMetadata(t *testing.T) {
	css := `/* @wzyrm-theme
 * name: Glass Studio
 * author: kaoru
 * appearance: dark
 * description: Subtle frosted dark surface with gentle pulse
 * swatches: #121317, #1d2028, #768eff, not-a-hex, #eceef2
 */
:root { --accent: #768eff; }`

	meta := ParseHeader(css)
	if meta.Name != "Glass Studio" || meta.Author != "kaoru" || meta.Appearance != "dark" {
		t.Fatalf("unexpected header meta: %+v", meta)
	}
	if len(meta.Swatches) != 4 || meta.Swatches[0] != "#121317" || meta.Swatches[3] != "#eceef2" {
		t.Fatalf("unexpected swatches: %+v", meta.Swatches)
	}

	noHeader := ParseHeader(`:root { --bg-canvas: #fff; }`)
	if noHeader.Appearance != "light" || noHeader.Name != "" {
		t.Fatalf("expected default light appearance without header, got %+v", noHeader)
	}
}

func TestThemeSaveDoesNotPublishAnotherWritersFile(t *testing.T) {
	store := NewStore(t.TempDir())
	first, err := os.Create(filepath.Join(store.Dir, "tape.css.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := first.WriteString("first"); err != nil {
		t.Fatal(err)
	}
	const second = ":root { --title: 'second' }"
	if _, err := store.Save("tape", second); err != nil {
		t.Fatal(err)
	}
	if _, err := first.WriteString(" late bytes"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ReadCSS("tape"); err != nil || string(got) != second {
		t.Fatalf("concurrent write changed published theme: %q, %v", got, err)
	}
}

func TestStoreCRUDAndValidation(t *testing.T) {
	st := NewStore(t.TempDir())

	// Reject path traversal, empty CSS, invalid UTF-8, and >512 KB files
	if _, err := st.Save("../escape", `:root{}`); !errors.Is(err, ErrInvalidSlug) {
		t.Fatalf("expected ErrInvalidSlug for path traversal, got %v", err)
	}
	if _, err := st.Save("ok-slug", "   "); !errors.Is(err, ErrEmptyCSS) {
		t.Fatalf("expected ErrEmptyCSS, got %v", err)
	}
	if _, err := st.Save("bad-utf8", ":root { --x: \"\xff\xfe\"; }"); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("expected ErrInvalidUTF8, got %v", err)
	}
	if _, err := st.Save("huge", strings.Repeat("a", MaxCSSBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}

	// Exact MaxCSSBytes limit should succeed.
	exactPrefix := ":root { --pad: '"
	exactSuffix := "'; }"
	exactCSS := exactPrefix + strings.Repeat("a", MaxCSSBytes-len(exactPrefix)-len(exactSuffix)) + exactSuffix
	if len(exactCSS) != MaxCSSBytes {
		t.Fatalf("bad exact test length: %d", len(exactCSS))
	}
	exactSaved, err := st.Save("exact-limit", exactCSS)
	if err != nil {
		t.Fatalf("exact MaxCSSBytes Save failed: %v", err)
	}
	if exactSaved.SizeBytes != MaxCSSBytes || exactSaved.Revision != ContentRevision([]byte(exactCSS)) {
		t.Fatalf("unexpected exact saved meta: %+v", exactSaved)
	}
	if err := st.Delete("exact-limit"); err != nil {
		t.Fatalf("Delete exact-limit: %v", err)
	}

	css := "/* @wzyrm-theme\nname: Warm Tape\nappearance: light\nswatches: #fffcf0, #205ea6\n*/\n:root { --accent: #205ea6; }\n"
	saved, err := st.Save("", css)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.ID != "warm-tape" || saved.CSSURL != "/api/v1/themes/warm-tape.css" || saved.Name != "Warm Tape" {
		t.Fatalf("unexpected saved theme: %+v", saved)
	}
	if len(saved.Revision) != 16 || saved.Revision != ContentRevision([]byte(css)) {
		t.Fatalf("unexpected revision: %q", saved.Revision)
	}

	list, err := st.List()
	if err != nil || len(list) != 1 || list[0].ID != "warm-tape" || list[0].Revision != saved.Revision {
		t.Fatalf("List: list=%+v err=%v", list, err)
	}

	raw, meta, err := st.Read("warm-tape")
	if err != nil || !strings.Contains(string(raw), "--accent: #205ea6") || meta.Revision != saved.Revision {
		t.Fatalf("Read: raw=%q meta=%+v err=%v", string(raw), meta, err)
	}

	if err := st.Delete("warm-tape"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.ReadCSS("warm-tape"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestStoreHardeningConsistentAcrossListAndRead(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)

	// Valid theme
	goodCSS := ":root { --accent: #112233; }\n"
	if _, err := st.Save("good", goodCSS); err != nil {
		t.Fatal(err)
	}

	// Manually placed oversized file
	if err := os.WriteFile(filepath.Join(dir, "oversized.css"), []byte(strings.Repeat("x", MaxCSSBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	// Manually placed invalid UTF-8 file
	if err := os.WriteFile(filepath.Join(dir, "bad-utf8.css"), []byte{0xff, 0xfe, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	// Manually placed empty/whitespace file
	if err := os.WriteFile(filepath.Join(dir, "empty.css"), []byte("   \n\t "), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlink pointing outside themes dir
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "secret.css")
		if err := os.WriteFile(outside, []byte(":root { --accent: #ff0000; }"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "linked.css")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if _, err := st.ReadCSS("linked"); !errors.Is(err, ErrUnsafeFile) {
			t.Fatalf("ReadCSS on symlink = %v, want ErrUnsafeFile", err)
		}
		if _, err := st.Save("linked", goodCSS); !errors.Is(err, ErrUnsafeFile) {
			t.Fatalf("Save over symlink = %v, want ErrUnsafeFile", err)
		}
		if err := st.Delete("linked"); !errors.Is(err, ErrUnsafeFile) {
			t.Fatalf("Delete on symlink = %v, want ErrUnsafeFile", err)
		}
	}

	if _, err := st.ReadCSS("oversized"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadCSS on oversized = %v, want ErrTooLarge", err)
	}
	if _, err := st.ReadCSS("bad-utf8"); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("ReadCSS on bad-utf8 = %v, want ErrInvalidUTF8", err)
	}
	if _, err := st.ReadCSS("empty"); !errors.Is(err, ErrEmptyCSS) {
		t.Fatalf("ReadCSS on empty = %v, want ErrEmptyCSS", err)
	}

	list, err := st.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("List should only include valid regular theme 'good', got %+v", list)
	}
}

func TestStoreSaveWithOptionsConflicts(t *testing.T) {
	st := NewStore(t.TempDir())
	falseVal := false
	trueVal := true

	css1 := ":root { --accent: #111111; }\n"
	css2 := ":root { --accent: #222222; }\n"
	css3 := ":root { --accent: #333333; }\n"

	// Conditional update against nonexistent slug fails with revision_mismatch.
	if _, err := st.SaveWithOptions("slate", css1, SaveOptions{IfRevision: "deadbeef00000000"}); !errors.Is(err, ErrThemeConflict) {
		t.Fatalf("expected ErrThemeConflict for missing slug with IfRevision, got %v", err)
	}

	// Initial create with replace=false succeeds.
	v1, err := st.SaveWithOptions("slate", css1, SaveOptions{Replace: &falseVal})
	if err != nil {
		t.Fatalf("initial create with replace=false: %v", err)
	}

	// Second create with replace=false conflicts and returns existing metadata.
	_, err = st.SaveWithOptions("slate", css2, SaveOptions{Replace: &falseVal})
	var cerr *ConflictError
	if !errors.As(err, &cerr) || !errors.Is(err, ErrThemeConflict) {
		t.Fatalf("expected ConflictError on replace=false, got %v", err)
	}
	if cerr.Reason != "exists" || cerr.Existing == nil || cerr.Existing.Revision != v1.Revision {
		t.Fatalf("unexpected ConflictError details: %+v", cerr)
	}

	// Wrong IfRevision conflicts with revision_mismatch.
	_, err = st.SaveWithOptions("slate", css2, SaveOptions{Replace: &trueVal, IfRevision: "0000000000000000"})
	cerr = nil
	if !errors.As(err, &cerr) || cerr.Reason != "revision_mismatch" || cerr.Existing == nil || cerr.Existing.Revision != v1.Revision {
		t.Fatalf("expected revision_mismatch ConflictError, got %v (%+v)", err, cerr)
	}

	// Matching IfRevision succeeds and updates revision.
	v2, err := st.SaveWithOptions("slate", css2, SaveOptions{IfRevision: v1.Revision})
	if err != nil {
		t.Fatalf("SaveWithOptions with matching IfRevision: %v", err)
	}
	if v2.Revision == v1.Revision {
		t.Fatalf("expected revision to change after content update")
	}

	// Backwards-compatible Save overwrites without options.
	v3, err := st.Save("slate", css3)
	if err != nil || v3.Revision != ContentRevision([]byte(css3)) {
		t.Fatalf("backwards-compatible Save: v3=%+v err=%v", v3, err)
	}
}

func TestParseHeaderTruncatesMultibyteUTF8Cleanly(t *testing.T) {
	longJP := strings.Repeat("あ", 95)
	longDesc := strings.Repeat("音", 230)
	css := "/* @wzyrm-theme\nname: " + longJP + "\nauthor: " + longJP + "\ndescription: " + longDesc + "\n*/\n:root { --accent: #fff; }\n"

	meta := ParseHeader(css)
	for field, val := range map[string]string{
		"name":        meta.Name,
		"author":      meta.Author,
		"description": meta.Description,
	} {
		if !utf8.ValidString(val) || strings.ContainsRune(val, '\ufffd') {
			t.Errorf("%s produced invalid UTF-8: %q", field, val)
		}
	}
	if len([]rune(meta.Name)) != 80 {
		t.Errorf("expected 80 runes in Name, got %d", len([]rune(meta.Name)))
	}
	if len([]rune(meta.Description)) != 200 {
		t.Errorf("expected 200 runes in Description, got %d", len([]rune(meta.Description)))
	}
}
