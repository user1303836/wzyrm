package backup

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/user1303836/wzyrm/internal/config"
)

const (
	google   = "gdrive"
	dropbox  = "dropbox"
	oneDrive = "onedrive"
)

var (
	errNotConfigured = errors.New("cloud sign-in is not configured on this hub. Choose a folder instead")
	errOAuth         = errors.New("sign-in did not finish. Try connecting again")
)

type Provider struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	LocalOnly  bool   `json:"local_only"`
}

type cloudProvider struct {
	Provider
	config  oauth2.Config
	api     string
	content string
}

type cloudAccount struct {
	Provider string
	ID       string
	Account  string
	Free     *int64
	Token    oauth2.Token
}

type SignIn struct {
	ConnectionID string `json:"connection_id"`
	URL          string `json:"url,omitempty"`
	Connected    bool   `json:"connected"`
	Account      string `json:"account,omitempty"`
	Error        string `json:"error,omitempty"`
}

type pendingAuth struct {
	provider string
	state    string
	verifier string
	expires  time.Time
	cloud    cloudAccount
	failed   bool
}

type authorizer struct {
	client    *http.Client
	providers map[string]*cloudProvider
	mu        sync.Mutex
	pending   map[string]*pendingAuth
}

func redirectURL(cfg *config.Config, provider string) (string, bool) {
	base := strings.TrimSuffix(strings.TrimSpace(os.Getenv("WZYRM_BACKUP_OAUTH_BASE_URL")), "/")
	if base == "" && strings.HasPrefix(cfg.Server.BaseURL, "https://") {
		base = strings.TrimSuffix(cfg.Server.BaseURL, "/")
	}
	if base == "" {
		_, port, err := net.SplitHostPort(cfg.Server.Listen)
		if err != nil || port == "" || port == "0" {
			return "", false
		}
		base = "http://localhost:" + port
		if provider == google {
			base = "http://127.0.0.1:" + port
		}
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", false
	}
	return base + "/api/v1/backups/oauth/" + provider + "/callback", local
}

