package discord

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

type ErrMessageContentIntentDisabled = importer.ErrMessageContentIntentDisabled

const (
	DefaultAPIBaseURL = "https://discord.com/api/v10"
	DefaultUserAgent  = "wzyrm-importer/1.0 (https://wzyrm.com)"

	FlagGatewayMessageContent        = 1 << 18
	FlagGatewayMessageContentLimited = 1 << 19

	PermReadOnly       uint64 = 66560       // VIEW_CHANNEL | READ_MESSAGE_HISTORY
	PermPrivateThreads uint64 = 17179935744 // PermReadOnly | MANAGE_THREADS

	cdnRefreshChunkSize = 50
	cdnExpiryMargin     = 5 * time.Minute
)

var allowedCDNHosts = map[string]struct{}{
	"cdn.discordapp.com":         {},
	"media.discordapp.net":       {},
	"images-ext-1.discordapp.net": {},
	"images-ext-2.discordapp.net": {},
}

var blockedCIDRs = []*net.IPNet{
	mustParseCIDR("100.64.0.0/10"),   // CGNAT / Tailscale
	mustParseCIDR("0.0.0.0/8"),       // "this" network
	mustParseCIDR("192.0.0.0/24"),    // IETF protocol assignments
	mustParseCIDR("198.18.0.0/15"),   // benchmarking
	mustParseCIDR("240.0.0.0/4"),     // reserved Class E
	mustParseCIDR("64:ff9b::/96"),    // NAT64 well-known
	mustParseCIDR("64:ff9b:1::/48"),  // NAT64 local-use
	mustParseCIDR("::ffff:0:0:0/96"), // IPv4-translated
	mustParseCIDR("2002::/16"),       // 6to4
	mustParseCIDR("2001::/32"),       // Teredo
	mustParseCIDR("fec0::/10"),       // deprecated site-local
}

func mustParseCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

func hostMatchesExtra(hostname, hostPort string, extraHosts []string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	hp := strings.ToLower(strings.TrimSpace(hostPort))
	for _, extra := range extraHosts {
		e := strings.ToLower(strings.TrimSpace(extra))
		if e != "" && (h == e || hp == e) {
			return true
		}
	}
	return false
}

func newSafeDialContext(extraHosts []string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		if hostMatchesExtra(host, addr, extraHosts) {
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("no ip addresses resolved")
		}
		for _, ipAddr := range ips {
			if isBlockedIP(ipAddr.IP) {
				return nil, fmt.Errorf("%w: blocked private or internal address", importer.ErrDisallowedHost)
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return newSafeDialContext(nil)(ctx, network, addr)
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Equal(net.IPv4bcast) {
		return true
	}
	for _, cidr := range blockedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

func IsAllowedCDNURL(rawURL string) bool {
	return isAllowedCDNURLWithExtras(rawURL, nil)
}

func isAllowedCDNURLWithExtras(rawURL string, extraHosts []string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if _, ok := allowedCDNHosts[host]; ok {
		if u.Scheme != "https" {
			return false
		}
		if p := u.Port(); p != "" && p != "443" {
			return false
		}
		return true
	}
	for _, extra := range extraHosts {
		e := strings.ToLower(strings.TrimSpace(extra))
		if e != "" && (host == e || strings.ToLower(u.Host) == e) && (u.Scheme == "https" || u.Scheme == "http") {
			return true
		}
	}
	return false
}

func NewSSRFHTTPClient(cdnOnly bool, extraHosts []string) *http.Client {
	allowedExtras := slices.Clone(extraHosts)
	tr := &http.Transport{
		DialContext:     newSafeDialContext(allowedExtras),
		MaxIdleConns:    16,
		IdleConnTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if cdnOnly {
				req.Header.Del("Authorization")
				if !isAllowedCDNURLWithExtras(req.URL.String(), allowedExtras) {
					return fmt.Errorf("%w: %s", importer.ErrDisallowedHost, req.URL.Hostname())
				}
				return nil
			}
			if req.URL.Scheme != "https" && !hostMatchesExtra(req.URL.Hostname(), req.URL.Host, allowedExtras) {
				return fmt.Errorf("%w: non-https redirect", importer.ErrDisallowedHost)
			}
			// Never follow cross-origin redirects on API requests (prevents Authorization leakage across subdomains/ports).
			if len(via) > 0 {
				sameOrigin := strings.EqualFold(req.URL.Scheme, via[0].URL.Scheme) &&
					strings.EqualFold(req.URL.Host, via[0].URL.Host) &&
					req.URL.User == nil
				if !sameOrigin {
					req.Header.Del("Authorization")
					return fmt.Errorf("%w: cross-origin redirect blocked", importer.ErrDisallowedHost)
				}
			}
			return nil
		},
	}
}

type ClientConfig struct {
	APIBaseURL             string
	UserAgent              string
	HTTPClient             *http.Client
	CDNHTTPClient          *http.Client
	AllowTestCDNHosts      []string
	MaxRateLimitRetries    int
	MaxRateLimitSingleWait time.Duration
	Limiter                *RateLimiter
	LimiterFactory         func(mode string) *RateLimiter
	Now                    func() time.Time
}

type Client struct {
	baseURL             string
	userAgent           string
	httpClient          *http.Client
	cdnHTTPClient       *http.Client
	allowTestCDNHosts   []string
	maxRLRetries        int
	maxRLSingleWait     time.Duration
	fixedLimiter        *RateLimiter
	limiterFactory      func(mode string) *RateLimiter
	now                 func() time.Time

	mu       sync.Mutex
	limiters map[string]*RateLimiter
}

func NewClient(cfg ClientConfig) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if base == "" {
		base = DefaultAPIBaseURL
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = NewSSRFHTTPClient(false, cfg.AllowTestCDNHosts)
	}
	cdnClient := cfg.CDNHTTPClient
	if cdnClient == nil {
		cdnClient = NewSSRFHTTPClient(true, cfg.AllowTestCDNHosts)
	}
	retries := cfg.MaxRateLimitRetries
	if retries <= 0 {
		retries = 5
	}
	maxWait := cfg.MaxRateLimitSingleWait
	if maxWait <= 0 {
		maxWait = 30 * time.Second
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Client{
		baseURL:           base,
		userAgent:         ua,
		httpClient:        httpClient,
		cdnHTTPClient:     cdnClient,
		allowTestCDNHosts: slices.Clone(cfg.AllowTestCDNHosts),
		maxRLRetries:      retries,
		maxRLSingleWait:   maxWait,
		fixedLimiter:      cfg.Limiter,
		limiterFactory:    cfg.LimiterFactory,
		now:               nowFn,
		limiters:          make(map[string]*RateLimiter),
	}
}

func (c *Client) LimiterFor(mode, token string) *RateLimiter {
	if c.fixedLimiter != nil {
		return c.fixedLimiter
	}
	sum := sha256.Sum256([]byte(mode + ":" + strings.TrimSpace(token)))
	key := hex.EncodeToString(sum[:16])

	c.mu.Lock()
	defer c.mu.Unlock()
	if rl, ok := c.limiters[key]; ok {
		return rl
	}
	if len(c.limiters) >= 256 {
		clear(c.limiters)
	}
	var rl *RateLimiter
	if c.limiterFactory != nil {
		rl = c.limiterFactory(mode)
	} else {
		rl = NewRateLimiter(RateLimiterConfig{Mode: mode, Now: c.now})
	}
	c.limiters[key] = rl
	return rl
}

func (c *Client) ValidateCDNURL(rawURL string) error {
	if !isAllowedCDNURLWithExtras(rawURL, c.allowTestCDNHosts) {
		return fmt.Errorf("%w: %q", importer.ErrDisallowedHost, rawURL)
	}
	return nil
}

func (c *Client) CDNClient() *http.Client {
	return c.cdnHTTPClient
}

func (c *Client) Now() time.Time {
	return c.now()
}

func validateToken(token string) error {
	t := strings.TrimSpace(token)
	if t == "" {
		return importer.ErrAuthFailed
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x20 || token[i] == 0x7f {
			return fmt.Errorf("%w: invalid control character in token", importer.ErrAuthFailed)
		}
	}
	return nil
}

func authHeaderValue(mode, token string) string {
	t := strings.TrimSpace(token)
	if mode == importer.ModeAPIBot {
		if strings.HasPrefix(t, "Bot ") {
			return t
		}
		return "Bot " + t
	}
	return t
}

func sanitizeHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	return s
}

type discordAPIError struct {
	Status  int
	Code    int
	Route   string
	Message string
}

func (e *discordAPIError) Error() string {
	return fmt.Sprintf("discord api %d (%s): %s", e.Status, e.Route, e.Message)
}

func BotInviteURL(appID string, privateThreads bool) string {
	perms := PermReadOnly
	if privateThreads {
		perms = PermPrivateThreads
	}
	return fmt.Sprintf("https://discord.com/oauth2/authorize?client_id=%s&scope=bot&permissions=%d", url.QueryEscape(appID), perms)
}

func BotPortalURL(appID string) string {
	return fmt.Sprintf("https://discord.com/developers/applications/%s/bot", url.PathEscape(appID))
}

func ParseCDNExpiry(rawURL string, now time.Time) (*time.Time, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, false
	}
	ex := strings.TrimSpace(u.Query().Get("ex"))
	if ex == "" {
		return nil, false
	}
	sec, err := strconv.ParseInt(ex, 16, 64)
	if err != nil || sec <= 0 {
		return nil, false
	}
	t := time.Unix(sec, 0).UTC()
	return &t, now.UTC().Add(cdnExpiryMargin).After(t)
}

