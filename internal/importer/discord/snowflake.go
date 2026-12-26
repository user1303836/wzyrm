package discord

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

const DiscordEpochMS int64 = 1420070400000

func ParseSnowflake(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty snowflake")
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid snowflake %q: %w", s, err)
	}
	return v, nil
}

func ParseSnowflakeNumber(n json.Number) (uint64, error) {
	return ParseSnowflake(n.String())
}

func ParseSnowflakeAny(v any) (string, error) {
	switch x := v.(type) {
	case string:
		if _, err := ParseSnowflake(x); err != nil {
			return "", err
		}
		return strings.TrimSpace(x), nil
	case json.Number:
		sf, err := ParseSnowflakeNumber(x)
		if err != nil {
			return "", err
		}
		return FormatSnowflake(sf), nil
	case uint64:
		return FormatSnowflake(x), nil
	case int64:
		if x < 0 {
			return "", fmt.Errorf("negative snowflake %d", x)
		}
		return FormatSnowflake(uint64(x)), nil
	default:
		return "", fmt.Errorf("unsupported snowflake type %T", v)
	}
}

func FormatSnowflake(sf uint64) string {
	return strconv.FormatUint(sf, 10)
}

func SnowflakeTime(sf uint64) time.Time {
	ms := int64(sf>>22) + DiscordEpochMS
	return time.UnixMilli(ms).UTC()
}

func SnowflakeLow22(sf uint64) uint32 {
	return uint32(sf & 0x3fffff)
}

const maxSnowflakeDeltaMS int64 = (1 << 42) - 1

func TimeToSnowflake(t time.Time) uint64 {
	ms := t.UTC().UnixMilli()
	if ms <= DiscordEpochMS {
		return 0
	}
	delta := ms - DiscordEpochMS
	if delta > maxSnowflakeDeltaMS {
		return math.MaxUint64
	}
	return uint64(delta) << 22
}

// InclusiveAfterToMinID converts an inclusive lower timestamp into Discord's
// strictly exclusive min_id / after bound (clamped at 0).
func InclusiveAfterToMinID(t time.Time) uint64 {
	sf := TimeToSnowflake(t)
	if sf == 0 {
		return 0
	}
	return sf - 1
}

// InclusiveBeforeToMaxID converts an inclusive upper timestamp into Discord's
// strictly exclusive max_id / before bound so all low-22 bits in that ms match.
func InclusiveBeforeToMaxID(t time.Time) uint64 {
	ms := t.UTC().UnixMilli()
	if ms < DiscordEpochMS {
		return 0
	}
	delta := ms - DiscordEpochMS
	if delta >= maxSnowflakeDeltaMS {
		return math.MaxUint64
	}
	return uint64(delta+1) << 22
}

func DateBoundsToSnowflakes(afterTS, beforeTS string) (minID string, maxID string, err error) {
	var afterT, beforeT time.Time
	hasAfter := strings.TrimSpace(afterTS) != ""
	hasBefore := strings.TrimSpace(beforeTS) != ""
	if hasAfter {
		afterT, err = importer.ParseFilterTime(afterTS, false)
		if err != nil {
			return "", "", fmt.Errorf("after_ts: %w", err)
		}
		minID = FormatSnowflake(InclusiveAfterToMinID(afterT))
	}
	if hasBefore {
		beforeT, err = importer.ParseFilterTime(beforeTS, true)
		if err != nil {
			return "", "", fmt.Errorf("before_ts: %w", err)
		}
		maxID = FormatSnowflake(InclusiveBeforeToMaxID(beforeT))
	}
	if hasAfter && hasBefore && afterT.After(beforeT) {
		return "", "", fmt.Errorf("invalid date range: after_ts (%s) is after before_ts (%s)", afterTS, beforeTS)
	}
	return minID, maxID, nil
}

// SnapshotMaxID computes M_newest + 1 so an exclusive max_id snapshot still includes M_newest.
func SnapshotMaxID(newestID string) (string, error) {
	sf, err := ParseSnowflake(newestID)
	if err != nil {
		return "", err
	}
	if sf == math.MaxUint64 {
		return FormatSnowflake(sf), nil
	}
	return FormatSnowflake(sf + 1), nil
}

func CompareSnowflakes(a, b string) int {
	ua, errA := ParseSnowflake(a)
	ub, errB := ParseSnowflake(b)
	if errA == nil && errB == nil {
		switch {
		case ua < ub:
			return -1
		case ua > ub:
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(a, b)
}
