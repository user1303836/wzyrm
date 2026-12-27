package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

func takeSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makeTakeWAV(tag string) []byte {
	buf := make([]byte, 64)
	copy(buf[0:4], "RIFF")
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	copy(buf[36:40], "data")
	copy(buf[40:], tag)
	return buf
}

type testWAVSpec struct {
	audioFormat   uint16
	channels      uint16
	sampleRate    uint32
	bitsPerSample uint16
	frameCount    int
	extraBefore   []byte // written as a JUNK chunk between fmt and data
	omitFinalPad  bool
	dataBeforeFmt bool
	danglingBytes int
	trailingAfter int
}

func buildTestWAV(spec testWAVSpec) []byte {
	if spec.audioFormat == 0 {
		spec.audioFormat = 1
	}
	if spec.channels == 0 {
		spec.channels = 2
	}
	if spec.sampleRate == 0 {
		spec.sampleRate = 48000
	}
	if spec.bitsPerSample == 0 {
		spec.bitsPerSample = 16
	}
	if spec.frameCount == 0 {
		spec.frameCount = 480
	}
	blockAlign := spec.channels * (spec.bitsPerSample / 8)
	byteRate := spec.sampleRate * uint32(blockAlign)
	dataSize := spec.frameCount * int(blockAlign)

	var fmtChunk bytes.Buffer
	fmtChunk.WriteString("fmt ")
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint32(16))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, spec.audioFormat)
	_ = binary.Write(&fmtChunk, binary.LittleEndian, spec.channels)
	_ = binary.Write(&fmtChunk, binary.LittleEndian, spec.sampleRate)
	_ = binary.Write(&fmtChunk, binary.LittleEndian, byteRate)
	_ = binary.Write(&fmtChunk, binary.LittleEndian, blockAlign)
	_ = binary.Write(&fmtChunk, binary.LittleEndian, spec.bitsPerSample)

	var junkChunk bytes.Buffer
	if len(spec.extraBefore) > 0 {
		junkChunk.WriteString("JUNK")
		_ = binary.Write(&junkChunk, binary.LittleEndian, uint32(len(spec.extraBefore)))
		junkChunk.Write(spec.extraBefore)
		if len(spec.extraBefore)%2 == 1 {
			junkChunk.WriteByte(0)
		}
	}

	var dataChunk bytes.Buffer
	dataChunk.WriteString("data")
	_ = binary.Write(&dataChunk, binary.LittleEndian, uint32(dataSize))
	dataChunk.Write(make([]byte, dataSize))
	if dataSize%2 == 1 && !spec.omitFinalPad {
		dataChunk.WriteByte(0)
	}

	var body bytes.Buffer
	body.WriteString("WAVE")
	if spec.dataBeforeFmt {
		body.Write(dataChunk.Bytes())
		body.Write(junkChunk.Bytes())
		body.Write(fmtChunk.Bytes())
	} else {
		body.Write(fmtChunk.Bytes())
		body.Write(junkChunk.Bytes())
		body.Write(dataChunk.Bytes())
	}
	if spec.danglingBytes > 0 {
		body.Write(make([]byte, spec.danglingBytes))
	}

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(body.Len()))
	out.Write(body.Bytes())
	if spec.trailingAfter > 0 {
		out.Write(make([]byte, spec.trailingAfter))
	}
	return out.Bytes()
}

func assertNoStore(t *testing.T, recHeader http.Header) {
	t.Helper()
	if got := recHeader.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want %q", got, "private, no-store")
	}
}