func StripCDNQuery(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return strings.TrimSpace(rawURL)
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

type apiErrorBody struct {
	Code       int     `json:"code"`
	Message    string  `json:"message"`
	RetryAfter float64 `json:"retry_after"`
	Global     bool    `json:"global"`
}

func (c *Client) doJSON(ctx context.Context, mode, token, method, routeKey, majorParam, pathAndQuery string, isSearch bool, reqBody any, out any) (int, error) {
	if err := validateToken(token); err != nil {
		return 0, err
	}
	rl := c.LimiterFor(mode, token)

	var bodyBytes []byte
	if reqBody != nil {
		var err error
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return 0, err
		}
	}

	fullURL := c.baseURL + pathAndQuery
	for attempt := 0; attempt <= c.maxRLRetries; attempt++ {
		if err := rl.Wait(ctx, routeKey, majorParam, isSearch); err != nil {
			return 0, err
		}

		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, reader)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", authHeaderValue(mode, token))
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "application/json")
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return 0, err
		}
		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
		resp.Body.Close()
		if readErr != nil {
			return resp.StatusCode, readErr
		}

		var errBody apiErrorBody
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusAccepted || resp.StatusCode >= 400 {
			_ = json.Unmarshal(respBytes, &errBody)
		}

		retryAfter, isGlobal, isShared := rl.ObserveResponse(routeKey, majorParam, resp.StatusCode, resp.Header, errBody.RetryAfter)

		switch resp.StatusCode {
		case http.StatusOK, http.StatusCreated, http.StatusNoContent:
			if out != nil && len(respBytes) > 0 {
				dec := json.NewDecoder(bytes.NewReader(respBytes))
				dec.UseNumber()
				if err := dec.Decode(out); err != nil {
					return resp.StatusCode, fmt.Errorf("decode %s: %w", routeKey, err)
				}
			}
			return resp.StatusCode, nil

		case http.StatusAccepted:
			wait := time.Duration(errBody.RetryAfter * float64(time.Second))
			if wait < 2*time.Second {
				wait = 2 * time.Second
			}
			return resp.StatusCode, &importer.ErrIndexing{RetryAfter: wait, Code: errBody.Code}

		case http.StatusUnauthorized:
			return resp.StatusCode, importer.ErrAuthFailed

		case http.StatusForbidden:
			return resp.StatusCode, fmt.Errorf("%w: %s", importer.ErrForbidden, errBody.Message)

		case http.StatusNotFound:
			return resp.StatusCode, fmt.Errorf("%w: %s", importer.ErrNotFound, errBody.Message)

		case http.StatusTooManyRequests:
			if retryAfter > c.maxRLSingleWait || attempt == c.maxRLRetries {
				return resp.StatusCode, &importer.ErrRateLimited{
					RetryAfter: retryAfter,
					Global:     isGlobal || errBody.Global,
					Shared:     isShared,
				}
			}
			if err := rl.Sleep(ctx, retryAfter); err != nil {
				return resp.StatusCode, err
			}
			continue

		default:
			if resp.StatusCode >= 500 && attempt < 2 {
				if err := rl.Sleep(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
					return resp.StatusCode, err
				}
				continue
			}
			msg := strings.TrimSpace(errBody.Message)
			if msg == "" {
				msg = http.StatusText(resp.StatusCode)
			}
			return resp.StatusCode, &discordAPIError{
				Status:  resp.StatusCode,
				Code:    errBody.Code,
				Route:   routeKey,
				Message: msg,
			}
		}
	}
	return http.StatusTooManyRequests, &importer.ErrRateLimited{RetryAfter: time.Second}
}

