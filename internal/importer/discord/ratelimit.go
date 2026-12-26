package discord

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

type RateLimiterConfig struct {
	Mode                string
	GlobalRPS           int
	InvalidLimit        int
	InvalidWindow       time.Duration
	ForbiddenTTL        time.Duration
	UserHistoryMinDelay time.Duration
	UserHistoryMaxDelay time.Duration
	UserSearchMinDelay  time.Duration
	UserSearchMaxDelay  time.Duration
	MaxJitter           time.Duration
	Now                 func() time.Time
	Sleep               func(ctx context.Context, d time.Duration) error
	RandInt63n          func(n int64) int64
}

type bucketKey struct {
	bucket string
	major  string
}

type bucketState struct {
	limit     int
	remaining int
	resetAt   time.Time
	known     bool
}

type RateLimiter struct {
	cfg RateLimiterConfig

	mu             sync.Mutex
	routeToBucket  map[string]string
	buckets        map[bucketKey]*bucketState
	globalReqs     []time.Time
	globalResetAt  time.Time
	invalidReqs    []time.Time
	authFailed     bool
	forbidden      map[string]time.Time
	nextUserSlotAt time.Time
}

func NewRateLimiter(cfg RateLimiterConfig) *RateLimiter {
	if cfg.GlobalRPS <= 0 {
		cfg.GlobalRPS = 50
	}
	if cfg.InvalidLimit <= 0 {
		// Well below Cloudflare's 10,000 invalid requests per 10m IP-ban threshold.
		cfg.InvalidLimit = 500
	}
	if cfg.InvalidWindow <= 0 {
		cfg.InvalidWindow = 10 * time.Minute
	}
	if cfg.ForbiddenTTL <= 0 {
		cfg.ForbiddenTTL = 10 * time.Minute
	}
	if cfg.UserHistoryMinDelay <= 0 {
		cfg.UserHistoryMinDelay = 600 * time.Millisecond
	}
	if cfg.UserHistoryMaxDelay <= 0 {
		cfg.UserHistoryMaxDelay = 1200 * time.Millisecond
	}
	if cfg.UserSearchMinDelay <= 0 {
		cfg.UserSearchMinDelay = 1500 * time.Millisecond
	}
	if cfg.UserSearchMaxDelay <= 0 {
		cfg.UserSearchMaxDelay = 2500 * time.Millisecond
	}
	if cfg.MaxJitter == 0 {
		cfg.MaxJitter = 150 * time.Millisecond
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = defaultSleep
	}
	if cfg.RandInt63n == nil {
		cfg.RandInt63n = rand.Int64N
	}
	return &RateLimiter{
		cfg:           cfg,
		routeToBucket: make(map[string]string),
		buckets:       make(map[bucketKey]*bucketState),
		forbidden:     make(map[string]time.Time),
	}
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (rl *RateLimiter) jitter(maxD time.Duration) time.Duration {
	if maxD <= 0 {
		return 0
	}
	return time.Duration(rl.cfg.RandInt63n(int64(maxD) + 1))
}

func (rl *RateLimiter) randomBetween(minD, maxD time.Duration) time.Duration {
	if maxD <= minD {
		return minD
	}
	return minD + time.Duration(rl.cfg.RandInt63n(int64(maxD-minD)+1))
}

func (rl *RateLimiter) pruneInvalidLocked(now time.Time) {
	cutoff := now.Add(-rl.cfg.InvalidWindow)
	keep := rl.invalidReqs[:0]
	for _, ts := range rl.invalidReqs {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	rl.invalidReqs = keep
}

func (rl *RateLimiter) pruneGlobalLocked(now time.Time) {
	cutoff := now.Add(-time.Second)
	keep := rl.globalReqs[:0]
	for _, ts := range rl.globalReqs {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	rl.globalReqs = keep
}

func (rl *RateLimiter) Wait(ctx context.Context, routeKey, majorParam string, isSearch bool) error {
	for {
		rl.mu.Lock()
		now := rl.cfg.Now()

		if rl.authFailed {
			rl.mu.Unlock()
			return importer.ErrAuthFailed
		}
		rl.pruneInvalidLocked(now)
		if len(rl.invalidReqs) >= rl.cfg.InvalidLimit {
			cnt := len(rl.invalidReqs)
			rl.mu.Unlock()
			return &importer.ErrInvalidRequestBrake{
				Count:  cnt,
				Limit:  rl.cfg.InvalidLimit,
				Window: rl.cfg.InvalidWindow,
			}
		}

		var waitDur time.Duration
		if rl.globalResetAt.After(now) {
			waitDur = max(waitDur, rl.globalResetAt.Sub(now))
		}

		rl.pruneGlobalLocked(now)
		if len(rl.globalReqs) >= rl.cfg.GlobalRPS {
			oldest := rl.globalReqs[0]
			if d := oldest.Add(time.Second).Sub(now); d > waitDur {
				waitDur = d
			}
		}

		bName := routeKey
		if mapped, ok := rl.routeToBucket[routeKey]; ok && mapped != "" {
			bName = mapped
		}
		bk := bucketKey{bucket: bName, major: majorParam}
		if st, ok := rl.buckets[bk]; ok && st.known {
			if st.resetAt.After(now) && st.remaining <= 0 {
				if d := st.resetAt.Sub(now); d > waitDur {
					waitDur = d
				}
			} else if !st.resetAt.After(now) && st.limit > 0 {
				st.remaining = st.limit
			}
		}

		if rl.cfg.Mode == importer.ModeAPIUser && rl.nextUserSlotAt.After(now) {
			if d := rl.nextUserSlotAt.Sub(now); d > waitDur {
				waitDur = d
			}
		}

		if waitDur > 0 {
			rl.mu.Unlock()
			if err := rl.cfg.Sleep(ctx, waitDur); err != nil {
				return err
			}
			continue
		}

		rl.globalReqs = append(rl.globalReqs, now)
		if st, ok := rl.buckets[bk]; ok && st.known && st.remaining > 0 {
			st.remaining--
		}
		if rl.cfg.Mode == importer.ModeAPIUser {
			var spacing time.Duration
			if isSearch {
				spacing = rl.randomBetween(rl.cfg.UserSearchMinDelay, rl.cfg.UserSearchMaxDelay)
			} else {
				spacing = rl.randomBetween(rl.cfg.UserHistoryMinDelay, rl.cfg.UserHistoryMaxDelay)
			}
			rl.nextUserSlotAt = now.Add(spacing)
		}
		rl.mu.Unlock()
		return nil
	}
}

func headerGet(h http.Header, key string) string {
	if h == nil {
		return ""
	}
	if v := h.Get(key); v != "" {
		return v
	}
	if vals := h[key]; len(vals) > 0 {
		return vals[0]
	}
	return ""
}

// ObserveResponse updates bucket timing strictly from X-RateLimit-Reset-After
// (never wall-clock X-RateLimit-Reset) and tracks invalid requests for the Cloudflare brake.
func (rl *RateLimiter) ObserveResponse(routeKey, majorParam string, status int, headers http.Header, bodyRetryAfterSec float64) (retryAfter time.Duration, isGlobal bool, isShared bool) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.cfg.Now()

	bucketHash := strings.TrimSpace(headerGet(headers, "X-RateLimit-Bucket"))
	if bucketHash != "" {
		rl.routeToBucket[routeKey] = bucketHash
	}
	bName := routeKey
	if bucketHash != "" {
		bName = bucketHash
	} else if mapped, ok := rl.routeToBucket[routeKey]; ok && mapped != "" {
		bName = mapped
	}
	bk := bucketKey{bucket: bName, major: majorParam}

	if headers != nil {
		resetAfterStr := strings.TrimSpace(headerGet(headers, "X-RateLimit-Reset-After"))
		remStr := strings.TrimSpace(headerGet(headers, "X-RateLimit-Remaining"))
		limStr := strings.TrimSpace(headerGet(headers, "X-RateLimit-Limit"))
		if resetAfterStr != "" || remStr != "" || limStr != "" {
			st := rl.buckets[bk]
			if st == nil {
				st = &bucketState{}
				rl.buckets[bk] = st
			}
			if lim, err := strconv.Atoi(limStr); err == nil && lim > 0 {
				st.limit = lim
			}
			if rem, err := strconv.Atoi(remStr); err == nil && rem >= 0 {
				st.remaining = rem
				st.known = true
			}
			if sec, err := strconv.ParseFloat(resetAfterStr, 64); err == nil && sec >= 0 {
				resetAt := now.Add(time.Duration(sec*float64(time.Second)) + rl.jitter(rl.cfg.MaxJitter))
				if resetAt.After(st.resetAt) || st.remaining == 0 {
					st.resetAt = resetAt
				}
				st.known = true
			}
		}
	}

	switch status {
	case http.StatusUnauthorized:
		rl.authFailed = true
		rl.invalidReqs = append(rl.invalidReqs, now)
		rl.pruneInvalidLocked(now)
	case http.StatusForbidden:
		rl.invalidReqs = append(rl.invalidReqs, now)
		rl.pruneInvalidLocked(now)
	case http.StatusTooManyRequests:
		scope := ""
		if headers != nil {
			scope = strings.TrimSpace(headerGet(headers, "X-RateLimit-Scope"))
			isGlobal = strings.EqualFold(strings.TrimSpace(headerGet(headers, "X-RateLimit-Global")), "true")
		}
		isShared = strings.EqualFold(scope, "shared")
		if !isShared {
			rl.invalidReqs = append(rl.invalidReqs, now)
			rl.pruneInvalidLocked(now)
		}

		waitSec := bodyRetryAfterSec
		if waitSec <= 0 && headers != nil {
			if s := strings.TrimSpace(headerGet(headers, "Retry-After")); s != "" {
				if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
					waitSec = v
				}
			}
		}
		if waitSec <= 0 && headers != nil {
			if s := strings.TrimSpace(headerGet(headers, "X-RateLimit-Reset-After")); s != "" {
				if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
					waitSec = v
				}
			}
		}
		if waitSec <= 0 {
			waitSec = 1.0
		}
		retryAfter = time.Duration(waitSec*float64(time.Second)) + rl.jitter(rl.cfg.MaxJitter)
		if isGlobal {
			rl.globalResetAt = now.Add(retryAfter)
		} else {
			st := rl.buckets[bk]
			if st == nil {
				st = &bucketState{}
				rl.buckets[bk] = st
			}
			st.known = true
			st.remaining = 0
			st.resetAt = now.Add(retryAfter)
		}
	}
	return retryAfter, isGlobal, isShared
}