func TestTakeLookupHTTPContractValidationAndRow260States(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Strict input validation: invalid hashes, unknown fields, duplicate keys, oversized body, trailing JSON.
	validHash := takeSHA256(makeTakeWAV("valid"))
	badPayloads := []string{
		`{}`,
		`null`,
		`[]`,
		`{"sha256":""}`,
		`{"sha256":"` + strings.ToUpper(validHash) + `"}`,
		`{"sha256":"` + validHash[:63] + `"}`,
		`{"sha256":"` + validHash + `a"}`,
		`{"sha256":"sha256:` + validHash + `"}`,
		`{"sha256":"` + strings.Repeat("g", 64) + `"}`,
		`{"sha256":"` + validHash + `","filename":"lead.wav"}`,
		`{"sha256":"` + validHash + `","path":"/Users/test/lead.wav"}`,
		`{"sha256":"` + validHash + `","bytes":"AQID"}`,
		`{"sha256":"` + validHash + `","channel_id":"general","channel_id":""}`,
		`{"sha256":"` + validHash + `","channel_id":"general","CHANNEL_ID":""}`,
		`{"SHA256":"` + validHash + `"}`,
		`{"sha256":"` + validHash + `","channel_id":"general","\u0063hannel_id":""}`,
		`{"sha256":"` + validHash + `"} {"extra":1}`,
		`{"sha256":"` + validHash + `","channel_id":"` + strings.Repeat("x", 9000) + `"}`,
	}
	for _, raw := range badPayloads {
		rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(raw), map[string]string{"Content-Type": "application/json"})
		assertNoStore(t, rec.Header())
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("payload %q returned %d (%s), want 400", raw[:min(len(raw), 80)], rec.Code, rec.Body.String())
		}
	}

	// 2. 1 post / 3 companions + verify exact JSON contract and zero local path leakage.
	seedWAV := makeTakeWAV("http-seed-1")
	seedHash := takeSHA256(seedWAV)
	editedWAV := append([]byte(nil), seedWAV...)
	for i := 0; i < 24; i++ {
		editedWAV[i] ^= 0xff
	}
	editedHash := takeSHA256(editedWAV)
	dur := int64(3200)

	post1, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Body:      "Session bounce\nkeep the room mics",
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "room.wav", MimeType: "audio/wav", SizeBytes: int64(len(seedWAV)), DurationMs: &dur},
			{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte("c1")), Filename: "overhead-l.wav", MimeType: "audio/wav", SizeBytes: 111},
			{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte("c2")), Filename: "overhead-r.wav", MimeType: "audio/wav", SizeBytes: 222},
			{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte("c3")), Filename: "kick.wav", MimeType: "audio/wav", SizeBytes: 333},
			{Kind: "audio", StorageMode: "linked", LinkedPath: "/Users/secret/private/linked.wav", BlobHash: takeSHA256([]byte("l")), Filename: "linked.wav", SizeBytes: 444},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json; charset=utf-8"})
	assertNoStore(t, rec.Header())
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup returned %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "/Users/secret") || strings.Contains(rec.Body.String(), "linked_path") || strings.Contains(rec.Body.String(), "local_path") {
		t.Fatalf("lookup leaked local/linked path: %s", rec.Body.String())
	}
	var res db.TakeLookupResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Status != db.TakeStatusOK || res.ScopedChannelID != "" || len(res.Posts) != 1 || !res.Capabilities.CanReadContent || !res.Capabilities.CanJumpChannel {
		t.Fatalf("unexpected lookup result: %+v", res)
	}
	if res.Posts[0].ItemID != post1.ID || res.Posts[0].Snippet != "Session bounce keep the room mics" ||
		len(res.Posts[0].Matched) != 1 || res.Posts[0].MatchedCount != 1 || len(res.Posts[0].Companions) != 3 {
		t.Fatalf("unexpected post payload: %+v", res.Posts[0])
	}

	// Verify exact TakeAttachment keys in raw JSON.
	var rawMap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rawMap); err != nil {
		t.Fatal(err)
	}
	rawPosts := rawMap["posts"].([]any)
	rawComp := rawPosts[0].(map[string]any)["companions"].([]any)[0].(map[string]any)
	wantKeys := []string{"id", "item_id", "channel_id", "filename", "mime_type", "size", "sha256", "duration_ms", "sort_order", "audition_eligible"}
	if len(rawComp) != len(wantKeys) {
		t.Fatalf("TakeAttachment keys = %v, want %v", rawComp, wantKeys)
	}
	for _, k := range wantKeys {
		if _, ok := rawComp[k]; !ok {
			t.Fatalf("TakeAttachment missing key %q in %v", k, rawComp)
		}
	}

	// 3. 24-byte RIFF edit -> not_found.
	recMiss := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+editedHash+`"}`), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, recMiss.Header())
	if recMiss.Code != http.StatusOK {
		t.Fatalf("RIFF miss status = %d", recMiss.Code)
	}
	var missRes db.TakeLookupResult
	if err := json.Unmarshal(recMiss.Body.Bytes(), &missRes); err != nil {
		t.Fatal(err)
	}
	if missRes.Status != db.TakeStatusNotFound || len(missRes.Posts) != 0 {
		t.Fatalf("RIFF edit expected not_found, got %+v", missRes)
	}

	// 4. Split save -> no_companions.
	soloHash := takeSHA256(makeTakeWAV("http-split-solo"))
	if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: soloHash, Filename: "solo.wav", MimeType: "audio/wav", SizeBytes: 64},
		},
	}); err != nil {
		t.Fatal(err)
	}
	recSolo := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+soloHash+`"}`), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, recSolo.Header())
	var soloRes db.TakeLookupResult
	if err := json.Unmarshal(recSolo.Body.Bytes(), &soloRes); err != nil {
		t.Fatal(err)
	}
	if recSolo.Code != http.StatusOK || soloRes.Status != db.TakeStatusNoCompanions || len(soloRes.Posts) != 1 || len(soloRes.Posts[0].Companions) != 0 {
		t.Fatalf("split save got %d %+v", recSolo.Code, soloRes)
	}

	// 5. 8 posts x 3 companions -> 24 occurrences preserved, then 9th post -> too_many_posts.
	batchSeed := takeSHA256(makeTakeWAV("http-batch-seed"))
	for i := 0; i < 8; i++ {
		if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
			ChannelID: gen.ID,
			Body:      fmt.Sprintf("post %d", i),
			Attachments: []db.CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: batchSeed, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
				{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte("x1")), Filename: "c1.wav", MimeType: "audio/wav", SizeBytes: 10},
				{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte("x2")), Filename: "c2.wav", MimeType: "audio/wav", SizeBytes: 20},
				{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte("x3")), Filename: "c3.wav", MimeType: "audio/wav", SizeBytes: 30},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	rec8 := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+batchSeed+`"}`), map[string]string{"Content-Type": "application/json"})
	var res8 db.TakeLookupResult
	if err := json.Unmarshal(rec8.Body.Bytes(), &res8); err != nil {
		t.Fatal(err)
	}
	occ := 0
	for _, p := range res8.Posts {
		occ += len(p.Companions)
	}
	if rec8.Code != http.StatusOK || res8.Status != db.TakeStatusOK || len(res8.Posts) != 8 || occ != 24 {
		t.Fatalf("8x3 got %d status=%s posts=%d occ=%d", rec8.Code, res8.Status, len(res8.Posts), occ)
	}

	if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: batchSeed, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
		},
	}); err != nil {
		t.Fatal(err)
	}
	rec9 := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+batchSeed+`"}`), map[string]string{"Content-Type": "application/json"})
	var res9 db.TakeLookupResult
	if err := json.Unmarshal(rec9.Body.Bytes(), &res9); err != nil {
		t.Fatal(err)
	}
	if rec9.Code != http.StatusOK || res9.Status != db.TakeStatusTooManyPosts || len(res9.Posts) != 0 {
		t.Fatalf("9th post got %d %+v", rec9.Code, res9)
	}

	// 6. 17th companion stop -> too_many_companions returns bounded matched post stub with companion_overflow: true (#18).
	heavySeed := takeSHA256(makeTakeWAV("http-heavy-seed"))
	atts := make([]db.CreateAttachmentInput, 0, 18)
	atts = append(atts, db.CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: heavySeed, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64})
	for i := 0; i < 17; i++ {
		atts = append(atts, db.CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: takeSHA256([]byte(fmt.Sprintf("h-%d", i))), Filename: fmt.Sprintf("c-%d.wav", i), MimeType: "audio/wav", SizeBytes: 16})
	}
	heavyItem, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: gen.ID, Body: "heavy take", Attachments: atts})
	if err != nil {
		t.Fatal(err)
	}
	rec17 := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+heavySeed+`"}`), map[string]string{"Content-Type": "application/json"})
	var res17 db.TakeLookupResult
	if err := json.Unmarshal(rec17.Body.Bytes(), &res17); err != nil {
		t.Fatal(err)
	}
	if rec17.Code != http.StatusOK || res17.Status != db.TakeStatusTooManyCompanions || len(res17.Posts) != 1 ||
		res17.Posts[0].ItemID != heavyItem.ID || !res17.Posts[0].CompanionOverflow || len(res17.Posts[0].Matched) != 1 || len(res17.Posts[0].Companions) != 0 {
		t.Fatalf("17th companion got %d %+v", rec17.Code, res17)
	}
}