type rawUser struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
	Avatar     string `json:"avatar"`
	Bot        bool   `json:"bot"`
}

func (u rawUser) avatarURL() string {
	if u.ID == "" || u.Avatar == "" {
		return ""
	}
	ext := "png"
	if strings.HasPrefix(u.Avatar, "a_") {
		ext = "gif"
	}
	return fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.%s", u.ID, u.Avatar, ext)
}

func (u rawUser) toAuthor(webhookID string) importer.AuthorInfo {
	return importer.AuthorInfo{
		ID:          u.ID,
		Username:    u.Username,
		GlobalName:  u.GlobalName,
		DisplayName: firstNonEmpty(u.GlobalName, u.Username),
		AvatarURL:   u.avatarURL(),
		Bot:         u.Bot,
		Webhook:     webhookID != "",
	}
}

type rawApplication struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Flags int64  `json:"flags"`
}

func (c *Client) Probe(ctx context.Context, mode, token string) (importer.ProbeResult, error) {
	if err := validateToken(token); err != nil {
		return importer.ProbeResult{}, err
	}
	c.LimiterFor(mode, token).ResetAuthAndPermissions()
	var me rawUser
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /users/@me", "", "/users/@me", false, nil, &me); err != nil {
		return importer.ProbeResult{}, err
	}
	res := importer.ProbeResult{
		Provider: "discord",
		Mode:     mode,
		Account: &importer.AccountInfo{
			ID:         me.ID,
			Username:   me.Username,
			GlobalName: me.GlobalName,
			AvatarURL:  me.avatarURL(),
			Bot:        me.Bot,
		},
	}

	if mode == importer.ModeAPIBot {
		var app rawApplication
		if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /applications/@me", "", "/applications/@me", false, nil, &app); err != nil {
			return importer.ProbeResult{}, err
		}
		invite := BotInviteURL(app.ID, false)
		invitePriv := BotInviteURL(app.ID, true)
		portal := BotPortalURL(app.ID)
		enabled := (app.Flags & (FlagGatewayMessageContent | FlagGatewayMessageContentLimited)) != 0
		if !enabled {
			return importer.ProbeResult{}, &ErrMessageContentIntentDisabled{
				ApplicationID:           app.ID,
				PortalURL:               portal,
				InviteURL:               invite,
				InviteURLPrivateThreads: invitePriv,
				Message:                 "Message Content Intent is disabled for this bot. Enable it in the Discord Developer Portal and re-check.",
			}
		}
		res.ApplicationID = app.ID
		res.InviteURL = invite
		res.InviteURLPrivateThreads = invitePriv
		res.MessageContentEnabled = &enabled
	}
	return res, nil
}

type rawGuild struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon"`
	Owner bool   `json:"owner"`
}

func (c *Client) ListGuilds(ctx context.Context, mode, token string) ([]importer.GuildSummary, error) {
	var out []importer.GuildSummary
	after := ""
	for range 20 {
		q := "/users/@me/guilds?limit=200"
		if after != "" {
			q += "&after=" + url.QueryEscape(after)
		}
		var page []rawGuild
		if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /users/@me/guilds", "", q, false, nil, &page); err != nil {
			return nil, err
		}
		for _, g := range page {
			iconURL := ""
			if g.Icon != "" {
				iconURL = fmt.Sprintf("https://cdn.discordapp.com/icons/%s/%s.png", g.ID, g.Icon)
			}
			out = append(out, importer.GuildSummary{
				ID:      g.ID,
				Name:    g.Name,
				IconURL: iconURL,
				Owner:   g.Owner,
			})
		}
		if len(page) < 200 {
			break
		}
		after = page[len(page)-1].ID
	}
	return out, nil
}

type rawDMChannel struct {
	ID            string    `json:"id"`
	Type          int       `json:"type"`
	Name          string    `json:"name"`
	Icon          string    `json:"icon"`
	LastMessageID string    `json:"last_message_id"`
	Recipients    []rawUser `json:"recipients"`
}

func (c *Client) ListDMs(ctx context.Context, mode, token string) ([]importer.DMChannelSummary, error) {
	if mode != importer.ModeAPIUser {
		return nil, nil
	}
	var raw []rawDMChannel
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /users/@me/channels", "", "/users/@me/channels", false, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]importer.DMChannelSummary, 0, len(raw))
	for _, ch := range raw {
		if ch.Type != 1 && ch.Type != 3 {
			continue
		}
		recs := make([]importer.AuthorInfo, 0, len(ch.Recipients))
		names := make([]string, 0, len(ch.Recipients))
		for _, r := range ch.Recipients {
			a := r.toAuthor("")
			recs = append(recs, a)
			names = append(names, a.BestName())
		}
		name := strings.TrimSpace(ch.Name)
		if name == "" {
			if len(names) > 0 {
				name = strings.Join(names, ", ")
			} else {
				name = "DM " + ch.ID
			}
		}
		iconURL := ""
		if ch.Icon != "" {
			iconURL = fmt.Sprintf("https://cdn.discordapp.com/channel-icons/%s/%s.png", ch.ID, ch.Icon)
		} else if ch.Type == 1 && len(recs) > 0 {
			iconURL = recs[0].AvatarURL
		}
		out = append(out, importer.DMChannelSummary{
			ID:            ch.ID,
			Name:          name,
			Type:          ch.Type,
			IconURL:       iconURL,
			Recipients:    recs,
			LastMessageID: ch.LastMessageID,
		})
	}
	return out, nil
}

