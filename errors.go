package zerocsv

import (
	"errors"
	"fmt"
)

// Sentinel errors returned by Reader, Writer, and Record operations.
var (
	// ErrInvalidDelim is returned when a delimiter that would corrupt the CSV
	// structure is configured on a Writer or Reader.
	ErrInvalidDelim = errors.New("zerocsv: invalid field delimiter")

	// ErrEmptyRecord is returned when attempting to write an empty record or scan a record with no fields.
	ErrEmptyRecord = errors.New("zerocsv: empty record")

	// ErrRecordTooLarge is returned by Read or Write when a record is larger than the
	// maximum buffer size configured with WithMaxBufferSize and therefore cannot be
	// parsed or written.
	ErrRecordTooLarge = errors.New("zerocsv: record larger than the maximum buffer size")

	// ErrBareQuote is returned when a bare '"' appears in a non-quoted field.
	ErrBareQuote = errors.New("bare \" in non-quoted field")

	// ErrQuote is returned for an extraneous or missing '"' in a quoted field.
	ErrQuote = errors.New("extraneous or missing \" in quoted-field")

	// ErrFieldCount is returned by Read or Write when a record's field count does
	// not match the expected number of fields (see WithFieldsPerRecord). It is
	// non-fatal, like encoding/csv: the record is still returned or written and
	// reading or writing can continue.
	ErrFieldCount = errors.New("wrong number of fields")

	// ErrNilDestination is returned by Record.Scan when a nil destination argument is provided.
	ErrNilDestination = errors.New("cannot scan into nil destination")

	// ErrNilDestinationPointer is returned by Record.Scan when a typed pointer destination is nil.
	ErrNilDestinationPointer = errors.New("destination pointer is nil")
)

// WriteError is returned by Writer.Write and WriteAll when a record fails to
// be written. It reports which record and field failed and wraps the
// underlying error, so errors.Is(err, ErrFieldCount) and similar checks keep
// working.
//
// Errors that do not belong to a record — ErrInvalidDelim from NewWriter and
// errors surfaced by Flush, whose buffered data may span many records — are
// returned unwrapped.
type WriteError struct {
	Row   int   // 1-based count of records passed to Write over the Writer's lifetime
	Field int   // 1-based field index, or 0 if the error concerns the whole record
	Err   error // the underlying error
}

func (e *WriteError) Error() string {
	if e.Field == 0 {
		return fmt.Sprintf("zerocsv: write row %d: %v", e.Row, e.Err)
	}
	return fmt.Sprintf("zerocsv: write row %d, field %d: %v", e.Row, e.Field, e.Err)
}

func (e *WriteError) Unwrap() error { return e.Err }
