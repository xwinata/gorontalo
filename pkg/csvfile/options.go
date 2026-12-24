package csvfile

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/xwinata/gorontalo/pkg/stderr"
)

// Extension is the file extension of every file this package creates.
const Extension = ".csv"

// defaultNameLayout is the time layout of generated file names. It has
// one-second resolution and no punctuation that is awkward in file names;
// files created within the same second are told apart by a numeric suffix.
const defaultNameLayout = "2006-01-02_15-04-05"

// Config customizes a Writer created by New. Dir is required; everything else
// has a valid zero value.
type Config struct {
	// Dir is the directory in which the file is created. It is required and
	// must already exist.
	Dir string

	// FileName is the name of the file. A trailing ".csv" (any case) is
	// trimmed and ".csv" is then added, so "sales" and "sales.csv" both yield
	// "sales.csv". It must be a plain name, not a path. If the file already
	// exists, New fails rather than overwrite it. Empty selects the current
	// local time as "yyyy-mm-dd_hh-mm-ss", with a numeric suffix appended when
	// that name is taken.
	FileName string
}

// resolvedConfig holds the effective settings after defaults are applied.
type resolvedConfig struct {
	dir  string
	base string // file name without extension

	// generated reports that base came from the clock, so a name collision may
	// be retried with a suffix instead of failing.
	generated bool
}

// resolved validates c and returns it with defaults applied.
func (c Config) resolved() (resolvedConfig, error) {
	if c.Dir == "" {
		return resolvedConfig{}, stderr.Wrap(
			ErrDirRequired,
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidConfig,
				HTTPStatus: http.StatusInternalServerError,
			}),
		)
	}
	rc := resolvedConfig{dir: c.Dir}

	name := c.FileName
	if name != "" && filepath.Base(name) != name {
		return resolvedConfig{}, stderr.Wrap(
			fmt.Errorf("%w: %q", ErrInvalidFileName, name),
			stderr.WithOptions(stderr.Options{
				Code:       CodeInvalidConfig,
				HTTPStatus: http.StatusInternalServerError,
			}),
		)
	}
	if len(name) >= len(Extension) &&
		strings.EqualFold(name[len(name)-len(Extension):], Extension) {
		name = name[:len(name)-len(Extension)]
	}
	if name == "" || name == "." || name == ".." {
		rc.base = time.Now().Format(defaultNameLayout)
		rc.generated = true
	} else {
		rc.base = name
	}
	return rc, nil
}
