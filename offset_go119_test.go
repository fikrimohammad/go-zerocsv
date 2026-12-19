//go:build go1.19

package zerocsv

import "encoding/csv"

// stdInputOffset returns r.InputOffset(). ok is false before Go 1.19, which
// added it.
func stdInputOffset(r *csv.Reader) (offset int64, ok bool) {
	return r.InputOffset(), true
}
