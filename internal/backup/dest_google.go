package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"strings"
)

type googleDrive struct {
	*cloudClient
	folder string
	files  map[string]Object
}

type googleFile struct {
	ID, Name, Version, MD5Checksum string
	Size                           int64 `json:"size,string"`
}

func (f googleFile) object() Object {
	var revision string
	if f.ID != "" && f.Version != "" {
		revision = f.ID + "/" + f.Version + "/" + f.MD5Checksum
	}
	return Object{Name: f.Name, ID: f.ID, Size: f.Size, Revision: revision}
}

const driveFields = "id,name,size,version,md5Checksum"

func (d *googleDrive) query(ctx context.Context, query string, visit func(googleFile) error) error {
	params := url.Values{"q": {query + " and trashed = false"}, "spaces": {"drive"}, "pageSize": {"1000"},
		"fields": {"nextPageToken,incompleteSearch,files(" + driveFields + ")"}}
	for {
		var page struct {
			NextPageToken    string
			IncompleteSearch bool
			Files            []googleFile
		}
		if err := d.getJSON(ctx, d.p.api+"/files?"+params.Encode(), &page); err != nil {
			return err
		}
		if page.IncompleteSearch || page.Files == nil {
			return errProvider
		}
		for _, f := range page.Files {
			if err := visit(f); err != nil {
				return err
			}
		}
		if page.NextPageToken == "" {
			return nil
		}
		if params.Get("pageToken") == page.NextPageToken {
			return errProvider
		}
		params.Set("pageToken", page.NextPageToken)
	}
}

func (d *googleDrive) findFolder(ctx context.Context, create bool) error {
	const mime = "application/vnd.google-apps.folder"
	err := d.query(ctx, "mimeType = '"+mime+"' and appProperties has { key='wzyrm' and value='backups-v1' }", func(f googleFile) error {
		if d.folder != "" || f.ID == "" || strings.ContainsAny(f.ID, "'\\") {
			return errProvider
		}
		d.folder = f.ID
		return nil
	})
	if err != nil || d.folder != "" {
		return err
	}
	if !create {
		return errMissing
	}
	var f googleFile
	if err := d.postJSON(ctx, d.p.api+"/files", map[string]any{
		"name": "wzyrm Backups", "mimeType": mime, "appProperties": map[string]string{"wzyrm": "backups-v1"},
	}, &f); err != nil {
		return err
	}
	if f.ID == "" || strings.ContainsAny(f.ID, "'\\") {
		return errProvider
	}
	d.folder = f.ID
	return nil
}

func (d *googleDrive) List(ctx context.Context) (map[string]Object, error) {
	files := make(map[string]Object)
	err := d.query(ctx, "'"+d.folder+"' in parents", func(f googleFile) error {
		return addObject(files, f.object())
	})
	d.files = files
	return files, err
}

func (d *googleDrive) Get(ctx context.Context, o Object) ([]byte, error) {
	return d.download(ctx, "GET", d.p.api+"/files/"+url.PathEscape(o.ID)+"?alt=media", nil)
}

func (d *googleDrive) Put(ctx context.Context, name string, data []byte) (Object, error) {
	var f googleFile
	endpoint := d.p.content + "/files"
	if existing, ok := d.files[name]; ok {
		err := d.request(ctx, "PATCH", endpoint+"/"+url.PathEscape(existing.ID)+"?uploadType=media&fields="+driveFields,
			data, map[string]string{"Content-Type": "application/octet-stream"}, &f)
		return f.object(), err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	meta, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
	if err != nil {
		return Object{}, errProvider
	}
	if err := json.NewEncoder(meta).Encode(map[string]any{"name": name, "parents": []string{d.folder}}); err != nil {
		return Object{}, errProvider
	}
	payload, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}})
	if err != nil {
		return Object{}, errProvider
	}
	if _, err := payload.Write(data); err != nil || writer.Close() != nil {
		return Object{}, errProvider
	}
	err = d.request(ctx, "POST", endpoint+"?uploadType=multipart&fields="+driveFields, body.Bytes(),
		map[string]string{"Content-Type": "multipart/related; boundary=" + writer.Boundary()}, &f)
	return f.object(), err
}

func (d *googleDrive) Delete(ctx context.Context, o Object) error {
	return d.request(ctx, "DELETE", d.p.api+"/files/"+url.PathEscape(o.ID), nil, nil, nil)
}
