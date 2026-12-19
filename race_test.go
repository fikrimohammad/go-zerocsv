//go:build race

package zerocsv

// The race detector makes sync.Pool drop items at random, so allocation counts
// vary between runs.
func init() { raceEnabled = true }
