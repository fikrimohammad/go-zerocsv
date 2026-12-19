package zerocsv

import (
	"sync"
	"unicode/utf8"
)

// DefaultDelimiter is the default field delimiter.
const DefaultDelimiter = ','

// DefaultBufferSize is the default initial buffer size in bytes.
const DefaultBufferSize = 4096

// Option configures a Writer or Reader at construction time.
type Option func(*options)

// options holds the configuration of Writers and Readers. Each ignores the
// fields that do not apply to it.
type options struct {
	delimiter       byte
	comment         byte
	trimSpace       bool
	useCRLF         bool
	lazyQuotes      bool
	fieldsPerRecord int
	maxBuf          int
	bufSize         int
}

func defaultOptions() options {
	return options{
		delimiter: DefaultDelimiter,
		bufSize:   DefaultBufferSize,
	}
}

// optionsPool holds options values for applyOptions. An Option receives a
// pointer, which makes its target escape to the heap.
var optionsPool = sync.Pool{New: func() any { return new(options) }}

// applyOptions returns the default options changed by opts.
func applyOptions(opts []Option) options {
	if len(opts) == 0 {
		return defaultOptions()
	}
	o := optionsPool.Get().(*options)
	*o = defaultOptions()
	for _, opt := range opts {
		opt(o)
	}
	result := *o
	optionsPool.Put(o)
	return result
}

// WithBufferSize sets the initial buffer size of the Writer or Reader to n
// bytes, limited by WithMaxBufferSize. A non-positive n uses
// DefaultBufferSize.
func WithBufferSize(n int) Option {
	return func(o *options) {
		if n > 0 {
			o.bufSize = n
		} else {
			o.bufSize = DefaultBufferSize
		}
	}
}

// WithDelimiter sets the field delimiter, for example ',' for CSV, '\t' for
// TSV, or ';' for semicolon-separated values. Only single ASCII bytes are
// supported. The NUL byte, '"', '\r', '\n' and any byte above '\x7f' are
// rejected: an invalid delimiter marks a Writer or Reader as failed, and Read,
// ReadAll, Write, WriteAll, Flush and Error report the error.
func WithDelimiter(d byte) Option {
	return func(o *options) {
		o.delimiter = d
	}
}

// WithComment makes the Reader skip every line that starts with c, as
// encoding/csv does with Comment. A c after leading space, or inside a quoted
// field, is part of the field. Skipped lines count towards line numbers and
// the input offset, and are not rows. c must be a single ASCII byte other than
// the delimiter, NUL, '"', '\r' and '\n': any other value marks the Reader as
// failed with ErrInvalidDelim. A c of 0 means no comment character.
func WithComment(c byte) Option {
	return func(o *options) {
		o.comment = c
	}
}

// WithTrimLeadingSpace makes the Reader ignore Unicode white space at the
// start of each field, as encoding/csv does with TrimLeadingSpace. This
// includes a delimiter that is white space, such as '\t'. A field that starts
// with '"' after the white space is a quoted field.
func WithTrimLeadingSpace() Option {
	return func(o *options) {
		o.trimSpace = true
	}
}

// WithCRLF makes the Writer end each record with "\r\n" instead of "\n". As
// with encoding/csv's UseCRLF, each "\n" inside a field is written as "\r\n"
// and each "\r" inside a field is dropped.
func WithCRLF() Option {
	return func(o *options) {
		o.useCRLF = true
	}
}

// WithLazyQuotes makes the Reader tolerate malformed quoting: a bare '"' in an
// unquoted field, or a non-doubled '"' in a quoted field, is treated as a
// literal character instead of returning a parse error.
func WithLazyQuotes() Option {
	return func(o *options) {
		o.lazyQuotes = true
	}
}

// WithFieldsPerRecord sets the expected number of fields per record, applying
// to both the Reader and the Writer.
//
// If n is positive, Read, ReadAll and Write require every record to have
// exactly n fields and return ErrFieldCount otherwise. If n is 0, the count is
// taken from the first record and enforced on all subsequent ones, like
// encoding/csv's default. If n is negative, no check is made and records may
// have a variable number of fields. Blank lines read by the Reader never take
// part in the check.
//
// Like encoding/csv, ErrFieldCount is non-fatal: the mismatched record is
// still returned (Reader) or written (Writer), and reading or writing may
// continue.
//
// If n is 0, a row with a bad quote does not set the count. This differs from
// encoding/csv, which then expects as many fields as came before the quote.
func WithFieldsPerRecord(n int) Option {
	return func(o *options) {
		o.fieldsPerRecord = n
	}
}

// WithMaxBufferSize limits each record to n bytes. Read and Write return
// ErrRecordTooLarge for a larger record. The buffer of the Reader never grows
// beyond n bytes. The Writer can use more than n bytes while it adds the field
// that exceeds the limit. A non-positive n means no limit (the default).
func WithMaxBufferSize(n int) Option {
	return func(o *options) {
		o.maxBuf = n
	}
}

// checkFieldCount returns ErrFieldCount if n differs from the expected number
// of fields. If that number is 0, it is set to n.
func (o *options) checkFieldCount(n int) error {
	if o.fieldsPerRecord > 0 {
		if n != o.fieldsPerRecord {
			return ErrFieldCount
		}
	} else if o.fieldsPerRecord == 0 {
		o.fieldsPerRecord = n
	}
	return nil
}

// validDelim reports whether c can be used as a delimiter. Bytes above 0x7f
// are rejected because they are part of multi-byte UTF-8 characters.
func validDelim(c byte) bool {
	return c != 0 && c != '"' && c != '\r' && c != '\n' && c < utf8.RuneSelf
}