func (rl *RateLimiter) Sleep(ctx context.Context, d time.Duration) error {
	return rl.cfg.Sleep(ctx, d)
}

func (rl *RateLimiter) Now() time.Time {
	return rl.cfg.Now()
}

func (rl *RateLimiter) MarkForbidden(resourceKey string) {
	if resourceKey == "" {
		return
	}
	rl.mu.Lock()
	rl.forbidden[resourceKey] = rl.cfg.Now().Add(rl.cfg.ForbiddenTTL)
	rl.mu.Unlock()
}

func (rl *RateLimiter) IsForbidden(resourceKey string) bool {
	if resourceKey == "" {
		return false
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	exp, ok := rl.forbidden[resourceKey]
	if !ok {
		return false
	}
	if !exp.After(rl.cfg.Now()) {
		delete(rl.forbidden, resourceKey)
		return false
	}
	return true
}

// ResetAuthAndPermissions clears cached 401/403 state on re-probe so fixed tokens or
// permissions recover without daemon restart, while retaining invalidReqs for the Cloudflare brake.
func (rl *RateLimiter) ResetAuthAndPermissions() {
	rl.mu.Lock()
	rl.authFailed = false
	clear(rl.forbidden)
	rl.mu.Unlock()
}

func (rl *RateLimiter) IsAuthFailed() bool {
	rl.mu.Lock()
	v := rl.authFailed
	rl.mu.Unlock()
	return v
}

func (rl *RateLimiter) InvalidRequestCount() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.pruneInvalidLocked(rl.cfg.Now())
	return len(rl.invalidReqs)
}
