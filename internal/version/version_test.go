package version

import "testing"

func TestVersionFormatting(t *testing.T) {
	origV, origC, origD := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = origV, origC, origD })

	Version, Commit, Date = "v1.2.3", "", ""
	if got := Normalized(); got != "1.2.3" {
		t.Fatalf("Normalized() = %q, want 1.2.3", got)
	}
	if got := String("wzyrmd"); got != "wzyrmd v1.2.3" {
		t.Fatalf("String() = %q, want 'wzyrmd v1.2.3'", got)
	}

	Version, Commit, Date = "1.2.3", "abc1234", "2026-12-13T18:00:00Z"
	if got := String("wzyrm"); got != "wzyrm v1.2.3 (abc1234, 2026-12-13T18:00:00Z)" {
		t.Fatalf("String() with meta = %q", got)
	}
}