// Round 1 #11 regression: bounded WAV structural probe computes trustworthy audition_eligible
// AFTER closing the DB tx, rejecting float/96kHz/3ch/misordered/unpadded/dangling/oversize WAVs.
func TestTakeLookupRound1WAVAuditionEligibility(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	putBlob := func(data []byte) (string, int64) {
		t.Helper()
		hash, size, err := srv.store.Store.Put(ctx, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return hash, size
	}

	seedBytes := buildTestWAV(testWAVSpec{channels: 1, sampleRate: 44100, bitsPerSample: 16, frameCount: 100})
	seedHash, seedSize := putBlob(seedBytes)

	type wavCase struct {
		name     string
		mime     string
		data     []byte
		skipPut  bool
		wantElig bool
	}
	cases := []wavCase{
		{"valid-pcm16-44k1.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 44100, bitsPerSample: 16, frameCount: 441}), false, true},
		{"valid-pcm24-48k-junk.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 2, sampleRate: 48000, bitsPerSample: 24, frameCount: 480, extraBefore: []byte{1, 2, 3}}), false, true},
		{"valid-pcm24-mono-odd-padded.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 24, frameCount: 3}), false, true},
		{"valid-exact-10s-max.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 2, sampleRate: 48000, bitsPerSample: 24, frameCount: 480_000}), false, true},
		{"reject-float32.wav", "audio/wav", buildTestWAV(testWAVSpec{audioFormat: 3, channels: 2, sampleRate: 48000, bitsPerSample: 32, frameCount: 100}), false, false},
		{"reject-96khz.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 2, sampleRate: 96000, bitsPerSample: 16, frameCount: 100}), false, false},
		{"reject-3ch.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 3, sampleRate: 48000, bitsPerSample: 16, frameCount: 100}), false, false},
		{"reject-data-before-fmt.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 100, dataBeforeFmt: true}), false, false},
		{"reject-missing-odd-pad.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 24, frameCount: 3, omitFinalPad: true}), false, false},
		{"reject-dangling-riff.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 100, danglingBytes: 7}), false, false},
		{"reject-trailing-after-riff.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 100, trailingAfter: 4}), false, false},
		{"reject-over-10s.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 480_001}), false, false},
		{"reject-missing-blob.wav", "audio/wav", buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 99}), true, false},
		{"reject-text.txt", "text/plain", []byte("plain notes"), false, false},
	}

	atts := make([]db.CreateAttachmentInput, 0, len(cases)+1)
	atts = append(atts, db.CreateAttachmentInput{
		Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: seedSize,
	})
	for _, tc := range cases {
		var hHex string
		var sz int64
		if tc.skipPut {
			hHex = takeSHA256(tc.data)
			sz = int64(len(tc.data))
		} else {
			hHex, sz = putBlob(tc.data)
		}
		atts = append(atts, db.CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: hHex, Filename: tc.name, MimeType: tc.mime, SizeBytes: sz,
		})
	}

	if _, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: gen.ID, Body: "wav probe", Attachments: atts}); err != nil {
		t.Fatal(err)
	}

	rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, rec.Header())
	if rec.Code != http.StatusOK {
		t.Fatalf("wav lookup status = %d: %s", rec.Code, rec.Body.String())
	}
	var res db.TakeLookupResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Status != db.TakeStatusOK || len(res.Posts) != 1 || len(res.Posts[0].Companions) != len(cases) {
		t.Fatalf("unexpected wav lookup result: %+v", res)
	}
	for i, tc := range cases {
		got := res.Posts[0].Companions[i].AuditionEligible
		if got != tc.wantElig {
			t.Errorf("case %q: audition_eligible = %v, want %v", tc.name, got, tc.wantElig)
		}
	}
}

// Round 1 #15 regression: end-to-end scope matrix through lookup -> verify -> /content -> /items/{id} (jump).
func TestTakeRound1CapabilitiesAndRestrictedTokenMatrix(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	seedBytes := buildTestWAV(testWAVSpec{channels: 1, sampleRate: 44100, bitsPerSample: 16, frameCount: 200})
	compBytes := buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 240})
	seedHash, seedSize, err := srv.store.Store.Put(ctx, bytes.NewReader(seedBytes))
	if err != nil {
		t.Fatal(err)
	}
	compHash, compSize, err := srv.store.Store.Put(ctx, bytes.NewReader(compBytes))
	if err != nil {
		t.Fatal(err)
	}

	it, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Body:      "scope matrix post",
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: seedSize},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", MimeType: "audio/wav", SizeBytes: compSize},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	verifyPayload := fmt.Sprintf(`{"seed_sha256":%q,"targets":[{"item_id":%q,"attachment_id":%q,"expected_channel":%q,"expected_hash":%q,"expected_size":%d}]}`,
		seedHash, it.ID, it.Attachments[1].ID, gen.ID, compHash, compSize)

	matrix := []struct {
		name           string
		scopes         []string // nil -> local owner
		wantCanContent bool
		wantCanJump    bool
		wantAudition   bool
		wantVerifyCode int
		wantContent    int
		wantJump       int
	}{
		{"items_read_general_only", []string{"items:read:general"}, false, false, false, http.StatusForbidden, http.StatusForbidden, http.StatusForbidden},
		{"items_read_general_plus_attachments", []string{"items:read:general", "attachments:read"}, true, false, true, http.StatusOK, http.StatusOK, http.StatusForbidden},
		{"items_read_general_plus_channels", []string{"items:read:general", "channels:read"}, false, true, false, http.StatusForbidden, http.StatusForbidden, http.StatusOK},
		{"items_read_general_plus_both", []string{"items:read:general", "attachments:read", "channels:read"}, true, true, true, http.StatusOK, http.StatusOK, http.StatusOK},
		{"channels_read_general_plus_attachments", []string{"channels:read:general", "attachments:read"}, true, false, true, http.StatusOK, http.StatusOK, http.StatusForbidden},
		{"local_owner", nil, true, true, true, http.StatusOK, http.StatusOK, http.StatusOK},
	}

	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			var hdrs map[string]string
			if tc.scopes == nil {
				hdrs = map[string]string{"Content-Type": "application/json"}
			} else {
				hdrs = workspaceHeaders(t, d, tc.scopes...)
			}

			rLookup := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), hdrs)
			assertNoStore(t, rLookup.Header())
			if rLookup.Code != http.StatusOK {
				t.Fatalf("lookup = %d: %s", rLookup.Code, rLookup.Body.String())
			}
			var res db.TakeLookupResult
			if err := json.Unmarshal(rLookup.Body.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
			if res.Capabilities.CanReadContent != tc.wantCanContent || res.Capabilities.CanJumpChannel != tc.wantCanJump {
				t.Fatalf("capabilities = %+v, want content=%v jump=%v", res.Capabilities, tc.wantCanContent, tc.wantCanJump)
			}
			if len(res.Posts) != 1 || len(res.Posts[0].Companions) != 1 || res.Posts[0].Companions[0].AuditionEligible != tc.wantAudition {
				t.Fatalf("audition_eligible = %v, want %v", res.Posts[0].Companions[0].AuditionEligible, tc.wantAudition)
			}

			rVerify := doReq(h, http.MethodPost, "/api/v1/take/verify", strings.NewReader(verifyPayload), hdrs)
			assertNoStore(t, rVerify.Header())
			if rVerify.Code != tc.wantVerifyCode {
				t.Fatalf("verify = %d (%s), want %d", rVerify.Code, rVerify.Body.String(), tc.wantVerifyCode)
			}

			rContent := doReq(h, http.MethodGet, "/api/v1/attachments/"+it.Attachments[1].ID+"/content", nil, hdrs)
			if rContent.Code != tc.wantContent {
				t.Fatalf("content = %d, want %d", rContent.Code, tc.wantContent)
			}

			rJump := doReq(h, http.MethodGet, "/api/v1/items/"+it.ID, nil, hdrs)
			if rJump.Code != tc.wantJump {
				t.Fatalf("jump /items/{id} = %d, want %d", rJump.Code, tc.wantJump)
			}
		})
	}
}

