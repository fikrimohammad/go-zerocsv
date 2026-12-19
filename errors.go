package zerocsv

import (
	"encoding/csv"
	"errors"
)

// Sentinel errors returned by Reader, Writer, and Record operations.
var (
	// ErrInvalidDelim is returned when an unsupported delimiter is configured
	// (see WithDelimiter).
	ErrInvalidDelim = errors.New("zerocsv: invalid field delimiter")

	// ErrEmptyRecord is returned when a record without fields is written or
	// scanned.
	ErrEmptyRecord = errors.New("zerocsv: empty record")

	// ErrRecordTooLarge is returned by Read or Write when a record is larger
	// than the maximum buffer size (see WithMaxBufferSize).
	ErrRecordTooLarge = errors.New("zerocsv: record larger than the maximum buffer size")

	// ErrBareQuote is returned when a bare '"' appears in a non-quoted field.
	// It is the value of encoding/csv. The Reader returns it inside a
	// *csv.ParseError. It is non-fatal, like encoding/csv: reading can
	// continue with the next line.
	ErrBareQuote = csv.ErrBareQuote

	// ErrQuote is returned for an extraneous or missing '"' in a quoted field.
	// It is the value of encoding/csv. The Reader returns it inside a
	// *csv.ParseError. It is non-fatal, like encoding/csv: reading can
	// continue with the next line.
	ErrQuote = csv.ErrQuote

	// ErrFieldCount is returned by Read or Write when a record's field count does
	// not match the expected number of fields (see WithFieldsPerRecord). It is
	// the value of encoding/csv. The Reader returns it inside a
	// *csv.ParseError; the Writer returns it as it is. It is non-fatal, like
	// encoding/csv: the record is still returned or written and reading or
	// writing can continue.
	ErrFieldCount = csv.ErrFieldCount

	// ErrNilDestination is returned by Record.Scan when a destination is nil.
	ErrNilDestination = errors.New("cannot scan into nil destination")

	// ErrNilDestinationPointer is returned by Record.Scan when a destination
	// is a typed nil pointer.
	ErrNilDestinationPointer = errors.New("destination pointer is nil")
)
