package runner

import "time"

// The back-off between two attempts of a task (P-2): it starts at two seconds, doubles after
// every failed attempt and stops growing at a minute. There is no jitter.
const (
	backoffBase = 2 * time.Second
	backoffCap  = 60 * time.Second
)

// DefaultRetries is the number of attempts after the first that a failed task gets (--retries).
const DefaultRetries = 2

// Backoff is how long to wait after attempt n (counted from 1) has failed, before attempt n+1.
func Backoff(n int) time.Duration {
	d := backoffBase
	for i := 1; i < n && d < backoffCap; i++ {
		d *= 2
	}
	return min(d, backoffCap)
}
