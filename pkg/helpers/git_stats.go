package helpers

import (
	"sync/atomic"
)

// GitStats counts the git transfers of a run.
type GitStats struct {
	// Clones, Fetches and Pushes count the git operations started, failed ones
	// included: a clone of an unreachable server counts too. The byte counts
	// tell what actually went over the wire.
	Clones  int64
	Fetches int64
	Pushes  int64
	// UpToDate counts the mirrorings that transferred nothing because the
	// destination already held every source ref.
	UpToDate int64
	// BytesReceived and BytesSent count the bytes the git connections carried,
	// on the wire (headers and TLS included).
	BytesReceived int64
	BytesSent     int64
}

// gitCounters holds the counters behind GitStatsSnapshot.
type gitCounters struct {
	clones        atomic.Int64
	fetches       atomic.Int64
	pushes        atomic.Int64
	upToDate      atomic.Int64
	bytesReceived atomic.Int64
	bytesSent     atomic.Int64
}

//nolint:gochecknoglobals // process-wide counters, like the git transport they observe
var gitStats gitCounters

// GitStatsSnapshot returns the git transfers made so far by the process.
func GitStatsSnapshot() GitStats {
	return GitStats{
		Clones:        gitStats.clones.Load(),
		Fetches:       gitStats.fetches.Load(),
		Pushes:        gitStats.pushes.Load(),
		UpToDate:      gitStats.upToDate.Load(),
		BytesReceived: gitStats.bytesReceived.Load(),
		BytesSent:     gitStats.bytesSent.Load(),
	}
}
