package cli

import (
	"bytes"
	gocontext "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/h2non/gentleman.v2"
	"gopkg.in/h2non/gentleman.v2/context"
)

// OutputFileFlag is the flag every file-response command gets.
const OutputFileFlag = "output-file"

const (
	// expectFileKey marks a request whose success response is a file. Its value
	// is true when the spec declares no decodable media type at all.
	expectFileKey = "bartolo-expect-file"
	streamFileKey = "__stream_file"
)

// FileResponse is a file body that has not been read yet. A generated operation
// returns it instead of a string when its params went through StreamFiles.
type FileResponse struct {
	Body      io.ReadCloser
	MediaType string
}

func baseMediaType(contentType string) string {
	base, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

// IsFileMediaType reports whether a body of this type is a file rather than one
// document to decode. JSON Lines types contain "json" but are files; every other
// type that contains it is JSON, as for UnmarshalResponse. Event streams and
// wildcards are neither.
func IsFileMediaType(contentType string) bool {
	base := baseMediaType(contentType)
	switch {
	case base == "", base == "text/event-stream", strings.Contains(base, "*"):
		return false
	case strings.Contains(base, "jsonl"), strings.Contains(base, "ndjson"), strings.HasSuffix(base, "json-seq"):
		return true
	}
	return !strings.Contains(base, "json") && !strings.Contains(base, "yaml") && !strings.Contains(base, "javascript")
}

// ExpectFile marks req as answering with a file. The response's Content-Type
// decides; always means the spec declares only file types, so a body labelled
// JSON that is not one JSON document (mislabelled JSON Lines) is a file too.
func ExpectFile(req *gentleman.Request, always bool) {
	req.Context.Set(expectFileKey, always)
}

// isFileResponse reports whether a successful response to a request ExpectFile
// marked is a file.
func isFileResponse(ctx *context.Context) bool {
	_, marked := ctx.Get(expectFileKey).(bool)
	status := ctx.Response.StatusCode
	if !marked || status < 200 || status >= 300 || status == http.StatusNoContent {
		return false
	}
	return IsFileMediaType(ctx.Response.Header.Get("Content-Type"))
}

// StreamFiles makes a generated operation called with params return a file body
// as an unread *FileResponse. Without it, the body is returned as a string.
func StreamFiles(params *viper.Viper) {
	params.Set(streamFileKey, true)
}

// UnmarshalFileResponse is UnmarshalResponse for an operation that can answer
// with a file. It reads the raw body, not resp.Bytes(), which drops read errors.
func UnmarshalFileResponse(resp *gentleman.Response, params *viper.Viper, decoded *interface{}) error {
	body := resp.RawResponse.Body
	if !isFileResponse(resp.Context) {
		always, _ := resp.Context.Get(expectFileKey).(bool)
		if !always || resp.StatusCode >= 400 || !strings.Contains(resp.Header.Get("Content-Type"), "json") {
			return UnmarshalResponse(resp, decoded)
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		if len(data) == 0 || json.Valid(data) {
			return unmarshalBody(resp.Header, data, decoded)
		}
		body = io.NopCloser(bytes.NewReader(data))
	}

	if params != nil && params.GetBool(streamFileKey) {
		*decoded = &FileResponse{Body: body, MediaType: baseMediaType(resp.Header.Get("Content-Type"))}
		return nil
	}

	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	*decoded = string(data)
	return nil
}

// AddOutputFileFlag adds --output-file.
func AddOutputFileFlag(cmd *cobra.Command) {
	cmd.Flags().String(OutputFileFlag, "", "Write the result to this file instead of stdout")
}

// CheckOutputFile refuses an --output-file that cannot be written, before the
// request is sent.
func CheckOutputFile(cmd *cobra.Command) error {
	path, _ := cmd.Flags().GetString(OutputFileFlag)
	if path == "" {
		return nil
	}
	target := resolve(path)
	info, err := os.Stat(target)
	if err == nil && info.IsDir() {
		err = fmt.Errorf("%s is a directory", path)
	} else if err == nil && info.Mode().IsRegular() {
		var file *os.File
		if file, err = os.OpenFile(target, os.O_WRONLY, 0); err == nil {
			_ = file.Close()
		}
	}
	if err == nil && !writtenInPlace(path, target, info) || errors.Is(err, os.ErrNotExist) {
		// The download is written to a new file in this directory and renamed.
		dir := filepath.Dir(target)
		var probe *os.File
		if probe, err = os.CreateTemp(dir, ".*.part"); err == nil {
			err = errors.Join(probe.Close(), os.Remove(probe.Name()))
		} else if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
			// Name the directory, not the temporary file the user never gave.
			err = fmt.Errorf("%s: %w", dir, pathErr.Err)
		}
	}
	if err != nil {
		return NewValueError(fmt.Errorf("--%s: %w", OutputFileFlag, err))
	}
	return nil
}

// WriteResult prints the result of a file-response command, to --output-file
// when it is set. format prints a result that is not a file.
func WriteResult(cmd *cobra.Command, decoded interface{}, format func() error) error {
	path, _ := cmd.Flags().GetString(OutputFileFlag)

	file, ok := decoded.(*FileResponse)
	if !ok {
		if path == "" {
			return format()
		}
		if decoded == nil {
			return fmt.Errorf("the response has no content, so %s was not written", path)
		}
		return formatToFile(path, format)
	}

	defer file.Body.Close()
	if viper.GetString("jmespath") != "" {
		return NewValueError(fmt.Errorf("--jmespath cannot filter a %s file; run the command without it", file.MediaType))
	}
	if path == "" {
		_, err := file.writeTo(Stdout)
		return err
	}

	// An interrupt closes the body, so the copy fails and the partial file goes.
	ctx := cmd.Context()
	if ctx == nil {
		ctx = gocontext.Background()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer gocontext.AfterFunc(ctx, func() { _ = file.Body.Close() })()
	err := writeOutputFile(path, file.writeTo)
	if err != nil && ctx.Err() != nil {
		return errors.New("interrupted")
	}
	return err
}

// writeTo copies the body to w. Text ends with a newline, like all other output;
// any other file is copied byte for byte.
func (f *FileResponse) writeTo(w io.Writer) (int64, error) {
	last := &lastByte{}
	n, err := io.Copy(w, io.TeeReader(f.Body, last))
	if err != nil || n == 0 || last.b == '\n' || !isTextMediaType(f.MediaType) {
		return n, err
	}
	added, err := io.WriteString(w, "\n")
	return n + int64(added), err
}

func isTextMediaType(base string) bool {
	return strings.HasPrefix(base, "text/") || strings.HasSuffix(base, "jsonl") || strings.HasSuffix(base, "ndjson")
}

type lastByte struct{ b byte }

func (l *lastByte) Write(p []byte) (int, error) {
	if len(p) > 0 {
		l.b = p[len(p)-1]
	}
	return len(p), nil
}

// formatToFile renders without colour, as JSON where the format would be a table.
// A file has no terminal to draw a table for.
func formatToFile(path string, format func() error) error {
	if OutputFormat() == tableFormat {
		restore, err := SetOutputFormat("json")
		if err != nil {
			return err
		}
		defer restore()
	}

	var buf bytes.Buffer
	stdout, formatter := Stdout, Formatter
	Stdout, Formatter = &buf, NewDefaultFormatter(false, false)
	defer func() { Stdout, Formatter = stdout, formatter }()
	if err := format(); err != nil {
		return err
	}
	return writeOutputFile(path, buf.WriteTo)
}

// resolve follows symlinks in path, and returns path unchanged if that fails.
func resolve(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// isFDPath reports a path that names an open file descriptor, such as
// /dev/stdout or /dev/fd/3. The shell set that file up, often with >>, so it is
// written in place. Matched by name, because on Linux the path resolves to the
// redirected file and on macOS its stat does not report that file.
func isFDPath(path string) bool {
	return path == "/dev/stdout" || path == "/dev/stderr" ||
		strings.HasPrefix(path, "/dev/fd/") || strings.HasPrefix(path, "/proc/self/fd/")
}

// writtenInPlace reports a file that must be written directly instead of
// replaced: a device or pipe, a file descriptor path, or the file stdout or
// stderr is redirected to.
// On Linux /dev/stdout resolves through /proc/self/fd/1 to that file.
func writtenInPlace(path, target string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() || isFDPath(path) || isFDPath(target) {
		return true
	}
	for _, std := range []*os.File{os.Stdout, os.Stderr} {
		if stdInfo, err := std.Stat(); err == nil && os.SameFile(info, stdInfo) {
			return true
		}
	}
	return false
}

// writeOutputFile writes to a file next to path and renames it, so a download
// that fails halfway leaves no partial file and keeps an existing one. A path
// that is not a regular file (/dev/stdout, a pipe) is written directly.
func writeOutputFile(path string, write func(io.Writer) (int64, error)) error {
	target := resolve(path)
	info, statErr := os.Stat(target)
	dest := target
	// Written in place with append, so /dev/stdout redirected with >> keeps the
	// file's earlier content: on Linux, opening it opens that file anew.
	flags := os.O_WRONLY | os.O_APPEND
	replace := statErr != nil || !writtenInPlace(path, target, info)
	if replace {
		flags = os.O_WRONLY
		// Not built from the target's name, which may already be at the length limit.
		dest = filepath.Join(filepath.Dir(target), fmt.Sprintf(".%08x.part", rand.Uint32()))
		flags |= os.O_CREATE | os.O_EXCL
	}

	out, err := os.OpenFile(dest, flags, 0o644)
	if err != nil {
		return err
	}
	n, err := write(out)
	if replace && statErr == nil && err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	err = errors.Join(err, out.Close())
	if replace {
		if err == nil {
			err = os.Rename(dest, target)
		}
		if err != nil {
			_ = os.Remove(dest)
		}
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(Stderr, "Wrote %d bytes to %s\n", n, path)
	return nil
}
