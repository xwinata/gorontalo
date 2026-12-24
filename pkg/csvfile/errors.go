package csvfile

import "errors"

// Sentinel errors for the failures callers are likely to handle. Every error
// this package returns for these cases matches the sentinel with errors.Is and
// is a *stderr.StdErr with a stack trace. The package sets no application code
// or HTTP status; callers that need them can wrap the error again with
// stderr.Wrap and their own options. Where useful the message adds detail
// after the sentinel text.
var (
	// ErrDirRequired is returned by New when Config.Dir is empty.
	ErrDirRequired = errors.New("csvfile: Config.Dir is required")

	// ErrInvalidFileName is returned by New when Config.FileName is a path
	// rather than a plain file name.
	ErrInvalidFileName = errors.New("csvfile: Config.FileName must be a file name, not a path")

	// ErrFileExists is returned by New when the file to create already exists.
	// The underlying fs.ErrExist is also reachable with errors.Is.
	ErrFileExists = errors.New("csvfile: file already exists")

	// ErrHeaderLocked is returned by SetHeaders once the first row has been
	// added and the header is on disk.
	ErrHeaderLocked = errors.New("csvfile: header cannot change after the first row")

	// ErrClosed is returned by SetHeaders and AddRow after Finish or Close.
	ErrClosed = errors.New("csvfile: writer is closed")

	// ErrDiscarded is returned by Finish after Close discarded the file.
	ErrDiscarded = errors.New("csvfile: file was discarded by Close")

	// ErrFinishFailed is returned by Finish when an earlier Finish already
	// failed. Close deletes the incomplete file.
	ErrFinishFailed = errors.New("csvfile: an earlier Finish failed")
)
