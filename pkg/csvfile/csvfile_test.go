package csvfile

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xwinata/gorontalo/pkg/stderr"
)

// newWriter returns a Writer whose file is removed when the test ends, unless
// the test finished it (the temp dir cleanup handles that case).
func newWriter(t *testing.T) *Writer {
	t.Helper()
	w, err := New(Config{Dir: t.TempDir(), FileName: "out"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// readRecords finishes w and returns the parsed records, verifying the BOM.
func readRecords(t *testing.T, w *Writer) [][]string {
	t.Helper()
	if err := w.Finish(); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	raw, err := os.ReadFile(w.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.HasPrefix(raw, bom) {
		t.Fatalf("file does not start with a UTF-8 BOM")
	}
	recs, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, bom))).ReadAll()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return recs
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if got := err == nil; got != want {
		t.Errorf("file exists = %v, want %v (err: %v)", got, want, err)
	}
}

func TestNewReservesFileImmediately(t *testing.T) {
	dir := t.TempDir()
	w, err := New(Config{Dir: dir, FileName: "report"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer w.Close()

	assertExists(t, w.Path(), true)
	if want := filepath.Join(dir, "report.csv"); w.Path() != want {
		t.Errorf("Path = %q, want %q", w.Path(), want)
	}
}

func TestNewRequiresDir(t *testing.T) {
	if _, err := New(Config{FileName: "x"}); err == nil {
		t.Fatal("expected an error when Dir is empty")
	}
}

func TestNewMissingDirFails(t *testing.T) {
	_, err := New(Config{Dir: filepath.Join(t.TempDir(), "nope")})
	if err == nil {
		t.Fatal("expected an error for a missing directory")
	}
}

func TestFileNameExtension(t *testing.T) {
	tests := []struct{ in, want string }{
		{"sales", "sales.csv"},
		{"sales.csv", "sales.csv"},
		{"sales.CSV", "sales.csv"},
		{"sales.csv.csv", "sales.csv.csv"}, // only one extension is trimmed
		{"sales.txt", "sales.txt.csv"},
		{"v1.2", "v1.2.csv"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			dir := t.TempDir()
			w, err := New(Config{Dir: dir, FileName: tt.in})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer w.Close()
			if got := filepath.Base(w.Path()); got != tt.want {
				t.Errorf("file name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFileNameMustNotBeAPath(t *testing.T) {
	for _, name := range []string{"a/b", "../escape", "/abs"} {
		if _, err := New(Config{Dir: t.TempDir(), FileName: name}); err == nil {
			t.Errorf("FileName %q: expected an error", name)
		}
	}
}

func TestDefaultFileNameIsDatetime(t *testing.T) {
	pattern := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}\.csv$`)

	for _, name := range []string{"", ".csv"} {
		w, err := New(Config{Dir: t.TempDir(), FileName: name})
		if err != nil {
			t.Fatalf("New(%q): %v", name, err)
		}
		if got := filepath.Base(w.Path()); !pattern.MatchString(got) {
			t.Errorf("FileName %q: name %q does not look like yyyy-mm-dd_hh-mm-ss.csv", name, got)
		}
		_ = w.Close()
	}
}

// The default name has one-second resolution, so a collision is certain when
// the files for the current and the next second already exist. Pre-creating
// both makes the test independent of where in the second it runs.
func TestDefaultFileNameCollisionGetsSuffix(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	for _, ts := range []time.Time{start, start.Add(time.Second)} {
		name := ts.Format(defaultNameLayout) + Extension
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	w, err := New(Config{Dir: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer w.Close()

	if got := filepath.Base(w.Path()); !strings.HasSuffix(got, "-1.csv") {
		t.Errorf("name = %q, want a numeric suffix after the collision", got)
	}
}

func TestDefaultFileNamesAreUniqueInOneDir(t *testing.T) {
	dir := t.TempDir()
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		w, err := New(Config{Dir: dir})
		if err != nil {
			t.Fatalf("New #%d: %v", i, err)
		}
		defer w.Close()
		if seen[w.Path()] {
			t.Fatalf("duplicate path %q", w.Path())
		}
		seen[w.Path()] = true
	}
}

func TestExplicitFileNameNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keep.csv")
	if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := New(Config{Dir: dir, FileName: "keep"}); err == nil {
		t.Fatal("expected an error for an existing file")
	}
	if got, _ := os.ReadFile(path); string(got) != "precious" {
		t.Errorf("existing file was modified: %q", got)
	}
}

func TestHeaderAndRows(t *testing.T) {
	w := newWriter(t)
	if err := w.SetHeaders("id", "name"); err != nil {
		t.Fatal(err)
	}
	if err := w.AddRow("1", "Ani"); err != nil {
		t.Fatal(err)
	}
	if err := w.AddRow("2", "Budi, Jr."); err != nil {
		t.Fatal(err)
	}

	want := [][]string{{"id", "name"}, {"1", "Ani"}, {"2", "Budi, Jr."}}
	if got := readRecords(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}

func TestSetHeadersReplacesPreviousHeader(t *testing.T) {
	w := newWriter(t)
	_ = w.SetHeaders("a", "b", "c")
	_ = w.SetHeaders("x", "y")
	_ = w.AddRow("1", "2")

	want := [][]string{{"x", "y"}, {"1", "2"}}
	if got := readRecords(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}

func TestSetHeadersWithNoColumnsClearsHeader(t *testing.T) {
	w := newWriter(t)
	_ = w.SetHeaders("a")
	_ = w.SetHeaders()
	_ = w.AddRow("1")

	want := [][]string{{"1"}}
	if got := readRecords(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}

func TestSetHeadersAfterFirstRowFails(t *testing.T) {
	w := newWriter(t)
	_ = w.SetHeaders("a")
	_ = w.AddRow("1")
	if err := w.SetHeaders("b"); err == nil {
		t.Fatal("expected an error once the header has been written")
	}
}

func TestHeaderOnlyFile(t *testing.T) {
	w := newWriter(t)
	_ = w.SetHeaders("a", "b")

	want := [][]string{{"a", "b"}}
	if got := readRecords(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}

func TestSetHeadersCopiesColumns(t *testing.T) {
	w := newWriter(t)
	cols := []string{"a", "b"}
	_ = w.SetHeaders(cols...)
	cols[0] = "mutated"
	_ = w.AddRow("1", "2")

	if got := readRecords(t, w); got[0][0] != "a" {
		t.Errorf("header was affected by caller mutation: %v", got[0])
	}
}

func TestUseAfterFinishFails(t *testing.T) {
	w := newWriter(t)
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := w.AddRow("1"); err == nil {
		t.Error("AddRow after Finish should fail")
	}
	if err := w.SetHeaders("a"); err == nil {
		t.Error("SetHeaders after Finish should fail")
	}
	if err := w.Finish(); err != nil {
		t.Errorf("second Finish = %v, want nil", err)
	}
}

func TestCloseDeletesUnfinishedFile(t *testing.T) {
	w := newWriter(t)
	_ = w.SetHeaders("a")
	_ = w.AddRow("1")

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertExists(t, w.Path(), false)
	if err := w.AddRow("2"); err == nil {
		t.Error("AddRow after Close should fail")
	}
	if err := w.Finish(); err == nil {
		t.Error("Finish after Close should fail")
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
}

func TestCloseAfterFinishKeepsFile(t *testing.T) {
	w := newWriter(t)
	_ = w.AddRow("1")
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertExists(t, w.Path(), true)
}

func TestDeferredCloseRemovesPartialFileOnly(t *testing.T) {
	run := func(fail bool) string {
		w, err := New(Config{Dir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer w.Close()
			_ = w.AddRow("1")
			if fail {
				return
			}
			if err := w.Finish(); err != nil {
				t.Fatal(err)
			}
		}()
		return w.Path()
	}

	assertExists(t, run(true), false)
	assertExists(t, run(false), true)
}

func TestCloseAfterFailedFinishDeletesFile(t *testing.T) {
	w := newWriter(t)
	_ = w.AddRow("1")
	// Closing the handle underneath makes Finish fail while flushing.
	_ = w.file.Close()

	if err := w.Finish(); err == nil {
		t.Fatal("expected Finish to fail")
	}
	if err := w.Finish(); err == nil {
		t.Error("Finish after a failed Finish should keep failing")
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertExists(t, w.Path(), false)
}

func TestStreamsWithoutBufferingEverything(t *testing.T) {
	w := newWriter(t)
	_ = w.SetHeaders("n")
	row := strings.Repeat("x", 1024)
	for i := 0; i < 100; i++ {
		if err := w.AddRow(row); err != nil {
			t.Fatal(err)
		}
	}
	// The internal buffer is 4 KiB, so most rows must already be on disk.
	info, err := os.Stat(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() < 50*1024 {
		t.Errorf("only %d bytes on disk before Finish; rows are not streaming", info.Size())
	}
}

// assertErr checks that err matches target and is a *stderr.StdErr with the
// given application code and HTTP status ("" and 0 mean none).
func assertErr(t *testing.T, err, target error, code string, status int) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want it to match %v", err, target)
	}
	var se *stderr.StdErr
	if !errors.As(err, &se) {
		t.Fatalf("error %v is not a *stderr.StdErr", err)
	}
	if got := se.Code(); got != code {
		t.Errorf("Code = %q, want %q", got, code)
	}
	if got := se.HTTPStatus(); got != status {
		t.Errorf("HTTPStatus = %d, want %d", got, status)
	}
}

func TestSentinelErrors(t *testing.T) {
	t.Run("dir required", func(t *testing.T) {
		_, err := New(Config{})
		assertErr(t, err, ErrDirRequired, CodeInvalidConfig, http.StatusInternalServerError)
	})

	t.Run("invalid file name", func(t *testing.T) {
		_, err := New(Config{Dir: t.TempDir(), FileName: "a/b"})
		assertErr(t, err, ErrInvalidFileName, CodeInvalidConfig, http.StatusInternalServerError)
	})

	t.Run("file exists", func(t *testing.T) {
		dir := t.TempDir()
		w, err := New(Config{Dir: dir, FileName: "dup"})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()

		_, err = New(Config{Dir: dir, FileName: "dup"})
		assertErr(t, err, ErrFileExists, CodeFileExists, http.StatusConflict)
		if !errors.Is(err, fs.ErrExist) {
			t.Error("error should also match fs.ErrExist")
		}
	})

	t.Run("missing dir keeps the underlying cause", func(t *testing.T) {
		_, err := New(Config{Dir: filepath.Join(t.TempDir(), "nope")})
		assertErr(t, err, fs.ErrNotExist, "", 0)
	})

	t.Run("header locked", func(t *testing.T) {
		w := newWriter(t)
		_ = w.AddRow("1")
		assertErr(
			t,
			w.SetHeaders("a"),
			ErrHeaderLocked,
			CodeInvalidState,
			http.StatusInternalServerError,
		)
	})

	t.Run("closed", func(t *testing.T) {
		w := newWriter(t)
		if err := w.Finish(); err != nil {
			t.Fatal(err)
		}
		assertErr(t, w.AddRow("1"), ErrClosed, CodeInvalidState, http.StatusInternalServerError)
		assertErr(t, w.SetHeaders("a"), ErrClosed, CodeInvalidState, http.StatusInternalServerError)
	})

	t.Run("discarded", func(t *testing.T) {
		w := newWriter(t)
		_ = w.Close()
		assertErr(t, w.Finish(), ErrDiscarded, CodeInvalidState, http.StatusInternalServerError)
	})

	t.Run("finish failed", func(t *testing.T) {
		w := newWriter(t)
		_ = w.AddRow("1")
		_ = w.file.Close() // force the first Finish to fail
		err := w.Finish()
		if err == nil {
			t.Fatal("expected the first Finish to fail")
		}
		assertErr(t, err, fs.ErrClosed, "", 0)
		assertErr(t, w.Finish(), ErrFinishFailed, CodeInvalidState, http.StatusInternalServerError)
	})
}

func TestErrorStackStartsAtRaisingFunction(t *testing.T) {
	_, err := New(Config{})
	var se *stderr.StdErr
	if !errors.As(err, &se) {
		t.Fatal("not a *stderr.StdErr")
	}
	trace := se.StackTrace()
	if len(trace) == 0 || !strings.Contains(trace[0].Function, "resolved") {
		t.Errorf("trace should start in Config.resolved, got %+v", trace)
	}
}
