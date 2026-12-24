// Package csvfile streams CSV rows to a file on disk instead of building the
// whole document in memory.
//
// New creates the file immediately, in the directory given by Config.Dir, with
// O_EXCL. That reserves the name atomically: an existing file is never
// overwritten, and the path can be handed out before any row exists. The name
// comes from Config.FileName, or from the current time when it is empty.
// Rows are written through a buffered
// encoding/csv writer as they are added, so memory use stays flat regardless
// of row count. The file starts with a UTF-8 byte order mark so Excel opens
// it as UTF-8 instead of mangling non-ASCII text.
//
// The header is held back until the first row (or Finish) so SetHeaders can be
// called repeatedly, each call replacing the previous header. Once a row has
// been written the header is on disk and can no longer change; SetHeaders then
// returns an error.
//
// A Writer ends in one of two ways. Finish flushes and closes the file and
// keeps it: the caller owns the finished file and removes it when done. Close
// releases the file and deletes it if Finish has not succeeded, and does
// nothing otherwise. Writing "defer w.Close()" right after New therefore
// removes the partial file on every early return and leaves a finished file
// alone. The flip side: a Writer that is closed without ever being finished
// loses its data, so always call Finish on the success path.
//
// A Writer is not safe for concurrent use.
//
// Errors are *stderr.StdErr values. The cases callers are likely to handle
// have sentinels (ErrDirRequired, ErrInvalidFileName, ErrFileExists,
// ErrHeaderLocked, ErrClosed, ErrDiscarded, ErrFinishFailed) that match with
// errors.Is. Other file system failures keep their underlying cause, so
// errors.Is(err, fs.ErrNotExist) and similar checks work. The sentinel errors also carry a Code
// constant and an HTTP status (409 for a taken file name or a call in the
// wrong state, 400 for a rejected Config). File system failures carry
// neither; the caller decides how to report them.
//
// # Usage
//
//	w, err := csvfile.New(csvfile.Config{Dir: "/var/exports", FileName: "users"})
//	if err != nil {
//	    return err
//	}
//	defer w.Close() // no-op after a successful Finish
//
//	_ = w.SetHeaders("id", "name")
//	for _, u := range users {
//	    if err := w.AddRow(u.ID, u.Name); err != nil {
//	        return err
//	    }
//	}
//
//	if err := w.Finish(); err != nil {
//	    return err
//	}
//	fmt.Println(w.Path()) // /var/exports/users.csv
package csvfile

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/xwinata/gorontalo/pkg/stderr"
)

// bom is the UTF-8 byte order mark. Excel treats a file that starts with it as
// UTF-8; without it, special characters can appear broken.
var bom = []byte{0xEF, 0xBB, 0xBF}

// Writer streams CSV records to a file created by New. Create one with New;
// the zero value is not usable.
type Writer struct {
	file *os.File
	csv  *csv.Writer

	header      []string
	headerSet   bool // true once the header is on disk
	rowsStarted bool

	closed    bool // the file handle is closed (Finish attempted or Close ran)
	finalized bool // Finish succeeded; the file is complete and kept
	discarded bool // Close discarded the file
}

// New creates the CSV file described by cfg and returns a Writer positioned
// after the byte order mark. The caller must end it with Finish or Close.
func New(cfg Config) (*Writer, error) {
	rc, err := cfg.resolved()
	if err != nil {
		return nil, err
	}

	f, err := create(rc)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, stderr.Wrap(
				fmt.Errorf("%w: %w", ErrFileExists, err),
				stderr.WithOptions(stderr.Options{
					Code:       CodeFileExists,
					HTTPStatus: http.StatusConflict,
				}),
			)
		}
		return nil, stderr.Wrap(err)
	}
	if _, err := f.Write(bom); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, stderr.Wrap(err)
	}

	return &Writer{file: f, csv: csv.NewWriter(f)}, nil
}

// maxNameAttempts bounds how many numeric suffixes are tried when a generated
// file name is already taken.
const maxNameAttempts = 100

