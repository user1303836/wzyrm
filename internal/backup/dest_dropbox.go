package backup

import (
	"context"
	"encoding/json"
)

type dropboxDrive struct{ *cloudClient }

type dropboxFile struct {
	Tag           string `json:".tag"`
	ID, Name, Rev string
	Size          int64
}

func (f dropboxFile) object() Object {
	return Object{Name: f.Name, ID: f.ID, Size: f.Size, Revision: f.Rev}
}

func (d *dropboxDrive) List(ctx context.Context) (map[string]Object, error) {
	files := make(map[string]Object)
	path := "/files/list_folder"
	params := map[string]string{"path": ""}
	for {
		var page struct {
			Entries []dropboxFile
			HasMore bool `json:"has_more"`
			Cursor  string
		}
		if err := d.postJSON(ctx, d.p.api+path, params, &page); err != nil {
			return nil, err
		}
		if page.Entries == nil {
			return nil, errProvider
		}
		for _, f := range page.Entries {
			if f.Tag == "file" {
				if err := addObject(files, f.object()); err != nil {
					return nil, err
				}
			}
		}
		if !page.HasMore {
			return files, nil
		}
		if page.Cursor == "" || page.Cursor == params["cursor"] {
			return nil, errProvider
		}
		path = "/files/list_folder/continue"
		params = map[string]string{"cursor": page.Cursor}
	}
}

func (d *dropboxDrive) Get(ctx context.Context, o Object) ([]byte, error) {
	arg, _ := json.Marshal(map[string]string{"path": "/" + o.Name})
	return d.download(ctx, "POST", d.p.content+"/files/download", map[string]string{"Dropbox-API-Arg": string(arg)})
}

func (d *dropboxDrive) Put(ctx context.Context, name string, data []byte) (Object, error) {
	arg, _ := json.Marshal(map[string]any{"path": "/" + name, "mode": "overwrite", "autorename": false, "mute": true})
	var f dropboxFile
	err := d.request(ctx, "POST", d.p.content+"/files/upload", data, map[string]string{
		"Content-Type": "application/octet-stream", "Dropbox-API-Arg": string(arg),
	}, &f)
	return f.object(), err
}

func (d *dropboxDrive) Delete(ctx context.Context, o Object) error {
	return d.postJSON(ctx, d.p.api+"/files/delete_v2", map[string]string{"path": "/" + o.Name, "parent_rev": o.Revision}, nil)
}
