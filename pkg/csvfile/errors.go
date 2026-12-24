package csvfile

import "errors"

// Sentinel errors for the failures callers are likely to handle. Every error
// this package returns for these cases matches the sentinel with errors.Is and
// is a *stderr.StdErr with a stack trace, one of the Code constants and an HTTP
// status. Where useful the message adds detail after the sentinel text.
//
// The package does not know whether its inputs came from a client, so each
// status describes the failure from the package's own point of view: 409
// (Conflict) for ErrFileExists, a clash with existing state, and 500 for a
// rejected Config or a call made in the wrong Writer state, both of which are
// bugs in the calling code. A caller that passes client input can wrap the
// error with its own status; the outermost status wins. File system failures
// carry no code and no HTTP status, so the caller decides how to report them.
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

// Application error codes carried by the sentinel errors, readable with
// (*stderr.StdErr).Code.
const (
	// CodeInvalidConfig marks a rejected Config (ErrDirRequired,
	// ErrInvalidFileName).
	CodeInvalidConfig = "CSVFILE_INVALID_CONFIG"

	// CodeFileExists marks ErrFileExists.
	CodeFileExists = "CSVFILE_FILE_EXISTS"

	// CodeInvalidState marks a call that is not allowed in the Writer's
	// current state (ErrHeaderLocked, ErrClosed, ErrDiscarded,
	// ErrFinishFailed).
	CodeInvalidState = "CSVFILE_INVALID_STATE"
)