// create exclusively creates the file for rc. An explicit name that already
// exists fails; a generated one is retried with "-1", "-2", ... appended.
func create(rc resolvedConfig) (*os.File, error) {
	for attempt := 0; ; attempt++ {
		name := rc.base
		if attempt > 0 {
			name = fmt.Sprintf("%s-%d", rc.base, attempt)
		}
		f, err := os.OpenFile(
			filepath.Join(rc.dir, name+Extension),
			os.O_WRONLY|os.O_CREATE|os.O_EXCL,
			0o600,
		)
		if err == nil {
			return f, nil
		}
		if !rc.generated || !errors.Is(err, fs.ErrExist) || attempt >= maxNameAttempts {
			return nil, err
		}
	}
}

// Path returns the path of the file. It is valid as soon as New returns.
func (w *Writer) Path() string {
	return w.file.Name()
}

// SetHeaders sets the header row, replacing any header set earlier. Calling it
// with no columns clears the header. It returns an error once the first row
// has been added, because the header has already been written, or after
// Finish or Close.
func (w *Writer) SetHeaders(columns ...string) error {
	if w.closed {
		return stderr.Wrap(
			ErrClosed,
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidState,
				HTTPStatus: http.StatusConflict,
			}),
		)
	}
	if w.rowsStarted {
		return stderr.Wrap(
			ErrHeaderLocked,
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidState,
				HTTPStatus: http.StatusConflict,
			}),
		)
	}
	w.header = append([]string(nil), columns...)
	return nil
}

// AddRow appends one record to the file. The first call also writes the
// header, if one is set. The fields are copied by the encoder, so the caller
// may reuse the slice.
func (w *Writer) AddRow(fields ...string) error {
	if w.closed {
		return stderr.Wrap(
			ErrClosed,
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidState,
				HTTPStatus: http.StatusConflict,
			}),
		)
	}
	if err := w.flushHeader(); err != nil {
		return err
	}
	w.rowsStarted = true
	if err := w.csv.Write(fields); err != nil {
		return stderr.Wrap(err)
	}
	return nil
}

// Finish completes the file: it writes the header if no row did, flushes
// buffered records, and closes the file, which stays on disk. Calling it again
// after a successful Finish returns nil. It returns an error after Close. If
// Finish itself fails the file is incomplete; Close then deletes it.
func (w *Writer) Finish() error {
	if w.finalized {
		return nil
	}
	if w.discarded {
		return stderr.Wrap(
			ErrDiscarded,
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidState,
				HTTPStatus: http.StatusConflict,
			}),
		)
	}
	if w.closed {
		return stderr.Wrap(
			ErrFinishFailed,
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidState,
				HTTPStatus: http.StatusConflict,
			}),
		)
	}
	w.closed = true

	headerErr := w.flushHeader()
	w.csv.Flush()
	flushErr := w.csv.Error()
	closeErr := w.file.Close()

	switch {
	case headerErr != nil:
		return headerErr
	case flushErr != nil:
		return stderr.Wrap(flushErr)
	case closeErr != nil:
		return stderr.Wrap(closeErr)
	}
	w.finalized = true
	return nil
}

// Close releases the Writer. If Finish has not succeeded, it abandons the
// file: it closes it without flushing buffered records and deletes it from
// disk. After a successful Finish it does nothing and returns nil, so a
// finished file is never deleted by mistake; this makes "defer w.Close()" safe.
// It is also safe to call more than once, and a file that is already gone is
// not an error. Further SetHeaders and AddRow calls fail.
func (w *Writer) Close() error {
	if w.finalized || w.discarded {
		return nil
	}
	w.discarded = true

	var closeErr error
	if !w.closed {
		w.closed = true
		closeErr = w.file.Close()
	}

	removeErr := os.Remove(w.file.Name())
	if errors.Is(removeErr, fs.ErrNotExist) {
		removeErr = nil
	}

	switch {
	case closeErr != nil:
		return stderr.Wrap(closeErr)
	case removeErr != nil:
		return stderr.Wrap(removeErr)
	}
	return nil
}

// flushHeader writes the pending header once. A header-only file results when
// no row follows. With no header set it does nothing.
func (w *Writer) flushHeader() error {
	if w.headerSet {
		return nil
	}
	w.headerSet = true
	if len(w.header) == 0 {
		return nil
	}
	if err := w.csv.Write(w.header); err != nil {
		return stderr.Wrap(err)
	}
	return nil
}