// Round 1 #20 regression: strict Content-Type (415), duplicate JSON keys (400), and early 401/403 no-store.
func TestTakeRound1StrictContentTypeDupKeysAndEarlyNoStore(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	validHash := takeSHA256(makeTakeWAV("strict-ct"))
	lookupBody := `{"sha256":"` + validHash + `"}`
	verifyBody := `{"seed_sha256":"` + validHash + `","targets":[{"item_id":"i1","attachment_id":"a1"}]}`

	// 1. Missing or non-JSON Content-Type -> 415 with Cache-Control: private, no-store.
	for _, endpoint := range []struct {
		path string
		body string
	}{
		{"/api/v1/take/lookup", lookupBody},
		{"/api/v1/take/verify", verifyBody},
	} {
		for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data"} {
			hdrs := map[string]string{}
			if ct != "" {
				hdrs["Content-Type"] = ct
			}
			rec := doReq(h, http.MethodPost, endpoint.path, strings.NewReader(endpoint.body), hdrs)
			assertNoStore(t, rec.Header())
			if rec.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("%s Content-Type=%q returned %d, want 415", endpoint.path, ct, rec.Code)
			}
		}

		// 2. Early 403 (untrusted Origin) carries Cache-Control: private, no-store BEFORE auth/handler.
		recOrigin := doReq(h, http.MethodPost, endpoint.path, strings.NewReader(endpoint.body), map[string]string{
			"Content-Type": "application/json",
			"Origin":       "https://evil.example",
		})
		assertNoStore(t, recOrigin.Header())
		if recOrigin.Code != http.StatusForbidden {
			t.Fatalf("%s untrusted origin returned %d, want 403", endpoint.path, recOrigin.Code)
		}

		// 3. Early 401 (bad bearer token AND remote unauthenticated) carries Cache-Control: private, no-store.
		recBadTok := doReq(h, http.MethodPost, endpoint.path, strings.NewReader(endpoint.body), map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer wzyrm_invalid_token_value",
		})
		assertNoStore(t, recBadTok.Header())
		if recBadTok.Code != http.StatusUnauthorized {
			t.Fatalf("%s bad token returned %d, want 401", endpoint.path, recBadTok.Code)
		}

		reqRemote := httptest.NewRequest(http.MethodPost, endpoint.path, strings.NewReader(endpoint.body))
		reqRemote.RemoteAddr = "198.51.100.10:44444"
		reqRemote.Host = "127.0.0.1:7433"
		reqRemote.Header.Set("Content-Type", "application/json")
		recRemote := httptest.NewRecorder()
		h.ServeHTTP(recRemote, reqRemote)
		assertNoStore(t, recRemote.Header())
		if recRemote.Code != http.StatusUnauthorized {
			t.Fatalf("%s remote unauth returned %d, want 401", endpoint.path, recRemote.Code)
		}
	}

	// 4. Duplicate keys (including case-folded keys) inside nested verify targets -> 400.
	for _, dupVerify := range []string{
		`{"seed_sha256":"` + validHash + `","targets":[{"item_id":"i1","attachment_id":"a1","expected_channel":"general","expected_channel":""}]}`,
		`{"seed_sha256":"` + validHash + `","targets":[{"item_id":"i1","attachment_id":"a1","expected_channel":"general","EXPECTED_CHANNEL":""}]}`,
		`{"seed_sha256":"` + validHash + `","SEED_SHA256":"` + validHash + `","targets":[{"item_id":"i1","attachment_id":"a1"}]}`,
	} {
		recDup := doReq(h, http.MethodPost, "/api/v1/take/verify", strings.NewReader(dupVerify), map[string]string{"Content-Type": "application/json"})
		assertNoStore(t, recDup.Header())
		if recDup.Code != http.StatusBadRequest {
			t.Fatalf("duplicate/case-folded verify key %s returned %d, want 400", dupVerify, recDup.Code)
		}
	}

	// 5. Revoked token early 401 also carries Cache-Control: private, no-store.
	tokPlain, tok, err := d.CreateAPIToken(ctx, "rev-check", []string{"*"}, "agent:rev")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RevokeAPIToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	recRev := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(lookupBody), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + tokPlain,
	})
	assertNoStore(t, recRev.Header())
	if recRev.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token returned %d, want 401", recRev.Code)
	}
}

