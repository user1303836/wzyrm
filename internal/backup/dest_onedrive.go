package backup

import (
	"context"
	"net/url"
	"strings"
)

type microsoftDrive struct{ *cloudClient }

type driveItem struct {
	Name, ID, ETag string
	Size           int64
}

func (item driveItem) object() Object {
	return Object{Name: item.Name, ID: item.ID, Revision: item.ETag, Size: item.Size}
}

func (d *microsoftDrive) List(ctx context.Context) (map[string]Object, error) {
	files := make(map[string]Object)
	next := d.p.api + "/me/drive/items/" + d.appRoot + "/children?$select=id,name,size,eTag"
	for {
		var page struct {
			NextLink string `json:"@odata.nextLink"`
			Value    []driveItem
		}
		if err := d.getJSON(ctx, next, &page); err != nil {
			return nil, err
		}
		if page.Value == nil {
			return nil, errProvider
		}
		for _, f := range page.Value {
			if err := addObject(files, f.object()); err != nil {
				return nil, err
			}
		}
		if page.NextLink == "" {
			return files, nil
		}
		if !strings.HasPrefix(page.NextLink, d.p.api+"/") || page.NextLink == next {
			return nil, errProvider
		}
		next = page.NextLink
	}
}

func (d *microsoftDrive) Get(ctx context.Context, o Object) ([]byte, error) {
	return d.download(ctx, "GET", d.p.api+"/me/drive/items/"+url.PathEscape(o.ID)+"/content", nil)
}

func (d *microsoftDrive) Put(ctx context.Context, name string, data []byte) (Object, error) {
	var item driveItem
	err := d.request(ctx, "PUT", d.p.api+"/me/drive/items/"+d.appRoot+":/"+url.PathEscape(name)+":/content", data,
		map[string]string{"Content-Type": "application/octet-stream"}, &item)
	return item.object(), err
}

func (d *microsoftDrive) Delete(ctx context.Context, o Object) error {
	return d.request(ctx, "DELETE", d.p.api+"/me/drive/items/"+url.PathEscape(o.ID), nil, map[string]string{"If-Match": o.Revision}, nil)
}
