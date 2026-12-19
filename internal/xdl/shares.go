package xdl

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"golang.org/x/net/html"
)

func sharedFile(_ *Worker, _ context.Context, l MediaLink, _ int64) (sourcePost, error) {
	u, _ := url.Parse(l.CanonicalURL)
	file := remoteFile{URL: l.CanonicalURL, Filename: path.Base(u.Path), Shared: true}
	if l.Platform == "gdrive" {
		params := u.Query()
		params.Set("id", l.ItemID)
		params.Set("export", "download")
		file = remoteFile{URL: "https://drive.google.com/uc?" + params.Encode(), Shared: true, DriveID: l.ItemID}
	}
	return sourcePost{Files: []remoteFile{file}}, nil
}

func driveEndpoint(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && (u.Host == "drive.google.com" && u.Path == "/uc" || u.Host == "drive.usercontent.google.com" && u.Path == "/download")
}

// A warning page may offer one confirmation for the same public file.
// Never follow arbitrary actions, transfer credentials, or submit a login form.
func driveConfirmation(resp *http.Response, id string) (string, error) {
	base := resp.Request.URL
	if !driveEndpoint(base) {
		return "", errPrivateSource
	}
	doc, err := html.Parse(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", err
	}
	for n := range doc.Descendants() {
		var target string
		switch {
		case n.Data == "form" && attr(n, "id") == "download-form":
			target = attr(n, "action")
		case n.Data == "a" && attr(n, "id") == "uc-download-link":
			target = attr(n, "href")
		default:
			continue
		}
		u, err := base.Parse(target)
		if err != nil || !driveEndpoint(u) {
			return "", errBlockedURL
		}
		values := u.Query()
		for child := range n.Descendants() {
			if child.Data == "input" && attr(child, "type") == "hidden" {
				values.Set(attr(child, "name"), attr(child, "value"))
			}
		}
		if values.Get("id") != id || values.Get("confirm") == "" {
			return "", errPrivateSource
		}
		params := url.Values{"export": {"download"}, "id": {id}, "confirm": {values.Get("confirm")}}
		if uuid := values.Get("uuid"); uuid != "" {
			params.Set("uuid", uuid)
		}
		if key := first(base.Query().Get("resourcekey"), values.Get("resourcekey")); key != "" {
			params.Set("resourcekey", key)
		}
		u.RawQuery, u.Fragment = params.Encode(), ""
		return u.String(), nil
	}
	for _, cookie := range resp.Cookies() {
		if strings.HasPrefix(cookie.Name, "download_warning_") && cookie.Value != "" && base.Query().Get("id") == id {
			q := base.Query()
			q.Set("confirm", cookie.Value)
			u := *base
			u.RawQuery = q.Encode()
			return u.String(), nil
		}
	}
	return "", errors.New("Google Drive did not offer a public download")
}