type rawChannel struct {
	ID             string `json:"id"`
	GuildID        string `json:"guild_id"`
	ParentID       string `json:"parent_id"`
	Name           string `json:"name"`
	Topic          string `json:"topic"`
	Type           int    `json:"type"`
	Position       int    `json:"position"`
	NSFW           bool   `json:"nsfw"`
	LastMessageID  string `json:"last_message_id"`
	OwnerID        string `json:"owner_id"`
	MessageCount   int    `json:"message_count"`
	ThreadMetadata *struct {
		Archived         bool   `json:"archived"`
		Locked           bool   `json:"locked"`
		ArchiveTimestamp string `json:"archive_timestamp"`
		CreateTimestamp  string `json:"create_timestamp"`
	} `json:"thread_metadata"`
}

func (ch rawChannel) toThreadInfo() importer.ThreadInfo {
	ti := importer.ThreadInfo{
		ID:            ch.ID,
		ParentID:      ch.ParentID,
		GuildID:       ch.GuildID,
		Name:          ch.Name,
		Type:          ch.Type,
		OwnerID:       ch.OwnerID,
		MessageCount:  ch.MessageCount,
		LastMessageID: ch.LastMessageID,
	}
	if ch.ThreadMetadata != nil {
		ti.Archived = ch.ThreadMetadata.Archived
		ti.Locked = ch.ThreadMetadata.Locked
		ti.ArchiveTimestamp = ch.ThreadMetadata.ArchiveTimestamp
		ti.CreatedAt = ch.ThreadMetadata.CreateTimestamp
	}
	return ti
}

func isMessageChannelType(t int) bool {
	switch t {
	case 0, 1, 2, 3, 5, 10, 11, 12, 13, 15, 16:
		return true
	default:
		return false
	}
}

func isThreadParentType(t int) bool {
	switch t {
	case 0, 5, 15, 16:
		return true
	default:
		return false
	}
}

func (c *Client) ListGuildChannels(ctx context.Context, mode, token, guildID string) ([]importer.CategoryInfo, []importer.ChannelInfo, error) {
	var raw []rawChannel
	path := fmt.Sprintf("/guilds/%s/channels", url.PathEscape(guildID))
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /guilds/{id}/channels", guildID, path, false, nil, &raw); err != nil {
		return nil, nil, err
	}
	var cats []importer.CategoryInfo
	var chans []importer.ChannelInfo
	for _, ch := range raw {
		if ch.Type == 4 {
			cats = append(cats, importer.CategoryInfo{
				ID:       ch.ID,
				Name:     ch.Name,
				Position: ch.Position,
			})
			continue
		}
		if !isMessageChannelType(ch.Type) {
			continue
		}
		chans = append(chans, importer.ChannelInfo{
			ID:            ch.ID,
			GuildID:       firstNonEmpty(ch.GuildID, guildID),
			CategoryID:    ch.ParentID,
			Name:          ch.Name,
			Topic:         ch.Topic,
			Type:          ch.Type,
			Position:      ch.Position,
			NSFW:          ch.NSFW,
			LastMessageID: ch.LastMessageID,
		})
	}
	sort.Slice(cats, func(i, j int) bool {
		if cats[i].Position != cats[j].Position {
			return cats[i].Position < cats[j].Position
		}
		return cats[i].ID < cats[j].ID
	})
	sort.Slice(chans, func(i, j int) bool {
		if chans[i].Position != chans[j].Position {
			return chans[i].Position < chans[j].Position
		}
		return chans[i].ID < chans[j].ID
	})
	return cats, chans, nil
}

type rawThreadsResponse struct {
	Threads []rawChannel `json:"threads"`
	HasMore bool         `json:"has_more"`
}

func (c *Client) ListThreads(ctx context.Context, mode, token, guildID string, channels []importer.ChannelInfo) (map[string][]importer.ThreadInfo, []string, error) {
	byParent := make(map[string][]importer.ThreadInfo)
	seen := make(map[string]struct{})
	var warnings []string
	rl := c.LimiterFor(mode, token)

	addThread := func(ch rawChannel) {
		if ch.ID == "" {
			return
		}
		if _, dup := seen[ch.ID]; dup {
			return
		}
		seen[ch.ID] = struct{}{}
		ti := ch.toThreadInfo()
		byParent[ti.ParentID] = append(byParent[ti.ParentID], ti)
	}

	if mode == importer.ModeAPIBot {
		var active rawThreadsResponse
		path := fmt.Sprintf("/guilds/%s/threads/active", url.PathEscape(guildID))
		if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /guilds/{id}/threads/active", guildID, path, false, nil, &active); err != nil {
			if errors.Is(err, importer.ErrAuthFailed) {
				return nil, nil, err
			}
			warnings = append(warnings, fmt.Sprintf("could not list active threads for guild %s: %v", guildID, err))
		} else {
			for _, t := range active.Threads {
				addThread(t)
			}
		}

		for _, ch := range channels {
			threadPermKey := "threads:" + ch.ID
			if !isThreadParentType(ch.Type) || rl.IsForbidden(threadPermKey) {
				continue
			}
			// Public archived threads
			if err := c.fetchArchivedThreads(ctx, mode, token, ch.ID, "/threads/archived/public", "GET /channels/{id}/threads/archived/public", addThread); err != nil {
				if errors.Is(err, importer.ErrAuthFailed) {
					return nil, nil, err
				}
				if errors.Is(err, importer.ErrForbidden) {
					rl.MarkForbidden(threadPermKey)
					warnings = append(warnings, fmt.Sprintf("skipped archived threads in #%s: missing permission", ch.Name))
					continue
				}
			}
			// Private archived threads (fallback to joined private archived threads on 403)
			if err := c.fetchArchivedThreads(ctx, mode, token, ch.ID, "/threads/archived/private", "GET /channels/{id}/threads/archived/private", addThread); err != nil {
				if errors.Is(err, importer.ErrAuthFailed) {
					return nil, nil, err
				}
				if errors.Is(err, importer.ErrForbidden) {
					if err2 := c.fetchArchivedThreads(ctx, mode, token, ch.ID, "/users/@me/threads/archived/private", "GET /channels/{id}/users/@me/threads/archived/private", addThread); err2 != nil {
						if errors.Is(err2, importer.ErrAuthFailed) {
							return nil, nil, err2
						}
						if !errors.Is(err2, importer.ErrForbidden) {
							warnings = append(warnings, fmt.Sprintf("private threads unavailable in #%s: %v", ch.Name, err2))
						}
					}
				}
			}
		}
		return byParent, warnings, nil
	}

	// api_user thread discovery via /channels/{id}/threads/search
	for _, ch := range channels {
		threadPermKey := "threads:" + ch.ID
		if !isThreadParentType(ch.Type) || rl.IsForbidden(threadPermKey) {
			continue
		}
		for _, archived := range []string{"false", "true"} {
			offset := 0
			for range 20 {
				path := fmt.Sprintf("/channels/%s/threads/search?archived=%s&sort_by=last_message_time&sort_order=desc&limit=25&offset=%d",
					url.PathEscape(ch.ID), archived, offset)
				var resp rawThreadsResponse
				if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /channels/{id}/threads/search", ch.ID, path, false, nil, &resp); err != nil {
					if errors.Is(err, importer.ErrAuthFailed) {
						return nil, nil, err
					}
					if errors.Is(err, importer.ErrForbidden) {
						rl.MarkForbidden(threadPermKey)
					}
					break
				}
				for _, t := range resp.Threads {
					addThread(t)
				}
				if !resp.HasMore || len(resp.Threads) == 0 {
					break
				}
				offset += len(resp.Threads)
			}
		}
	}
	return byParent, warnings, nil
}