func newAuthorizer(cfg *config.Config) *authorizer {
	a := &authorizer{
		providers: make(map[string]*cloudProvider),
		pending:   make(map[string]*pendingAuth),
		client:    &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	add := func(id, name, auth, token, api, content, scope string) {
		prefix := "WZYRM_" + strings.ToUpper(id) + "_CLIENT_"
		clientID := strings.TrimSpace(os.Getenv(prefix + "ID"))
		redirect, local := redirectURL(cfg, id)
		a.providers[id] = &cloudProvider{
			Provider: Provider{ID: id, Name: name, Configured: clientID != "" && redirect != "", LocalOnly: local},
			api:      api, content: content, config: oauth2.Config{ClientID: clientID, ClientSecret: os.Getenv(prefix + "SECRET"), RedirectURL: redirect,
				Endpoint: oauth2.Endpoint{AuthURL: auth, TokenURL: token, AuthStyle: oauth2.AuthStyleInParams}, Scopes: strings.Fields(scope)},
		}
	}
	add(google, "Google Drive", "https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token",
		"https://www.googleapis.com/drive/v3", "https://www.googleapis.com/upload/drive/v3", "https://www.googleapis.com/auth/drive.file")
	add(dropbox, "Dropbox", "https://www.dropbox.com/oauth2/authorize", "https://api.dropboxapi.com/oauth2/token",
		"https://api.dropboxapi.com/2", "https://content.dropboxapi.com/2", "account_info.read files.metadata.read files.content.read files.content.write")
	const ms = "https://login.microsoftonline.com/common/oauth2/v2.0/"
	add(oneDrive, "OneDrive", ms+"authorize", ms+"token", "https://graph.microsoft.com/v1.0", "",
		"offline_access Files.ReadWrite.AppFolder")
	return a
}

func (m *Manager) Providers() []Provider {
	var out []Provider
	for _, id := range []string{google, dropbox, oneDrive} {
		out = append(out, m.oauth.providers[id].Provider)
	}
	return out
}

func (m *Manager) StartSignIn(provider string) (SignIn, error) {
	a := m.oauth
	p := a.providers[provider]
	if p == nil || !p.Configured {
		return SignIn{}, errNotConfigured
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	if len(a.pending) >= 16 {
		return SignIn{}, errBusy
	}
	id := randomID()
	flow := &pendingAuth{provider: provider, state: randomID(), verifier: oauth2.GenerateVerifier(), expires: time.Now().Add(10 * time.Minute)}
	a.pending[id] = flow
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(flow.verifier)}
	switch provider {
	case google:
		opts = append(opts, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent select_account"))
	case dropbox:
		opts = append(opts, oauth2.SetAuthURLParam("token_access_type", "offline"))
	case oneDrive:
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	return SignIn{ConnectionID: id, URL: p.config.AuthCodeURL(flow.state, opts...)}, nil
}

func (a *authorizer) expire() {
	for id, f := range a.pending {
		if !time.Now().Before(f.expires) {
			delete(a.pending, id)
		}
	}
}

func (a *authorizer) forget(id string) {
	a.mu.Lock()
	delete(a.pending, id)
	a.mu.Unlock()
}

func (m *Manager) CancelSignIn(id string) {
	m.oauth.forget(id)
}

func (m *Manager) SignInStatus(id string) (SignIn, error) {
	a := m.oauth
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	f := a.pending[id]
	if f == nil || f.failed {
		return SignIn{}, errOAuth
	}
	return SignIn{ConnectionID: id, Connected: f.cloud.ID != "", Account: f.cloud.Account}, nil
}

func (m *Manager) FinishSignIn(ctx context.Context, provider, state, code string) error {
	a := m.oauth
	if !hexID.MatchString(state) {
		return errOAuth
	}
	a.mu.Lock()
	a.expire()
	var flow *pendingAuth
	for _, f := range a.pending {
		if f.provider == provider && f.state == state {
			f.state = ""
			flow = f
			break
		}
	}
	a.mu.Unlock()
	if flow == nil {
		return errOAuth
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, oauth2.HTTPClient, a.client), 45*time.Second)
	defer cancel()
	p := a.providers[provider]
	var cloud cloudAccount
	if code != "" && len(code) <= 8192 {
		token, err := p.config.Exchange(ctx, code, oauth2.VerifierOption(flow.verifier))
		if err == nil && token.Valid() && token.RefreshToken != "" {
			client := &cloudClient{p: p, client: a.client, account: cloudAccount{Provider: provider, Token: *token}}
			if client.identify(ctx) == nil {
				cloud = client.account
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	flow.verifier = ""
	if cloud.ID == "" || !time.Now().Before(flow.expires) {
		flow.failed = true
		return errOAuth
	}
	flow.cloud, flow.expires = cloud, time.Now().Add(time.Hour)
	return nil
}

func (a *authorizer) connection(id, provider string) (cloudAccount, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	f := a.pending[id]
	if f == nil || f.provider != provider || f.cloud.ID == "" {
		return cloudAccount{}, errOAuth
	}
	return f.cloud, nil
}

func (a *authorizer) update(id string, c cloudAccount) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.pending[id]
	if f == nil || f.cloud.ID != c.ID || f.provider != c.Provider {
		return errOAuth
	}
	f.cloud = c
	return nil
}

func (a *authorizer) destination(ctx context.Context, account cloudAccount, create bool, save func(cloudAccount) error) (Destination, error) {
	p := a.providers[account.Provider]
	if p == nil || !p.Configured {
		return nil, errNotConfigured
	}
	client := &cloudClient{p: p, client: a.client, account: account, save: save}
	if err := client.identify(ctx); err != nil {
		return nil, err
	}
	if account.ID != client.account.ID {
		return nil, errAccount
	}
	switch account.Provider {
	case google:
		drive := &googleDrive{cloudClient: client}
		if err := drive.findFolder(ctx, create); err != nil {
			return nil, err
		}
		return drive, nil
	case dropbox:
		return &dropboxDrive{client}, nil
	case oneDrive:
		return &microsoftDrive{client}, nil
	}
	return nil, errNotConfigured
}