func TestTakeLookupHTTPScopeAuthExpiryAndRevocation(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := takeSHA256(makeTakeWAV("http-scope-seed"))
	compHash := takeSHA256([]byte("http-scope-comp"))

	for i := 0; i < 10; i++ {
		if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
			ChannelID: notes.ID,
			Body:      fmt.Sprintf("notes %d", i),
			Attachments: []db.CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().UTC().Add(-time.Second)
	if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Body:      "expired unpinned",
		ExpiresAt: &past,
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "exp.wav", SizeBytes: 64},
		},
	}); err != nil {
		t.Fatal(err)
	}
	pinnedItem, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Body:      "pinned expired",
		ExpiresAt: &past,
		Pinned:    true,
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "pin.wav", SizeBytes: 64},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	tokGenPlain, tokGen, err := d.CreateAPIToken(ctx, "gen-only", []string{"items:read:general"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}
	genHdr := map[string]string{"Authorization": "Bearer " + tokGenPlain, "Content-Type": "application/json"}
	rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), genHdr)
	assertNoStore(t, rec.Header())
	var res db.TakeLookupResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || res.Status != db.TakeStatusOK || len(res.Posts) != 1 || res.Posts[0].ItemID != pinnedItem.ID {
		t.Fatalf("restricted lookup got %d %+v", rec.Code, res)
	}

	for _, chRef := range []string{"notes", notes.ID, "nonexistent-channel"} {
		r := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`","channel_id":"`+chRef+`"}`), genHdr)
		assertNoStore(t, r.Header())
		if r.Code != http.StatusForbidden {
			t.Fatalf("restricted channel %q returned %d, want 403", chRef, r.Code)
		}
	}
	rMissing := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`","channel_id":"nonexistent-channel"}`), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, rMissing.Header())
	if rMissing.Code != http.StatusNotFound {
		t.Fatalf("owner missing channel returned %d, want 404", rMissing.Code)
	}
	rChanOnly := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), workspaceHeaders(t, d, "channels:read"))
	assertNoStore(t, rChanOnly.Header())
	if rChanOnly.Code != http.StatusForbidden {
		t.Fatalf("channels:read alone returned %d, want 403", rChanOnly.Code)
	}

	if err := d.RevokeAPIToken(ctx, tokGen.ID); err != nil {
		t.Fatal(err)
	}
	rRevTok := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), genHdr)
	assertNoStore(t, rRevTok.Header())
	if rRevTok.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token returned %d, want 401", rRevTok.Code)
	}

	pairToken, devSess, err := d.CreatePairingSession(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.RequestPairing(ctx, pairToken, "Studio", "desktop", "darwin"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ApprovePairingSession(ctx, devSess.ID); err != nil {
		t.Fatal(err)
	}
	_, dev, devSecret, err := d.ClaimPairingSession(ctx, devSess.ID, pairToken)
	if err != nil {
		t.Fatal(err)
	}
	devHdr := map[string]string{"Authorization": "Bearer " + devSecret, "Content-Type": "application/json"}
	rDevOK := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`","channel_id":"`+gen.Slug+`"}`), devHdr)
	assertNoStore(t, rDevOK.Header())
	if rDevOK.Code != http.StatusOK {
		t.Fatalf("active device lookup returned %d: %s", rDevOK.Code, rDevOK.Body.String())
	}
	verifyBody := fmt.Sprintf(`{"seed_sha256":%q,"targets":[{"item_id":%q,"attachment_id":%q,"expected_channel":%q}]}`,
		seedHash, pinnedItem.ID, pinnedItem.Attachments[1].ID, gen.ID)
	rDevVerifyOK := doReq(h, http.MethodPost, "/api/v1/take/verify", strings.NewReader(verifyBody), devHdr)
	assertNoStore(t, rDevVerifyOK.Header())
	if rDevVerifyOK.Code != http.StatusOK {
		t.Fatalf("active device verify returned %d: %s", rDevVerifyOK.Code, rDevVerifyOK.Body.String())
	}
	if _, err := d.RevokeDevice(ctx, dev.ID); err != nil {
		t.Fatal(err)
	}
	rDevRev := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), devHdr)
	assertNoStore(t, rDevRev.Header())
	if rDevRev.Code != http.StatusUnauthorized {
		t.Fatalf("revoked device lookup returned %d, want 401", rDevRev.Code)
	}
	rDevVerifyRev := doReq(h, http.MethodPost, "/api/v1/take/verify", strings.NewReader(verifyBody), devHdr)
	assertNoStore(t, rDevVerifyRev.Header())
	if rDevVerifyRev.Code != http.StatusUnauthorized {
		t.Fatalf("revoked device verify returned %d, want 401", rDevVerifyRev.Code)
	}
}

func TestTakeVerifyHTTPFailClosedAndSeedRemoved(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := takeSHA256(makeTakeWAV("http-verify-seed"))
	compHash := takeSHA256([]byte("http-verify-comp"))
	it, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: gen.ID,
		Body:      "verify item",
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", MimeType: "audio/wav", SizeBytes: 256},
			{Kind: "audio", StorageMode: "linked", LinkedPath: "/tmp/ext.wav", BlobHash: compHash, Filename: "ext.wav", SizeBytes: 256},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "slice.wav", SizeBytes: 256, Metadata: map[string]any{"virtual": "1"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: notes.ID,
		Body:      "secret",
		Attachments: []db.CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "secret.wav", SizeBytes: 256},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	doVerifyRaw := func(body any, headers map[string]string) (int, map[string]any) {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if headers == nil {
			headers = map[string]string{"Content-Type": "application/json"}
		}
		rec := doReq(h, http.MethodPost, "/api/v1/take/verify", bytes.NewReader(b), headers)
		assertNoStore(t, rec.Header())
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	size256 := int64(256)
	// 1. Valid verify accepting BOTH channel_id and channel_slug (and duplicate legitimate companion).
	code, body := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets": []db.TakeVerifyTarget{
			{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: gen.ID, ExpectedHash: compHash, ExpectedSize: &size256},
			{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: gen.Slug, ExpectedHash: compHash, ExpectedSize: &size256},
		},
	}, nil)
	if code != http.StatusOK || body["ok"] != true || body["verified_count"] != float64(2) {
		t.Fatalf("valid verify got %d %v", code, body)
	}

	// 2. Bad inputs -> 400.
	neg := int64(-1)
	tooMany := make([]db.TakeVerifyTarget, 65)
	for i := range tooMany {
		tooMany[i] = db.TakeVerifyTarget{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}
	}
	for _, bad := range []any{
		map[string]any{"seed_sha256": "bad", "targets": []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}}},
		map[string]any{"seed_sha256": seedHash, "targets": []db.TakeVerifyTarget{}},
		map[string]any{"seed_sha256": seedHash, "targets": tooMany},
		map[string]any{"seed_sha256": seedHash, "targets": []db.TakeVerifyTarget{{ItemID: "", AttachmentID: it.Attachments[1].ID}}},
		map[string]any{"seed_sha256": seedHash, "targets": []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedHash: "UPPER"}}},
		map[string]any{"seed_sha256": seedHash, "targets": []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedSize: &neg}}},
		map[string]any{"seed_sha256": seedHash, "targets": []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}}, "extra": true},
	} {
		if c, _ := doVerifyRaw(bad, nil); c != http.StatusBadRequest {
			t.Fatalf("bad payload %+v returned %d, want 400", bad, c)
		}
	}
	big := `{"seed_sha256":"` + seedHash + `","targets":[{"item_id":"` + strings.Repeat("a", 70000) + `","attachment_id":"x"}]}`
	recBig := doReq(h, http.MethodPost, "/api/v1/take/verify", strings.NewReader(big), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, recBig.Header())
	if recBig.Code != http.StatusBadRequest {
		t.Fatalf("oversized verify body returned %d, want 400", recBig.Code)
	}

	// 3. Self-target, hash changed, channel changed, linked, virtual ("1") -> fail closed.
	if c, b := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[0].ID}},
	}, nil); c != http.StatusConflict || b["code"] != "self_target" {
		t.Fatalf("self target returned %d %v, want 409 self_target", c, b)
	}
	if c, _ := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedHash: takeSHA256([]byte("tampered"))}},
	}, nil); c != http.StatusNotFound {
		t.Fatalf("hash mismatch returned %d, want 404", c)
	}
	if c, b := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: notes.ID}},
	}, nil); c != http.StatusConflict || b["code"] != "target_changed" {
		t.Fatalf("channel mismatch returned %d %v, want 409 target_changed", c, b)
	}
	if c, _ := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[2].ID}},
	}, nil); c != http.StatusNotFound {
		t.Fatalf("linked target returned %d, want 404", c)
	}
	if c, b := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[3].ID}},
	}, nil); c != http.StatusConflict || b["code"] != "virtual_target" {
		t.Fatalf("virtual target returned %d %v, want 409 virtual_target", c, b)
	}

	// 4. Unauthorized post (with no seed) probed by restricted token -> opaque 403 (zero seed_removed leak).
	cUnauth, bUnauth := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: secret.ID, AttachmentID: secret.Attachments[0].ID}},
	}, workspaceHeaders(t, d, "items:read:general", "attachments:read"))
	if cUnauth != http.StatusForbidden || bUnauth["code"] != nil {
		t.Fatalf("unauthorized target returned %d %v, want opaque 403", cUnauth, bUnauth)
	}

	// 5. Remove seed attachment from post -> 409 { "error": "...", "code": "seed_removed" }.
	if _, _, err := d.DeleteAttachment(ctx, it.Attachments[0].ID, "me"); err != nil {
		t.Fatal(err)
	}
	cSeed, bSeed := doVerifyRaw(map[string]any{
		"seed_sha256": seedHash,
		"targets":     []db.TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: gen.ID, ExpectedHash: compHash, ExpectedSize: &size256}},
	}, nil)
	if cSeed != http.StatusConflict || bSeed["code"] != "seed_removed" || bSeed["error"] == "" {
		t.Fatalf("seed removed returned %d %v, want 409 code=seed_removed", cSeed, bSeed)
	}
}

