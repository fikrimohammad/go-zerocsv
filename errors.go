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

// WriteError is returned by Writer when a field cannot be written. It records
// where writing stopped so callers can find the bad input. Row is the 0-based
// index of the record among the records this Writer has accepted, so for a
// fresh Writer it indexes the rows slice given to WriteAll. Field is the
// 0-based index of the column within that record. Err is the cause: a
// FieldValuer error, ErrRecordTooLarge or an error from the underlying
// io.Writer. Use errors.Is or errors.As to inspect it.
//
// The message never includes the field's value, which may hold personal data.
//
// An error from the underlying io.Writer is reported at the field being
// written when the buffer was flushed; earlier buffered records may not have
// reached the io.Writer either.
type WriteError struct {
	Row   int
	Field int
	Err   error
}

func (e *WriteError) Error() string {
	return fmt.Sprintf("zerocsv: write record %d, field %d: %v", e.Row, e.Field, e.Err)
}

func (e *WriteError) Unwrap() error { return e.Err }