func (c *Client) fetchArchivedThreads(ctx context.Context, mode, token, channelID, suffix, routeKey string, add func(rawChannel)) error {
	before := ""
	for range 20 {
		path := fmt.Sprintf("/channels/%s%s?limit=100", url.PathEscape(channelID), suffix)
		if before != "" {
			path += "&before=" + url.QueryEscape(before)
		}
		var resp rawThreadsResponse
		if _, err := c.doJSON(ctx, mode, token, http.MethodGet, routeKey, channelID, path, false, nil, &resp); err != nil {
			return err
		}
		for _, t := range resp.Threads {
			add(t)
		}
		if !resp.HasMore || len(resp.Threads) == 0 {
			return nil
		}
		last := resp.Threads[len(resp.Threads)-1]
		if last.ThreadMetadata == nil || last.ThreadMetadata.ArchiveTimestamp == "" || last.ThreadMetadata.ArchiveTimestamp == before {
			return nil
		}
		before = last.ThreadMetadata.ArchiveTimestamp
	}
	return nil
}

type rawAttachment struct {
	ID           string  `json:"id"`
	Filename     string  `json:"filename"`
	Size         int64   `json:"size"`
	URL          string  `json:"url"`
	ProxyURL     string  `json:"proxy_url"`
	ContentType  string  `json:"content_type"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	DurationSecs float64 `json:"duration_secs"`
	Waveform     string  `json:"waveform"`
	Description  string  `json:"description"`
}

func decodeDiscordWaveform(b64 string) []float32 {
	s := strings.TrimSpace(b64)
	if s == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(s)
		if err != nil || len(raw) == 0 {
			return nil
		}
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]float32, len(raw))
	for i, b := range raw {
		out[i] = float32(b) / 255.0
	}
	return out
}

func isEmptySystemMessage(msgType int, content string, atts, embeds, stickers int, hasPoll bool) bool {
	if hasPoll {
		return false
	}
	switch msgType {
	case 0, 19, 20, 23:
		return false
	}
	return strings.TrimSpace(content) == "" && atts == 0 && embeds == 0 && stickers == 0
}

func uniqueAttRef(seen map[string]struct{}, base string, idx int) string {
	ref := base
	if _, dup := seen[ref]; dup {
		ref = fmt.Sprintf("%s-%d", base, idx)
		for suffix := 1; ; suffix++ {
			if _, stillDup := seen[ref]; !stillDup {
				break
			}
			ref = fmt.Sprintf("%s-%d-%d", base, idx, suffix)
		}
	}
	seen[ref] = struct{}{}
	return ref
}

type rawEmbed struct {
	Type        string `json:"type"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Author      *struct {
		Name string `json:"name"`
	} `json:"author"`
	Provider *struct {
		Name string `json:"name"`
	} `json:"provider"`
	Footer *struct {
		Text string `json:"text"`
	} `json:"footer"`
	Fields []struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Inline bool   `json:"inline"`
	} `json:"fields"`
	Image *struct {
		URL string `json:"url"`
	} `json:"image"`
	Thumbnail *struct {
		URL string `json:"url"`
	} `json:"thumbnail"`
	Video *struct {
		URL string `json:"url"`
	} `json:"video"`
}

