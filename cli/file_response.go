package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/h2non/gentleman.v2"
	"gopkg.in/h2non/gentleman.v2/context"
)

// OutputFileFlag is the flag every file-response command gets.
const OutputFileFlag = "output-file"

const (
	// expectFileKey marks a request whose success response is a file. Its value
	// is true when the spec declares no decodable media type at all, so the
	// response is a file whatever its Content-Type says.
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
// document to decode. JSON Lines types contain "json" but are files. Event
// streams and wildcards are neither.
func IsFileMediaType(contentType string) bool {
	base := baseMediaType(contentType)
	switch {
	case base == "", base == "application/json", base == "text/json", base == "text/event-stream":
		return false
	case strings.HasSuffix(base, "+json"), strings.Contains(base, "yaml"), strings.Contains(base, "javascript"), strings.Contains(base, "*"):
		return false
	}
	return true
}

// ExpectFile marks req as answering with a file. always means the spec declares
// only file types; otherwise the response's Content-Type decides.
func ExpectFile(req *gentleman.Request, always bool) {
	req.Context.Set(expectFileKey, always)
}

// isFileResponse reports whether a successful response to a request ExpectFile
// marked is a file.
func isFileResponse(ctx *context.Context) bool {
	always, marked := ctx.Get(expectFileKey).(bool)
	if !marked || ctx.Response.StatusCode >= 400 {
		return false
	}
	return always || IsFileMediaType(ctx.Response.Header.Get("Content-Type"))
}

// StreamFiles makes a generated operation called with params return a file body
// as an unread *FileResponse. Without it, the body is returned as a string.
func StreamFiles(params *viper.Viper) {
	params.Set(streamFileKey, true)
}

// UnmarshalFileResponse is UnmarshalResponse for an operation that can answer
// with a file. It reads the raw body, not resp.Bytes(), which drops read errors.
func UnmarshalFileResponse(resp *gentleman.Response, params *viper.Viper, decoded *interface{}) error {
	if !isFileResponse(resp.Context) {
		return UnmarshalResponse(resp, decoded)
	}

	body := resp.RawResponse.Body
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

// WriteResult prints the result of a file-response command, to --output-file
// when it is set. format prints a result that is not a file.
func WriteResult(cmd *cobra.Command, decoded interface{}, format func() error) error {
	path, _ := cmd.Flags().GetString(OutputFileFlag)

	file, ok := decoded.(*FileResponse)
	if !ok {
		if path == "" {
			return format()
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
	return writeOutputFile(path, file.writeTo)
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

// writeOutputFile writes to a file next to path and renames it, so a download
// that fails halfway leaves no partial file and keeps an existing one. A path
// that is not a regular file (/dev/stdout, a pipe) is written directly.
func writeOutputFile(path string, write func(io.Writer) (int64, error)) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}

	info, statErr := os.Stat(target)
	if statErr == nil && info.IsDir() {
		return NewValueError(fmt.Errorf("--%s: %s is a directory", OutputFileFlag, path))
	}

	dest := target
	flags := os.O_WRONLY
	replace := statErr != nil || info.Mode().IsRegular()
	if replace {
		dest = fmt.Sprintf("%s.%08x.part", target, rand.Uint32())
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