// Round 2 F10 HTTP regression: 65 identical seed copies + 1 companion returns bounded matched (16)
// + matched_count (65) and verifies cleanly over HTTP.
func TestTakeRound2F10HTTPMatchedCapAndCount(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	seedHash := takeSHA256(makeTakeWAV("http-f10-seed"))
	compHash := takeSHA256([]byte("http-f10-comp"))

	atts := make([]db.CreateAttachmentInput, 0, 66)
	for i := 0; i < 65; i++ {
		atts = append(atts, db.CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: seedHash,
			Filename: fmt.Sprintf("copy-%02d.wav", i), MimeType: "audio/wav", SizeBytes: 64,
		})
	}
	atts = append(atts, db.CreateAttachmentInput{
		Kind: "audio", StorageMode: "managed", BlobHash: compHash,
		Filename: "companion.wav", MimeType: "audio/wav", SizeBytes: 512,
	})
	it, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: gen.ID, Body: "65 seeds", Attachments: atts})
	if err != nil {
		t.Fatal(err)
	}

	rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, rec.Header())
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup = %d: %s", rec.Code, rec.Body.String())
	}
	var res db.TakeLookupResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Status != db.TakeStatusOK || len(res.Posts) != 1 || len(res.Posts[0].Matched) != db.TakeMaxMatchedPerPost ||
		res.Posts[0].MatchedCount != 65 || len(res.Posts[0].Companions) != 1 || res.Posts[0].Companions[0].SortOrder != 65 {
		t.Fatalf("unexpected 65-seed HTTP lookup result: %+v", res)
	}

	verifyBody := fmt.Sprintf(`{"seed_sha256":%q,"targets":[{"item_id":%q,"attachment_id":%q,"expected_channel":%q,"expected_hash":%q,"expected_size":512}]}`,
		seedHash, it.ID, res.Posts[0].Companions[0].ID, gen.ID, compHash)
	recV := doReq(h, http.MethodPost, "/api/v1/take/verify", strings.NewReader(verifyBody), map[string]string{"Content-Type": "application/json"})
	assertNoStore(t, recV.Header())
	if recV.Code != http.StatusOK {
		t.Fatalf("verify after 65 seeds = %d: %s", recV.Code, recV.Body.String())
	}
}

type coldWAVBlobStore struct {
	storage.BlobStore
	mu               sync.Mutex
	blobs            map[string][]byte
	delay            time.Duration
	failOpen         atomic.Bool
	statUnsupported  atomic.Bool
	statCount        atomic.Int64
	openCount        atomic.Int64
	opensAfterCancel atomic.Int64
	bytesTransferred atomic.Int64
}

func (c *coldWAVBlobStore) BackendName() string { return "s3" }

func (c *coldWAVBlobStore) LocalPath(hash string) (string, bool) { return "", false }

func (c *coldWAVBlobStore) Stat(ctx context.Context, hash string) (int64, error) {
	if ctx.Err() != nil {
		c.opensAfterCancel.Add(1)
		return 0, ctx.Err()
	}
	c.statCount.Add(1)
	if c.statUnsupported.Load() {
		return 0, errors.New("HEAD unsupported")
	}
	if c.failOpen.Load() {
		return 0, storage.ErrBlobNotFound
	}
	c.mu.Lock()
	data, ok := c.blobs[hash]
	c.mu.Unlock()
	if !ok {
		return 0, storage.ErrBlobNotFound
	}
	return int64(len(data)), nil
}

func (c *coldWAVBlobStore) Open(ctx context.Context, hash string) (storage.ReadSeekCloser, int64, error) {
	if ctx.Err() != nil {
		c.opensAfterCancel.Add(1)
		return nil, 0, ctx.Err()
	}
	c.openCount.Add(1)
	if c.delay > 0 {
		timer := time.NewTimer(c.delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, 0, ctx.Err()
		case <-timer.C:
		}
	}
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if c.failOpen.Load() {
		return nil, 0, storage.ErrBlobNotFound
	}
	c.mu.Lock()
	data, ok := c.blobs[hash]
	c.mu.Unlock()
	if !ok {
		return nil, 0, storage.ErrBlobNotFound
	}
	// Cold remote store downloads the full object on Open (matching S3Store.Open).
	c.bytesTransferred.Add(int64(len(data)))
	return &bytesReadSeekCloser{Reader: bytes.NewReader(data)}, int64(len(data)), nil
}

