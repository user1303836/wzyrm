package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

type cloudClient struct {
	client  *http.Client
	p       *cloudProvider
	account cloudAccount
	save    func(cloudAccount) error
	appRoot string
}

func (*cloudClient) Close() error { return nil }

func (c *cloudClient) refresh(ctx context.Context) error {
	if c.account.Token.RefreshToken == "" {
		return errAuth
	}
	token := c.account.Token
	token.Expiry = time.Unix(1, 0)
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.client)
	next, err := c.p.config.TokenSource(ctx, &token).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil && (re.Response.StatusCode == 400 || re.Response.StatusCode == 401) {
			return errAuth
		}
		return errProvider
	}
	c.account.Token = *next
	if c.save != nil {
		return c.save(c.account)
	}
	return nil
}

func providerError(resp *http.Response) error {
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	hint := strings.ToLower(string(body))
	switch {
	case resp.StatusCode == 507 || strings.Contains(hint, "insufficient_space") ||
		strings.Contains(hint, "storagequotaexceeded") || strings.Contains(hint, "quotalimitreached"):
		return errQuota
	case resp.StatusCode == 401 || resp.StatusCode == 403 && !strings.Contains(hint, "ratelimit"):
		return errAuth
	case resp.StatusCode == 404 || resp.StatusCode == 409 && strings.Contains(hint, "not_found"):
		return errMissing
	}
	// Do not pass through provider bodies, URLs, transport errors or OAuth errors.
	return errProvider
}

func (c *cloudClient) do(ctx context.Context, method, endpoint string, data []byte, headers map[string]string) (*http.Response, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 || !c.account.Token.Valid() {
			if err := c.refresh(ctx); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(data))
		if err != nil {
			return nil, errProvider
		}
		c.account.Token.SetAuthHeader(req)
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, errProvider
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			resp.Body.Close()
			continue
		}
		if resp.StatusCode == http.StatusFound && c.p.ID == oneDrive && method == http.MethodGet && strings.HasSuffix(endpoint, "/content") {
			// Graph redirects to a short-lived, preauthorized download URL.
			location, err := resp.Location()
			resp.Body.Close()
			if err != nil || location.Scheme != "https" || location.User != nil {
				return nil, errProvider
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, location.String(), nil)
			if err != nil {
				return nil, errProvider
			}
			resp, err = c.client.Do(req)
			if err != nil {
				return nil, errProvider
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, providerError(resp)
		}
		return resp, nil
	}
	return nil, errAuth
}

func (c *cloudClient) request(ctx context.Context, method, endpoint string, data []byte, headers map[string]string, result any) error {
	resp, err := c.do(ctx, method, endpoint, data, headers)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result); err != nil {
		return errProvider
	}
	return nil
}

func (c *cloudClient) getJSON(ctx context.Context, endpoint string, result any) error {
	return c.request(ctx, "GET", endpoint, nil, nil, result)
}

func (c *cloudClient) postJSON(ctx context.Context, endpoint string, params, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return errProvider
	}
	return c.request(ctx, "POST", endpoint, body, map[string]string{"Content-Type": "application/json"}, result)
}

func (c *cloudClient) download(ctx context.Context, method, endpoint string, headers map[string]string) ([]byte, error) {
	resp, err := c.do(ctx, method, endpoint, nil, headers)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return readBlock(resp.Body)
}

func (c *cloudClient) identify(ctx context.Context) error {
	var id, label string
	var free *int64
	switch c.p.ID {
	case google:
		var res struct {
			User         struct{ PermissionID, EmailAddress, DisplayName string }
			StorageQuota struct {
				Limit int64 `json:"limit,string"`
				Usage int64 `json:"usage,string"`
			}
		}
		if err := c.getJSON(ctx, c.p.api+"/about?fields=user(permissionId,emailAddress,displayName),storageQuota(limit,usage)", &res); err != nil {
			return err
		}
		id, label = res.User.PermissionID, res.User.EmailAddress
		if label == "" {
			label = res.User.DisplayName
		}
		if res.StorageQuota.Limit > 0 {
			n := max(0, res.StorageQuota.Limit-res.StorageQuota.Usage)
			free = &n
		}
	case dropbox:
		var res struct {
			AccountID string `json:"account_id"`
			Email     string
		}
		if err := c.postJSON(ctx, c.p.api+"/users/get_current_account", nil, &res); err != nil {
			return err
		}
		id, label = res.AccountID, res.Email
		var space struct {
			Used       int64
			Allocation struct{ Allocated int64 }
		}
		if c.account.ID == "" && c.postJSON(ctx, c.p.api+"/users/get_space_usage", nil, &space) == nil && space.Allocation.Allocated > 0 {
			n := max(0, space.Allocation.Allocated-space.Used)
			free = &n
		}
	case oneDrive:
		var res struct {
			ID              string
			ParentReference struct{ DriveID string }
			CreatedBy       struct{ User struct{ DisplayName string } }
		}
		if err := c.getJSON(ctx, c.p.api+"/me/drive/special/approot?$select=id,parentReference,createdBy", &res); err != nil {
			return err
		}
		if res.ID == "" {
			return errProvider
		}
		id, label = res.ParentReference.DriveID, res.CreatedBy.User.DisplayName
		// Graph can return an app folder without its parent drive metadata.
		if id == "" || strings.HasPrefix(c.account.ID, "approot:") {
			id = "approot:" + res.ID
		}
		c.appRoot = url.PathEscape(res.ID)
	}
	if id == "" {
		return errProvider
	}
	if label == "" {
		label = c.p.Name + " · " + id[max(0, len(id)-8):]
	}
	c.account.ID, c.account.Account, c.account.Free = id, label, free
	return nil
}

func addObject(objects map[string]Object, obj Object) error {
	if !objectName.MatchString(obj.Name) {
		return nil
	}
	if _, ok := objects[obj.Name]; ok || obj.ID == "" || obj.Revision == "" {
		return errors.New("could not confirm the provider’s file list. Check for conflicting copies")
	}
	objects[obj.Name] = obj
	return nil
}
