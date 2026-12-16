package outbound

import (
	"math/rand/v2"
	"time"
)

// NextBackoff calculates an exponential backoff delay starting at base, doubled
// per zero-based attempt, capped at max, and jittered by +/- jitterFraction.
func NextBackoff(attempt int, base, max time.Duration, jitterFraction float64) time.Duration {
	if base <= 0 {
		base = time.Second
	}
	if max < base {
		max = base
	}
	if attempt < 0 {
		attempt = 0
	}

	delay := base
	for i := 0; i < attempt; i++ {
		if delay >= max {
			delay = max
			break
		}
		if delay > max/2 {
			delay = max
			break
		}
		delay *= 2
	}
	if delay > max {
		delay = max
	}

	if jitterFraction <= 0 {
		return delay
	}
	if jitterFraction > 0.5 {
		jitterFraction = 0.5
	}

	// Uniform random multiplier in [1 - jitterFraction, 1 + jitterFraction]
	scale := (1 - jitterFraction) + rand.Float64()*(2*jitterFraction)
	jittered := time.Duration(float64(delay) * scale)
	if jittered < time.Millisecond {
		return time.Millisecond
	}
	return jittered
}
