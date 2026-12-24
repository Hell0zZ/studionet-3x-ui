package service

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
)

var royalLifetime = regexp.MustCompile(`_lifetime-([1-9]|[1-5][0-9])m(_|$)`)

var dunarLifetime = regexp.MustCompile("-sesstime-([1-9][0-9]{0,3})(-|$)")

func (r RelayRequest) dunarWithoutLifetime() string {
	if strings.Count(r.Username, "-sesstime-") != 1 {
		return r.Username
	}
	return dunarLifetime.ReplaceAllString(r.Username, "$2")
}

func (r RelayRequest) royalMinutes() int {
	if r.IPDunarSession() != "" {
		if strings.Count(r.Username, "-sesstime-") != 1 {
			return 0
		}
		m := dunarLifetime.FindStringSubmatch(r.Username)
		if m == nil {
			return 0
		}
		minutes, _ := strconv.Atoi(m[1])
		return minutes
	}
	if r.RoyalSession() == "" || strings.Count(r.Password, "_lifetime-") != 1 {
		return 0
	}
	match := royalLifetime.FindStringSubmatch(r.Password)
	if match == nil {
		return 0
	}
	minutes, _ := strconv.Atoi(match[1])
	return minutes
}

// Compare every connection field, including all password bytes except a
// single recognized lifetime option. Missing, added and removed options
// are supported without treating malformed or duplicate options as valid.
func (r RelayRequest) onlyRoyalLifetimeChanged(next RelayRequest) bool {
	if r.IPDunarSession() != "" {
		return r.Protocol == next.Protocol && r.Host == next.Host && r.Port == next.Port && r.Password == next.Password &&
			r.Username != next.Username && next.IPDunarSession() != "" && r.dunarWithoutLifetime() == next.dunarWithoutLifetime()
	}
	if r.Protocol != next.Protocol || r.Host != next.Host || r.Port != next.Port ||
		r.Username != next.Username || r.Password == next.Password {
		return false
	}
	withoutLifetime := func(req RelayRequest) string {
		if req.royalMinutes() == 0 {
			return req.Password
		}
		return royalLifetime.ReplaceAllString(req.Password, "$2")
	}
	return withoutLifetime(r) == withoutLifetime(next)
}

func (l *StudioLine) updateRoyalLifetime(oldHash, hash string, minutes int) {
	now := time.Now()
	l.QualityProbeAt = max(l.QualityProbeAt, now.UnixMilli())
	q := l.Quality
	l.Quality = nil
	if l.LastExitHash != oldHash || l.LastExit == "" {
		l.LastExit, l.LastExitHash, l.RoyalStartedAt = "", "", 0
		return
	}
	l.LastExitHash = hash
	start := l.royalStart(l.LastExit, hash)
	if minutes == 0 || start <= 0 || q == nil || q.IP != l.LastExit || q.ExpectedCountry != l.Country ||
		q.Unavailable || !q.ExpiresAt.After(now) || q.CheckedAt.IsZero() || !q.ExpiresAt.After(q.CheckedAt) {
		return
	}
	// A failed runtime reload must restore the unmodified report.
	report := *q
	report.Until(start + int64(minutes)*time.Minute.Milliseconds())
	l.Quality = &report
}

// The proxy does not report the lease start. Keep our first observation
// for this upstream and IP, independently of subsequent DNS checks.
func (l *StudioLine) royalStart(ip, hash string) int64 {
	if hash == "" || (l.LastExitHash != "" && l.LastExitHash != hash) {
		return 0
	}
	if l.LastExit == ip && l.LastExitHash == hash && l.RoyalStartedAt > 0 {
		return l.RoyalStartedAt
	}
	// Before countdowns, the last full measurement was the only timestamp.
	if l.IP == ip {
		if checked, err := time.Parse(time.RFC3339, l.Checked); err == nil {
			return checked.UnixMilli() - int64(l.Millis)
		}
	}
	return 0
}

func (l *StudioLine) recordExit(ip, hash string, started int64) {
	if l.LastExit != ip || l.LastExitHash != hash {
		l.Quality = nil
		if hash != "" {
			// A slower quality lookup for the previous IP must not restore it.
			l.QualityProbeAt = max(l.QualityProbeAt, started)
		}
	}
	start := l.royalStart(ip, hash)
	if hash != "" && start == 0 {
		start = started
	}
	l.RoyalStartedAt = start
	l.LastExit, l.LastExitHash = ip, hash
}

// Testing a candidate on the create form already uses the session. Bridge
// the short gap until save without storing credentials or trusting client time.
type royalPreview struct {
	owner          int
	quality        *ipquality.Report
	measured       int64
	ip             string
	start, expires int64
}

var royalPreviews = struct {
	sync.Mutex
	byKey map[string]royalPreview
}{byKey: make(map[string]royalPreview)}

func (r RelayRequest) previewKey(owner int) string {
	return digest(strings.Join([]string{strconv.Itoa(owner), r.Protocol, strings.ToLower(r.Host), strconv.Itoa(r.Port), r.Username, r.Password}, "\x00"))
}

func (r RelayRequest) RememberRoyalPreview(owner int, ip string, at time.Time) {
	r.RememberRoyalQuality(owner, ip, at, nil)
}

func (r RelayRequest) RememberRoyalQuality(owner int, ip string, at time.Time, report *ipquality.Report) {
	minutes := r.royalMinutes()
	if owner <= 0 || ip == "" || (r.RoyalSession() == "" && r.IPDunarSession() == "") {
		return
	}
	knownLifetime := minutes > 0
	if !knownLifetime {
		// Bound the transfer window even if the vendor supplied no lifetime.
		minutes = 10
	}
	key := r.previewKey(owner)
	start := at.UnixMilli()
	royalPreviews.Lock()
	defer royalPreviews.Unlock()
	for k, v := range royalPreviews.byKey {
		if v.expires <= start {
			delete(royalPreviews.byKey, k)
		}
	}
	prev, ok := royalPreviews.byKey[key]
	if ok && prev.measured > start {
		return
	}
	if !ok && len(royalPreviews.byKey) >= 256 {
		for k := range royalPreviews.byKey {
			delete(royalPreviews.byKey, k)
			break
		}
	}
	v := royalPreview{owner: owner, ip: ip, start: start, measured: start, expires: at.Add(time.Duration(minutes) * time.Minute).UnixMilli()}
	if ok && prev.ip == ip {
		v.start, v.expires = prev.start, prev.expires
	}
	if report != nil && report.IP == ip && report.ExpectedCountry == r.Country {
		if knownLifetime {
			report.Until(v.expires)
		}
		v.quality = report
	}
	royalPreviews.byKey[key] = v
}

func (r RelayRequest) royalPreview(owner int) (royalPreview, bool) {
	royalPreviews.Lock()
	defer royalPreviews.Unlock()
	v, ok := royalPreviews.byKey[r.previewKey(owner)]
	return v, ok && v.expires > time.Now().UnixMilli()
}
