package mockprovider

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Faults is what goes wrong on purpose. Chances are from 0 to 1, per request.
type Faults struct {
	ServerError float64 // Answers 500, and delivers nothing.
	Drop        float64 // Delivers, then drops the connection without an answer.
	// Limit is the chance that a period starts in which the channel is refused with
	// 429. It lasts LimitFor.
	Limit    float64
	LimitFor time.Duration
}

// ReadFaults reads the settings. One that is missing means that this fault never
// happens.
func ReadFaults(setting func(name string) string) (Faults, error) {
	var faults Faults
	for _, percent := range []struct {
		name   string
		chance *float64
	}{
		{"PROVIDER_ERROR_PERCENT", &faults.ServerError},
		{"PROVIDER_DROP_PERCENT", &faults.Drop},
		{"PROVIDER_LIMIT_PERCENT", &faults.Limit},
	} {
		text := setting(percent.name)
		if text == "" {
			continue
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || !(value >= 0 && value <= 100) { // Written so that NaN is refused too.
			return Faults{}, fmt.Errorf("%s must be a number from 0 to 100, not %q", percent.name, text)
		}
		*percent.chance = value / 100
	}
	const name = "PROVIDER_LIMIT_SECONDS"
	if text := setting(name); text != "" {
		seconds, err := strconv.Atoi(text)
		if err != nil || seconds < 1 || seconds > 3600 {
			return Faults{}, fmt.Errorf("%s must be a whole number from 1 to 3600, not %q", name, text)
		}
		faults.LimitFor = time.Duration(seconds) * time.Second
	} else if faults.Limit > 0 {
		return Faults{}, fmt.Errorf("%s must be set when PROVIDER_LIMIT_PERCENT is", name)
	}
	return faults, nil
}

func happens(chance float64) bool { return rand.Float64() < chance }

// limitPeriod is the time in which a channel is refused.
type limitPeriod struct {
	mu     sync.Mutex
	until  time.Time
	asDate bool
}

// refuses reports whether the channel is refused now, and what Retry-After says. It
// takes turns between seconds and a date, because both are allowed.
func (p *limitPeriod) refuses(now time.Time, faults Faults) (retryAfter string, refused bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !now.Before(p.until) {
		if !happens(faults.Limit) {
			return "", false
		}
		p.until = now.Add(faults.LimitFor)
	}
	p.asDate = !p.asDate
	if !p.asDate {
		return strconv.Itoa(roundUp(p.until.Sub(now))), true
	}
	// A date has whole seconds. Rounding down would let the sender come back too early.
	return p.until.Add(time.Second - 1).UTC().Format(http.TimeFormat), true
}