type bytesReadSeekCloser struct {
	*bytes.Reader
}

func (b *bytesReadSeekCloser) Close() error { return nil }

// Round 2 F13 regression: cold-store WAV eligibility is strictly bounded by deadline & cold byte cap,
// stops immediately on cancellation (0 opens after cancel), and caches immutable (sha256, size) results.
func TestTakeRound2F13ColdStoreBudgetCancellationAndCache(t *testing.T) {
	t.Run("cold_85ms_128_wavs_returns_promptly_under_budget", func(t *testing.T) {
		srv, d := newTestServer(t)
		h := srv.Handler()
		ctx := t.Context()

		gen, err := d.GetChannel(ctx, "general")
		if err != nil {
			t.Fatal(err)
		}

		cold := &coldWAVBlobStore{
			BlobStore: srv.store.Store,
			blobs:     make(map[string][]byte, 128),
			delay:     85 * time.Millisecond,
		}
		srv.store.Store = cold

		seedHash := takeSHA256(makeTakeWAV("f13-cold-seed"))
		totalDatasetBytes := int64(0)
		for p := 0; p < 8; p++ {
			atts := make([]db.CreateAttachmentInput, 0, 17)
			atts = append(atts, db.CreateAttachmentInput{
				Kind: "audio", StorageMode: "managed", BlobHash: seedHash,
				Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64,
			})
			for c := 0; c < 16; c++ {
				// ~23 KiB unique canonical WAV per companion (matching Round 2 F13 fixture size).
				wav := buildTestWAV(testWAVSpec{
					channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 11500,
					extraBefore: []byte(fmt.Sprintf("p%02d-c%02d", p, c)),
				})
				hHex := takeSHA256(wav)
				cold.blobs[hHex] = wav
				totalDatasetBytes += int64(len(wav))
				atts = append(atts, db.CreateAttachmentInput{
					Kind: "audio", StorageMode: "managed", BlobHash: hHex,
					Filename: fmt.Sprintf("stem-%02d-%02d.wav", p, c), MimeType: "audio/wav", SizeBytes: int64(len(wav)),
				})
			}
			if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
				ChannelID: gen.ID, Body: fmt.Sprintf("cold post %d", p), Attachments: atts,
			}); err != nil {
				t.Fatal(err)
			}
		}

		start := time.Now()
		rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
		elapsed := time.Since(start)
		assertNoStore(t, rec.Header())

		if rec.Code != http.StatusOK {
			t.Fatalf("cold lookup = %d: %s", rec.Code, rec.Body.String())
		}
		if elapsed >= 2500*time.Millisecond {
			t.Fatalf("cold 128-WAV lookup took %v, want < 2.5s (bounded by 1.5s probe budget)", elapsed)
		}
		var res db.TakeLookupResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Status != db.TakeStatusOK || len(res.Posts) != 8 {
			t.Fatalf("cold lookup result = status:%s posts:%d", res.Status, len(res.Posts))
		}
		confirmed := 0
		for _, p := range res.Posts {
			for _, c := range p.Companions {
				if c.AuditionEligible {
					confirmed++
				}
			}
		}
		if confirmed == 0 {
			t.Fatalf("expected at least some WAV companions confirmed within 1.5s budget, got 0")
		}
		if opens := cold.openCount.Load(); opens >= 128 {
			t.Fatalf("cold lookup opened all %d objects instead of bounding within budget", opens)
		}
		if xfer := cold.bytesTransferred.Load(); xfer >= totalDatasetBytes {
			t.Fatalf("cold lookup transferred %d bytes (entire %d byte dataset)", xfer, totalDatasetBytes)
		}
	})

	t.Run("cancellation_stops_with_zero_opens_after_cancel", func(t *testing.T) {
		srv, d := newTestServer(t)
		h := srv.Handler()
		ctx := t.Context()

		gen, err := d.GetChannel(ctx, "general")
		if err != nil {
			t.Fatal(err)
		}

		cold := &coldWAVBlobStore{
			BlobStore: srv.store.Store,
			blobs:     make(map[string][]byte, 64),
			delay:     20 * time.Millisecond,
		}
		srv.store.Store = cold

		seedHash := takeSHA256(makeTakeWAV("f13-cancel-seed"))
		for p := 0; p < 4; p++ {
			atts := make([]db.CreateAttachmentInput, 0, 17)
			atts = append(atts, db.CreateAttachmentInput{
				Kind: "audio", StorageMode: "managed", BlobHash: seedHash,
				Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64,
			})
			for c := 0; c < 16; c++ {
				wav := buildTestWAV(testWAVSpec{
					channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 480,
					extraBefore: []byte(fmt.Sprintf("cancel-%d-%d", p, c)),
				})
				hHex := takeSHA256(wav)
				cold.blobs[hHex] = wav
				atts = append(atts, db.CreateAttachmentInput{
					Kind: "audio", StorageMode: "managed", BlobHash: hHex,
					Filename: fmt.Sprintf("c-%d-%d.wav", p, c), MimeType: "audio/wav", SizeBytes: int64(len(wav)),
				})
			}
			if _, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: gen.ID, Attachments: atts}); err != nil {
				t.Fatal(err)
			}
		}

		reqCtx, cancel := context.WithTimeout(ctx, 65*time.Millisecond)
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`)).WithContext(reqCtx)
		req.RemoteAddr = "127.0.0.1:55555"
		req.Host = "localhost"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("take lookup = %d, want 200", rec.Code)
		}
		if after := cold.opensAfterCancel.Load(); after != 0 {
			t.Fatalf("issued %d Open calls after context cancellation, want 0", after)
		}
		if opens := cold.openCount.Load(); opens >= 64 {
			t.Fatalf("opened %d/64 objects despite 65ms deadline", opens)
		}
	})

	t.Run("cache_hits_reuse_results_and_never_cache_transient_errors", func(t *testing.T) {
		srv, d := newTestServer(t)
		h := srv.Handler()
		ctx := t.Context()

		gen, err := d.GetChannel(ctx, "general")
		if err != nil {
			t.Fatal(err)
		}

		cold := &coldWAVBlobStore{
			BlobStore: srv.store.Store,
			blobs:     make(map[string][]byte, 4),
		}
		srv.store.Store = cold

		seedHash := takeSHA256(makeTakeWAV("f13-cache-seed"))
		atts := make([]db.CreateAttachmentInput, 0, 5)
		atts = append(atts, db.CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: seedHash,
			Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64,
		})
		for c := 0; c < 4; c++ {
			wav := buildTestWAV(testWAVSpec{
				channels: 1, sampleRate: 44100, bitsPerSample: 16, frameCount: 441,
				extraBefore: []byte(fmt.Sprintf("cache-%d", c)),
			})
			hHex := takeSHA256(wav)
			cold.blobs[hHex] = wav
			atts = append(atts, db.CreateAttachmentInput{
				Kind: "audio", StorageMode: "managed", BlobHash: hHex,
				Filename: fmt.Sprintf("cached-%d.wav", c), MimeType: "audio/wav", SizeBytes: int64(len(wav)),
			})
		}
		if _, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: gen.ID, Attachments: atts}); err != nil {
			t.Fatal(err)
		}

		// 1. Transient outage -> audition_eligible=false, NOT cached.
		cold.failOpen.Store(true)
		recFail := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
		var resFail db.TakeLookupResult
		if err := json.Unmarshal(recFail.Body.Bytes(), &resFail); err != nil {
			t.Fatal(err)
		}
		for _, c := range resFail.Posts[0].Companions {
			if c.AuditionEligible {
				t.Fatalf("expected false during outage, got true for %s", c.Filename)
			}
		}

		// 2. Store recovers -> probes once (4 opens), confirms true and caches.
		cold.failOpen.Store(false)
		cold.openCount.Store(0)
		cold.bytesTransferred.Store(0)
		recWarm := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
		var resWarm db.TakeLookupResult
		if err := json.Unmarshal(recWarm.Body.Bytes(), &resWarm); err != nil {
			t.Fatal(err)
		}
		if cold.openCount.Load() != 4 {
			t.Fatalf("first live lookup opens = %d, want 4", cold.openCount.Load())
		}
		for _, c := range resWarm.Posts[0].Companions {
			if !c.AuditionEligible {
				t.Fatalf("expected true after recovery for %s", c.Filename)
			}
		}

		// 3. Repeated lookup hits LRU cache: 0 further opens, 0 bytes transferred, still all true!
		recHit := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
		var resHit db.TakeLookupResult
		if err := json.Unmarshal(recHit.Body.Bytes(), &resHit); err != nil {
			t.Fatal(err)
		}
		if cold.openCount.Load() != 4 {
			t.Fatalf("cached lookup triggered extra opens: total=%d, want 4", cold.openCount.Load())
		}
		for _, c := range resHit.Posts[0].Companions {
			if !c.AuditionEligible {
				t.Fatalf("cached lookup lost audition_eligible for %s", c.Filename)
			}
		}
	})

	t.Run("inconsistent_db_size_blocks_cold_transfer_and_bounds_reads", func(t *testing.T) {
		srv, d := newTestServer(t)
		h := srv.Handler()
		ctx := t.Context()

		gen, err := d.GetChannel(ctx, "general")
		if err != nil {
			t.Fatal(err)
		}

		cold := &coldWAVBlobStore{
			BlobStore: srv.store.Store,
			blobs:     make(map[string][]byte, 6),
		}
		srv.store.Store = cold

		seedHash := takeSHA256(makeTakeWAV("f13-mismatch-seed"))
		atts := make([]db.CreateAttachmentInput, 0, 7)
		atts = append(atts, db.CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: seedHash,
			Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64,
		})
		for c := 0; c < 6; c++ {
			// Real 960,044-byte WAVs deliberately recorded in DB as 700 bytes each (Round 3 F13 reproducer).
			wav := buildTestWAV(testWAVSpec{
				channels: 2, sampleRate: 48000, bitsPerSample: 24, frameCount: 160_000,
				extraBefore: []byte(fmt.Sprintf("mismatch-%d", c)),
			})
			hHex := takeSHA256(wav)
			cold.blobs[hHex] = wav
			atts = append(atts, db.CreateAttachmentInput{
				Kind: "audio", StorageMode: "managed", BlobHash: hHex,
				Filename: fmt.Sprintf("mis-%d.wav", c), MimeType: "audio/wav", SizeBytes: 700,
			})
		}
		if _, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: gen.ID, Body: "db size mismatch", Attachments: atts}); err != nil {
			t.Fatal(err)
		}

		// 1. With Stat (S3 HEAD): 0 Open calls and 0 body bytes transferred!
		rec := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
		assertNoStore(t, rec.Header())
		if rec.Code != http.StatusOK {
			t.Fatalf("mismatch lookup = %d: %s", rec.Code, rec.Body.String())
		}
		var res db.TakeLookupResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Posts) != 1 || len(res.Posts[0].Companions) != 6 {
			t.Fatalf("unexpected mismatch result: %+v", res)
		}
		for _, c := range res.Posts[0].Companions {
			if c.AuditionEligible {
				t.Fatalf("expected audition_eligible=false for inconsistent DB size on %s", c.Filename)
			}
		}
		if opens := cold.openCount.Load(); opens != 0 {
			t.Fatalf("Stat preflight should block Open on mismatched DB size, got %d opens", opens)
		}
		if xfer := cold.bytesTransferred.Load(); xfer != 0 {
			t.Fatalf("Stat preflight should transfer 0 bytes on mismatched DB size, got %d", xfer)
		}

		// 2. Even if Stat is unsupported, actual Open size is charged against coldBytesBudget and boundedReader caps reads.
		cold.statUnsupported.Store(true)
		cold.openCount.Store(0)
		cold.bytesTransferred.Store(0)
		recFallback := doReq(h, http.MethodPost, "/api/v1/take/lookup", strings.NewReader(`{"sha256":"`+seedHash+`"}`), map[string]string{"Content-Type": "application/json"})
		assertNoStore(t, recFallback.Header())
		if recFallback.Code != http.StatusOK {
			t.Fatalf("fallback mismatch lookup = %d", recFallback.Code)
		}
		var resFB db.TakeLookupResult
		if err := json.Unmarshal(recFallback.Body.Bytes(), &resFB); err != nil {
			t.Fatal(err)
		}
		for _, c := range resFB.Posts[0].Companions {
			if c.AuditionEligible {
				t.Fatalf("expected audition_eligible=false in fallback mismatch for %s", c.Filename)
			}
		}
		// Hard reader byte cap check: boundedWAVReadSeeker refuses to read beyond maxBytes.
		validWAV := buildTestWAV(testWAVSpec{channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 480})
		tinyCap := &boundedWAVReadSeeker{rs: bytes.NewReader(validWAV), maxBytes: 16}
		if inspectCanonicalWAVStructure(ctx, tinyCap, int64(len(validWAV))) {
			t.Fatal("expected boundedWAVReadSeeker with 16-byte cap to reject WAV")
		}
		if tinyCap.read > 16 {
			t.Fatalf("boundedWAVReadSeeker read %d bytes, exceeding 16-byte cap", tinyCap.read)
		}
	})
}