type rawPoll struct {
	Question struct {
		Text string `json:"text"`
	} `json:"question"`
	Answers []struct {
		AnswerID  int `json:"answer_id"`
		PollMedia struct {
			Text  string `json:"text"`
			Emoji *struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"emoji"`
		} `json:"poll_media"`
	} `json:"answers"`
	Expiry           string `json:"expiry"`
	AllowMultiselect bool   `json:"allow_multiselect"`
	Results          *struct {
		IsFinalized  bool `json:"is_finalized"`
		AnswerCounts []struct {
			ID    int `json:"id"`
			Count int `json:"count"`
		} `json:"answer_counts"`
	} `json:"results"`
}

func (p *rawPoll) toNormalized() *importer.NormalizedPoll {
	if p == nil {
		return nil
	}
	q := strings.TrimSpace(p.Question.Text)
	if q == "" && len(p.Answers) == 0 {
		return nil
	}
	voteByID := make(map[int]int)
	totalVotes := 0
	finalized := false
	if p.Results != nil {
		finalized = p.Results.IsFinalized
		for _, c := range p.Results.AnswerCounts {
			voteByID[c.ID] = c.Count
			if c.Count > 0 {
				totalVotes += c.Count
			}
		}
	}
	answers := make([]importer.NormalizedPollAnswer, 0, len(p.Answers))
	for _, a := range p.Answers {
		emoji := ""
		if a.PollMedia.Emoji != nil {
			emoji = a.PollMedia.Emoji.Name
		}
		answers = append(answers, importer.NormalizedPollAnswer{
			ID:    a.AnswerID,
			Text:  a.PollMedia.Text,
			Emoji: emoji,
			Votes: voteByID[a.AnswerID],
		})
	}
	return &importer.NormalizedPoll{
		Question:    q,
		Answers:     answers,
		TotalVotes:  totalVotes,
		Finalized:   finalized,
		MultiSelect: p.AllowMultiselect,
		Expiry:      p.Expiry,
	}
}

type rawStickerItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	FormatType int    `json:"format_type"`
}

type rawReaction struct {
	Count int `json:"count"`
	Emoji struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"emoji"`
}

type rawMessageRef struct {
	Type      int    `json:"type"`
	MessageID string `json:"message_id"`
	ChannelID string `json:"channel_id"`
	GuildID   string `json:"guild_id"`
}

type rawCall struct {
	Participants   []string `json:"participants"`
	EndedTimestamp *string  `json:"ended_timestamp"`
}

func formatCallSummary(c *rawCall, startedAt time.Time) string {
	if c == nil {
		return ""
	}
	var details []string
	if c.EndedTimestamp != nil && strings.TrimSpace(*c.EndedTimestamp) != "" {
		endedAt := parseDiscordTimestamp(*c.EndedTimestamp)
		if !endedAt.IsZero() && !startedAt.IsZero() && endedAt.After(startedAt) {
			d := endedAt.Sub(startedAt).Round(time.Second)
			if d > 0 {
				details = append(details, d.String())
			}
		}
	}
	if n := len(c.Participants); n > 0 {
		if n == 1 {
			details = append(details, "1 participant")
		} else {
			details = append(details, fmt.Sprintf("%d participants", n))
		}
	}
	if len(details) > 0 {
		return fmt.Sprintf("Started a call (%s)", strings.Join(details, " · "))
	}
	return "Started a call"
}

type rawMessageSnapshot struct {
	Message struct {
		Content     string           `json:"content"`
		Attachments []rawAttachment  `json:"attachments"`
		Embeds      []rawEmbed       `json:"embeds"`
		Stickers    []rawStickerItem `json:"sticker_items"`
		StickersAlt []rawStickerItem `json:"stickers"`
		Poll        *rawPoll         `json:"poll"`
	} `json:"message"`
}

type rawMessage struct {
	ID                string               `json:"id"`
	ChannelID         string               `json:"channel_id"`
	GuildID           string               `json:"guild_id"`
	Author            rawUser              `json:"author"`
	WebhookID         string               `json:"webhook_id"`
	Content           string               `json:"content"`
	Timestamp         string               `json:"timestamp"`
	EditedTimestamp   *string              `json:"edited_timestamp"`
	Pinned            bool                 `json:"pinned"`
	Type              int                  `json:"type"`
	Flags             int                  `json:"flags"`
	Hit               bool                 `json:"hit"`
	MentionEveryone   bool                 `json:"mention_everyone"`
	Mentions          []rawUser            `json:"mentions"`
	MentionRoles      []string             `json:"mention_roles"`
	Attachments       []rawAttachment      `json:"attachments"`
	Embeds            []rawEmbed           `json:"embeds"`
	StickerItems      []rawStickerItem     `json:"sticker_items"`
	Reactions         []rawReaction        `json:"reactions"`
	Poll              *rawPoll             `json:"poll"`
	Call              *rawCall             `json:"call"`
	MessageReference  *rawMessageRef       `json:"message_reference"`
	ReferencedMessage *rawMessage          `json:"referenced_message"`
	MessageSnapshots  []rawMessageSnapshot `json:"message_snapshots"`
}

func (m rawMessage) toNormalized(guildID string, maps importer.ResolveMaps, now time.Time) importer.NormalizedMessage {
	if maps.Users == nil {
		maps.Users = make(map[string]string)
	}
	if m.Author.ID != "" {
		maps.Users[m.Author.ID] = firstNonEmpty(m.Author.GlobalName, m.Author.Username)
	}
	mentionIDs := make([]string, 0, len(m.Mentions))
	for _, u := range m.Mentions {
		if u.ID != "" {
			mentionIDs = append(mentionIDs, u.ID)
			if name := firstNonEmpty(u.GlobalName, u.Username); name != "" {
				maps.Users[u.ID] = name
			}
		}
	}

	rawContent := m.Content
	rawAtts := slices.Clone(m.Attachments)
	rawEmbeds := slices.Clone(m.Embeds)
	rawStickers := slices.Clone(m.StickerItems)
	poll := m.Poll.toNormalized()
	forwarded := (m.Flags&(1<<14)) != 0 || len(m.MessageSnapshots) > 0
	for _, snap := range m.MessageSnapshots {
		if snap.Message.Content != "" {
			if rawContent != "" {
				rawContent += "\n\n" + snap.Message.Content
			} else {
				rawContent = snap.Message.Content
			}
		}
		rawAtts = append(rawAtts, snap.Message.Attachments...)
		rawEmbeds = append(rawEmbeds, snap.Message.Embeds...)
		rawStickers = append(rawStickers, snap.Message.Stickers...)
		rawStickers = append(rawStickers, snap.Message.StickersAlt...)
		if poll == nil && snap.Message.Poll != nil {
			poll = snap.Message.Poll.toNormalized()
		}
	}

	ts := parseDiscordTimestamp(m.Timestamp)
	var low22 uint32
	if sf, err := ParseSnowflake(m.ID); err == nil {
		low22 = SnowflakeLow22(sf)
		if ts.IsZero() {
			ts = SnowflakeTime(sf)
		}
	}
	if m.Type == 3 && m.Call != nil && strings.TrimSpace(rawContent) == "" {
		rawContent = formatCallSummary(m.Call, ts)
	}
	var editedAt *time.Time
	if m.EditedTimestamp != nil && *m.EditedTimestamp != "" {
		if et := parseDiscordTimestamp(*m.EditedTimestamp); !et.IsZero() {
			editedAt = &et
		}
	}

	content := importer.NormalizeDiscordMarkdown(rawContent, maps)

	embeds := make([]importer.NormalizedEmbed, 0, len(rawEmbeds))
	for _, e := range rawEmbeds {
		safeURL := sanitizeHTTPURL(e.URL)
		ne := importer.NormalizedEmbed{
			Type:        e.Type,
			URL:         safeURL,
			Title:       e.Title,
			Description: e.Description,
			Domain:      importer.ExtractDomain(safeURL),
		}
		if e.Author != nil {
			ne.AuthorName = e.Author.Name
		}
		if e.Provider != nil {
			ne.Provider = e.Provider.Name
		}
		if e.Footer != nil {
			ne.Footer = e.Footer.Text
		}
		if len(e.Fields) > 0 {
			ne.Fields = make([]importer.EmbedField, 0, len(e.Fields))
			for _, f := range e.Fields {
				if f.Name == "" && f.Value == "" {
					continue
				}
				ne.Fields = append(ne.Fields, importer.EmbedField{
					Name:   f.Name,
					Value:  f.Value,
					Inline: f.Inline,
				})
			}
		}
		if e.Image != nil {
			ne.ImageURL = sanitizeHTTPURL(e.Image.URL)
		}
		if e.Thumbnail != nil {
			ne.ThumbURL = sanitizeHTTPURL(e.Thumbnail.URL)
		}
		if e.Video != nil {
			ne.VideoURL = sanitizeHTTPURL(e.Video.URL)
		}
		embeds = append(embeds, ne)
	}

	atts := make([]importer.NormalizedAttachment, 0, len(rawAtts))
	seenRef := make(map[string]struct{}, len(rawAtts))
	for i, a := range rawAtts {
		attID := a.ID
		if attID == "" {
			attID = strconv.Itoa(i)
		}
		expAt, expired := ParseCDNExpiry(a.URL, now)
		status := importer.MediaStatusCDNLive
		if expired {
			status = importer.MediaStatusCDNExpired
		}
		var durMs int64
		if a.DurationSecs > 0 {
			durMs = int64(math.Round(a.DurationSecs * 1000))
		}
		atts = append(atts, importer.NormalizedAttachment{
			Ref:         uniqueAttRef(seenRef, m.ID+":"+attID, i),
			ID:          attID,
			Filename:    a.Filename,
			Size:        a.Size,
			ContentType: a.ContentType,
			Width:       a.Width,
			Height:      a.Height,
			DurationMs:  durMs,
			Waveform:    decodeDiscordWaveform(a.Waveform),
			Description: a.Description,
			URL:         a.URL,
			BaseURL:     StripCDNQuery(a.URL),
			ExpiresAt:   expAt,
			MediaStatus: status,
		})
	}

	stickers := make([]importer.NormalizedSticker, 0, len(rawStickers))
	for _, s := range rawStickers {
		ext := "png"
		if s.FormatType == 4 {
			ext = "gif"
		}
		stickers = append(stickers, importer.NormalizedSticker{
			ID:         s.ID,
			Name:       s.Name,
			FormatType: s.FormatType,
			URL:        fmt.Sprintf("https://media.discordapp.net/stickers/%s.%s", s.ID, ext),
		})
	}

	reactions := make([]importer.NormalizedReaction, 0, len(m.Reactions))
	for _, r := range m.Reactions {
		reactions = append(reactions, importer.NormalizedReaction{
			Emoji:   r.Emoji.Name,
			EmojiID: r.Emoji.ID,
			Count:   r.Count,
		})
	}

	var replyTo *importer.NormalizedReplyRef
	if m.MessageReference != nil && m.MessageReference.MessageID != "" && m.MessageReference.Type != 1 {
		replyTo = &importer.NormalizedReplyRef{
			MessageID: m.MessageReference.MessageID,
			ChannelID: m.MessageReference.ChannelID,
			GuildID:   m.MessageReference.GuildID,
		}
		if m.ReferencedMessage != nil {
			ra := m.ReferencedMessage.Author.toAuthor(m.ReferencedMessage.WebhookID)
			replyTo.AuthorID = ra.ID
			replyTo.AuthorName = ra.BestName()
			replyTo.Excerpt = truncateExcerpt(importer.NormalizeDiscordMarkdown(m.ReferencedMessage.Content, maps), 140)
		}
	}

	gid := firstNonEmpty(m.GuildID, guildID)
	jumpGuild := gid
	if jumpGuild == "" {
		jumpGuild = "@me"
	}
	jumpURL := ""
	if m.ChannelID != "" && m.ID != "" {
		jumpURL = fmt.Sprintf("https://discord.com/channels/%s/%s/%s", jumpGuild, m.ChannelID, m.ID)
	}

	links, domains := importer.ExtractLinks(content, embeds)

	return importer.NormalizedMessage{
		ID:              m.ID,
		Provider:        "discord",
		GuildID:         gid,
		ChannelID:       m.ChannelID,
		ChannelName:     maps.Channels[m.ChannelID],
		Author:          m.Author.toAuthor(m.WebhookID),
		Content:         content,
		RawContent:      rawContent,
		Timestamp:       ts,
		EditedAt:        editedAt,
		Pinned:          m.Pinned,
		MessageType:     m.Type,
		Flags:           m.Flags,
		SnowflakeLow22:  low22,
		JumpURL:         jumpURL,
		MentionIDs:      mentionIDs,
		MentionRoleIDs:  m.MentionRoles,
		MentionEveryone: m.MentionEveryone,
		Links:           links,
		Domains:         domains,
		Attachments:     atts,
		Embeds:          embeds,
		Stickers:        stickers,
		Reactions:       reactions,
		Poll:            poll,
		ReplyTo:         replyTo,
		Forwarded:       forwarded,
	}
}

func (c *Client) GetChannelMessages(ctx context.Context, mode, token, channelID, before, after string, limit int) ([]rawMessage, error) {
	if before != "" && after != "" {
		return nil, errors.New("discord channel history forbids passing both before and after")
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	if before != "" {
		q.Set("before", before)
	}
	if after != "" {
		q.Set("after", after)
	}
	path := fmt.Sprintf("/channels/%s/messages?%s", url.PathEscape(channelID), q.Encode())
	var msgs []rawMessage
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /channels/{id}/messages", channelID, path, false, nil, &msgs); err != nil {
		return nil, err
	}
	return msgs, nil
}

func (c *Client) GetMessage(ctx context.Context, mode, token, channelID, messageID string) (rawMessage, error) {
	path := fmt.Sprintf("/channels/%s/messages/%s", url.PathEscape(channelID), url.PathEscape(messageID))
	var msg rawMessage
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /channels/{id}/messages/{message_id}", channelID, path, false, nil, &msg); err != nil {
		return rawMessage{}, err
	}
	return msg, nil
}

type SearchParams struct {
	ChannelIDs    []string
	AuthorIDs     []string
	MentionIDs    []string
	Pinned        *bool
	Has           []string
	LinkHostnames []string
	Content       string
	MinID         string
	MaxID         string
}

type SearchResponse struct {
	TotalResults int
	Hits         []rawMessage
	Threads      map[string]importer.ThreadInfo
}

type rawSearchResponse struct {
	TotalResults int            `json:"total_results"`
	Messages     [][]rawMessage `json:"messages"`
	Threads      []rawChannel   `json:"threads"`
}

func buildSearchQuery(p SearchParams) string {
	q := url.Values{}
	q.Set("include_nsfw", "true")
	q.Set("sort_by", "timestamp")
	q.Set("sort_order", "desc")
	for _, cid := range p.ChannelIDs {
		if cid != "" {
			q.Add("channel_id", cid)
		}
	}
	for _, aid := range p.AuthorIDs {
		if aid != "" {
			q.Add("author_id", aid)
		}
	}
	for _, mid := range p.MentionIDs {
		if mid != "" {
			q.Add("mentions", mid)
		}
	}
	if p.Pinned != nil {
		if *p.Pinned {
			q.Set("pinned", "true")
		} else {
			q.Set("pinned", "false")
		}
	}
	for _, h := range p.Has {
		if mapped := mapHasToDiscordSearch(h); mapped != "" {
			q.Add("has", mapped)
		}
	}
	for _, dom := range p.LinkHostnames {
		if nd := importer.NormalizeDomain(dom); nd != "" {
			q.Add("link_hostname", nd)
		}
	}
	if strings.TrimSpace(p.Content) != "" {
		q.Set("content", strings.TrimSpace(p.Content))
	}
	if p.MinID != "" {
		q.Set("min_id", p.MinID)
	}
	if p.MaxID != "" {
		q.Set("max_id", p.MaxID)
	}
	return q.Encode()
}

func mapHasToDiscordSearch(h string) string {
	switch strings.ToLower(strings.TrimSpace(h)) {
	case "link", "links":
		return "link"
	case "image", "images":
		return "image"
	case "video", "videos":
		return "video"
	case "audio", "sound":
		return "sound"
	case "file", "files":
		return "file"
	case "embed", "embeds":
		return "embed"
	case "sticker", "stickers":
		return "sticker"
	default:
		return ""
	}
}

func parseSearchResponse(raw rawSearchResponse) SearchResponse {
	res := SearchResponse{
		TotalResults: raw.TotalResults,
		Hits:         make([]rawMessage, 0, len(raw.Messages)),
	}
	for _, group := range raw.Messages {
		if len(group) == 0 {
			continue
		}
		picked := group[0]
		for _, m := range group {
			if m.Hit {
				picked = m
				break
			}
		}
		res.Hits = append(res.Hits, picked)
	}
	if len(raw.Threads) > 0 {
		res.Threads = make(map[string]importer.ThreadInfo, len(raw.Threads))
		for _, t := range raw.Threads {
			if t.ID != "" {
				res.Threads[t.ID] = t.toThreadInfo()
			}
		}
	}
	return res
}

func (c *Client) SearchGuildMessages(ctx context.Context, mode, token, guildID string, params SearchParams) (SearchResponse, error) {
	path := fmt.Sprintf("/guilds/%s/messages/search?%s", url.PathEscape(guildID), buildSearchQuery(params))
	var raw rawSearchResponse
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /guilds/{id}/messages/search", guildID, path, true, nil, &raw); err != nil {
		return SearchResponse{}, err
	}
	return parseSearchResponse(raw), nil
}

