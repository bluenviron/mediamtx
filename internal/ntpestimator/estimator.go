// Package ntpestimator contains a NTP estimator.
package ntpestimator

import (
	"time"
)

const (
	maxTimeDifference = 5 * time.Second
)

var timeNow = time.Now

func multiplyAndDivide(v, m, d time.Duration) time.Duration {
	secs := v / d
	dec := v % d
	return (secs*m + dec*m/d)
}

// Estimator is a NTP estimator.
type Estimator struct {
	ClockRate int

	refNTP time.Time
	refPTS int64
}

var zero = time.Time{}

// Set makes the estimator continue from a known NTP.
func (e *Estimator) Set(pts int64, ntp time.Time) {
	e.refNTP = ntp
	e.refPTS = pts
}

// PTSAt returns the PTS that corresponds to a NTP.
func (e *Estimator) PTSAt(ntp time.Time) (int64, bool) {
	if e.refNTP.Equal(zero) {
		return 0, false
	}
	return e.refPTS + int64(multiplyAndDivide(ntp.Sub(e.refNTP), time.Duration(e.ClockRate), time.Second)), true
}

// Estimate returns estimated NTP.
func (e *Estimator) Estimate(pts int64) time.Time {
	now := timeNow()

	// do not store monotonic clock, in order to include
	// system clock changes into time differences
	now = now.Round(0)

	if e.refNTP.Equal(zero) {
		e.refNTP = now
		e.refPTS = pts
		return now
	}

	computed := e.refNTP.Add(multiplyAndDivide(time.Duration(pts-e.refPTS), time.Second, time.Duration(e.ClockRate)))

	if computed.After(now) || computed.Before(now.Add(-maxTimeDifference)) {
		e.refNTP = now
		e.refPTS = pts
		return now
	}

	return computed
}
