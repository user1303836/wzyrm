package themes

import (
	"errors"
	"os"
	"path/filepath"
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

	// Reject path traversal, empty CSS, and >512 KB files
	if _, err := st.Save("../escape", `:root{}`); !errors.Is(err, ErrInvalidSlug) {
		t.Fatalf("expected ErrInvalidSlug for path traversal, got %v", err)
	}
	if _, err := st.Save("ok-slug", "   "); !errors.Is(err, ErrEmptyCSS) {
		t.Fatalf("expected ErrEmptyCSS, got %v", err)
	}
	if _, err := st.Save("huge", strings.Repeat("a", MaxCSSBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}

	css := "/* @wzyrm-theme\nname: Warm Tape\nappearance: light\nswatches: #fffcf0, #205ea6\n*/\n:root { --accent: #205ea6; }\n"
	saved, err := st.Save("", css)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.ID != "warm-tape" || saved.CSSURL != "/api/v1/themes/warm-tape.css" || saved.Name != "Warm Tape" {
		t.Fatalf("unexpected saved theme: %+v", saved)
	}

	list, err := st.List()
	if err != nil || len(list) != 1 || list[0].ID != "warm-tape" {
		t.Fatalf("List: list=%+v err=%v", list, err)
	}

	raw, err := st.ReadCSS("warm-tape")
	if err != nil || !strings.Contains(string(raw), "--accent: #205ea6") {
		t.Fatalf("ReadCSS: raw=%q err=%v", string(raw), err)
	}

	if err := st.Delete("warm-tape"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.ReadCSS("warm-tape"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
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