func (c *Client) SearchDMMessages(ctx context.Context, mode, token, channelID string, params SearchParams) (SearchResponse, error) {
	if mode != importer.ModeAPIUser {
		return SearchResponse{}, fmt.Errorf("%w: DM search requires api_user mode", importer.ErrForbidden)
	}
	// DM search scopes implicitly to channelID; do not send channel_id[] redundantly.
	params.ChannelIDs = nil
	path := fmt.Sprintf("/channels/%s/messages/search?%s", url.PathEscape(channelID), buildSearchQuery(params))
	var raw rawSearchResponse
	if _, err := c.doJSON(ctx, mode, token, http.MethodGet, "GET /channels/{id}/messages/search", channelID, path, true, nil, &raw); err != nil {
		return SearchResponse{}, err
	}
	return parseSearchResponse(raw), nil
}

type refreshURLsRequest struct {
	AttachmentURLs []string `json:"attachment_urls"`
}

type refreshURLsResponse struct {
	RefreshedURLs []struct {
		Original  string `json:"original"`
		Refreshed string `json:"refreshed"`
	} `json:"refreshed_urls"`
}

func (c *Client) RefreshCDNURLs(ctx context.Context, mode, token string, urls []string) (map[string]string, error) {
	unique := make([]string, 0, len(urls))
	seen := make(map[string]struct{}, len(urls))
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		unique = append(unique, u)
	}
	out := make(map[string]string, len(unique))
	for start := 0; start < len(unique); start += cdnRefreshChunkSize {
		end := min(start+cdnRefreshChunkSize, len(unique))
		var resp refreshURLsResponse
		if _, err := c.doJSON(ctx, mode, token, http.MethodPost, "POST /attachments/refresh-urls", "", "/attachments/refresh-urls", false, refreshURLsRequest{AttachmentURLs: unique[start:end]}, &resp); err != nil {
			return out, err
		}
		for _, item := range resp.RefreshedURLs {
			if item.Original != "" && item.Refreshed != "" {
				out[item.Original] = item.Refreshed
			}
		}
	}
	return out, nil
}

func (c *Client) openRemoteCDN(ctx context.Context, rawURL string) (io.ReadCloser, int64, string, error) {
	if err := c.ValidateCDNURL(rawURL); err != nil {
		return nil, 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, "", err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.cdnHTTPClient.Do(req)
	if err != nil {
		return nil, 0, "", err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone {
			return nil, 0, "", fmt.Errorf("%w: status %d", importer.ErrAttachmentExpired, resp.StatusCode)
		}
		return nil, 0, "", fmt.Errorf("cdn fetch failed: status %d", resp.StatusCode)
	}
	return resp.Body, resp.ContentLength, resp.Header.Get("Content-Type"), nil
}

func parseDiscordTimestamp(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999+00:00",
		"2006-01-02 15:04:05+00:00",
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func truncateExcerpt(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " "))
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
