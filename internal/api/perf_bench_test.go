package api

import (
	"net/http"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func BenchmarkHub(b *testing.B) {
	srv, _ := newTestServer(b)
	h := srv.Handler()
	image := uploadFileItem(b, h, "general", "studio.png", makeTestPNG(b, 3000, 2000), "").Attachments[0]
	srv.media.ProcessAttachment(b.Context(), image.ID)
	for _, endpoint := range []struct{ name, path string }{
		{"Thumbnail", "thumb"}, {"Preview", "preview"},
	} {
		b.Run(endpoint.name, func(b *testing.B) {
			url := "/api/v1/attachments/" + image.ID + "/" + endpoint.path
			warm := doReq(h, http.MethodGet, url, nil, nil)
			if warm.Code != 200 || warm.Body.Len() == 0 || warm.Header().Get("ETag") == "" {
				b.Fatalf("warmup: %d %v", warm.Code, warm.Header())
			}
			b.ReportAllocs()
			for b.Loop() {
				res := doReq(h, http.MethodGet, url, nil, nil)
				if res.Code != 200 || res.Body.Len() != warm.Body.Len() {
					b.Fatal("incomplete rendition")
				}
			}
		})
	}
	b.Run("Broadcast", func(b *testing.B) {
		subs := make([]<-chan model.Event, 8)
		for i := range subs {
			sub := srv.bus.Subscribe([]string{"general"}, 128)
			defer srv.bus.Unsubscribe(sub)
			subs[i] = sub.C
		}
		ev := &model.Event{Seq: 1, Type: "item.created", ChannelID: "general"}
		b.ReportAllocs()
		for b.Loop() {
			srv.bus.Publish(ev)
			for _, c := range subs {
				<-c
			}
		}
	})
}
