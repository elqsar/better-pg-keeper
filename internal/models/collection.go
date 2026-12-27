package models

import "time"

// CollectionHealth reports whether data collection is working, as a whole and
// per collector.
type CollectionHealth struct {
	// LastSuccess is the latest cycle in which at least one collector
	// succeeded; zero if none has.
	LastSuccess time.Time
	// LastError is the error from the latest cycle, if anything in it failed.
	LastError string
	// Failing lists the collectors whose latest attempt failed, by name.
	Failing []CollectorFailure
}

// CollectorFailure describes a collector that is currently failing.
type CollectorFailure struct {
	Name string
	// Since is when the current run of failures started.
	Since time.Time
	Error string
}
