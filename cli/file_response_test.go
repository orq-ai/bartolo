package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/h2non/gentleman.v2"
)

func TestIsFileMediaType(t *testing.T) {
	for contentType, want := range map[string]bool{
		"application/jsonl":               true,
		"application/x-ndjson":            true,
		"Text/CSV; charset=utf-8":         true,
		"application/octet-stream":        true,
		"application/json":                false,
		"application/vnd.acme.v1.json":    false,
		"application/json-seq":            true,
		"application/json; charset=utf-8": false,
		"application/problem+json":        false,
		"application/yaml":                false,
		"text/event-stream":               false,
		"*/*":                             false,
		"":                                false,
	} {
		if got := IsFileMediaType(contentType); got != want {
			t.Errorf("IsFileMediaType(%q) = %v, want %v", contentType, got, want)
		}
	}
}

// fileCall does what a generated operation does with a file response.
func fileCall(t *testing.T, client *gentleman.Client, url string, always bool, params *viper.Viper) (interface{}, error) {
	t.Helper()
	req := client.Get().URL(url)
	ExpectFile(req, always)
	resp, err := req.Do()
	if err != nil {
		t.Fatal(err)
	}
	var decoded interface{}
	err = UnmarshalFileResponse(resp, params, &decoded)
	return decoded, err
}

func streaming() *viper.Viper {
	params := viper.New()
	StreamFiles(params)
	return params
}

func serve(t *testing.T, contentType, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// truncated promises more bytes than it sends.
func truncated(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "a,b\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func outputCmd(t *testing.T, path string) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	cmd := &cobra.Command{Use: "x"}
	AddOutputFileFlag(cmd)
	if err := cmd.Flags().Set(OutputFileFlag, path); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	stdout, stderr := Stdout, Stderr
	Stdout, Stderr = &out, io.Discard
	t.Cleanup(func() { Stdout, Stderr = stdout, stderr })
	return cmd, &out
}

func TestUnmarshalFileResponse(t *testing.T) {
	cases := []struct {
		name, contentType, body string
		always                  bool
		want                    interface{}
	}{
		{"file type", "application/jsonl", "{\"a\":1}\n{\"a\":2}", false, "{\"a\":1}\n{\"a\":2}"},
		{"json on a mixed operation is decoded", "application/json", `"x"`, false, "x"},
		{"json on a file-only operation is decoded", "application/json", `"x"`, true, "x"},
		{"mislabelled json lines on a file-only operation is a file", "application/json", "1\n2", true, "1\n2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := fileCall(t, gentleman.New(), serve(t, c.contentType, c.body), c.always, viper.New())
			if err != nil || got != c.want {
				t.Errorf("got %#v, %v; want %#v", got, err, c.want)
			}
		})
	}
	if _, err := fileCall(t, gentleman.New(), truncated(t), true, viper.New()); err == nil {
		t.Error("a truncated body must be an error")
	}
}

// The first bytes must be readable while the server is still sending.
func TestFileResponseStreams(t *testing.T) {
	release := make(chan struct{})
	var gaveUp atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/jsonl")
		_, _ = io.WriteString(w, "1\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			gaveUp.Store(true)
		}
	}))
	defer srv.Close()
	defer close(release)

	client := gentleman.New()
	for _, verbose := range []bool{false, true} {
		if verbose {
			prevClient, prevLog := Client, zlog.Logger
			zlog.Logger = zerolog.Nop()
			viper.Set("verbose", true)
			t.Cleanup(func() { Client, zlog.Logger = prevClient, prevLog; viper.Set("verbose", false) })
			Client = gentleman.New()
			LogMiddleware(false)
			client = Client
		}
		decoded, err := fileCall(t, client, srv.URL, false, streaming())
		if err != nil {
			t.Fatal(err)
		}
		file := decoded.(*FileResponse)
		first := make([]byte, 2)
		if _, err := io.ReadFull(file.Body, first); err != nil || string(first) != "1\n" {
			t.Errorf("verbose=%v: first read = %q, %v", verbose, first, err)
		}
		if gaveUp.Load() {
			t.Errorf("verbose=%v: nothing was readable until the server finished", verbose)
		}
		file.Body.Close()
	}
}

func TestWriteResult(t *testing.T) {
	cases := []struct{ name, contentType, body, want string }{
		{"text gets a final newline", "application/jsonl", "{\"a\":1}\n{\"a\":2}", "{\"a\":1}\n{\"a\":2}\n"},
		{"an existing newline is kept as is", "text/csv", "a,b\n", "a,b\n"},
		{"an empty file stays empty", "text/csv", "", ""},
		{"binary is untouched", "application/octet-stream", "\xff\x00{", "\xff\x00{"},
		{"invalid UTF-8 text is untouched", "text/csv", "\xff\n", "\xff\n"},
	}
	for _, c := range cases {
		for _, toFile := range []bool{false, true} {
			path := ""
			if toFile {
				path = filepath.Join(t.TempDir(), "out")
			}
			cmd, stdout := outputCmd(t, path)
			decoded, err := fileCall(t, gentleman.New(), serve(t, c.contentType, c.body), false, streaming())
			if err == nil {
				err = WriteResult(cmd, decoded, nil)
			}
			got := stdout.String()
			if toFile {
				if got != "" {
					t.Errorf("%s: stdout = %q with --output-file", c.name, got)
				}
				data, _ := os.ReadFile(path)
				got = string(data)
			}
			if err != nil || got != c.want {
				t.Errorf("%s (file=%v): got %q, %v; want %q", c.name, toFile, got, err, c.want)
			}
		}
	}
}

func TestWriteResultFormatsJSONToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	cmd, stdout := outputCmd(t, path)
	viper.Set("output-format", "table")
	serialization := configuredSerialization
	configuredSerialization = "toon"
	t.Cleanup(func() { viper.Set("output-format", nil); configuredSerialization = serialization })
	data := map[string]interface{}{"a": 1}
	err := WriteResult(cmd, data, func() error { return Formatter.Format(data) })
	got, _ := os.ReadFile(path)
	if err != nil || string(got) != "{\n  \"a\": 1\n}\n" || stdout.Len() != 0 {
		t.Errorf("file = %q, stdout = %q, err = %v", got, stdout, err)
	}
}

func TestWriteResultRejectsQuery(t *testing.T) {
	cmd, stdout := outputCmd(t, "")
	viper.Set("jmespath", "a")
	t.Cleanup(func() { viper.Set("jmespath", nil) })
	err := WriteResult(cmd, &FileResponse{Body: io.NopCloser(strings.NewReader("x")), MediaType: "text/csv"}, nil)
	want := "--jmespath cannot filter a text/csv file; run the command without it"
	if err == nil || err.Error() != want || stdout.Len() != 0 {
		t.Errorf("err = %v, stdout = %q", err, stdout)
	}
}

// A failed download leaves no partial file and keeps the old one.
func TestOutputFileFailedDownload(t *testing.T) {
	for _, existing := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "out.csv")
		if existing {
			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd, _ := outputCmd(t, path)
		decoded, err := fileCall(t, gentleman.New(), truncated(t), true, streaming())
		if err != nil {
			t.Fatal(err)
		}
		if err := WriteResult(cmd, decoded, nil); err == nil {
			t.Fatal("want an error")
		}
		entries, _ := os.ReadDir(dir)
		data, _ := os.ReadFile(path)
		if existing && (len(entries) != 1 || string(data) != "old") || !existing && len(entries) != 0 {
			t.Errorf("existing=%v: entries = %v, content = %q", existing, entries, data)
		}
	}
}

func TestOutputFileKeepsModeAndSymlink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	cmd, _ := outputCmd(t, link)
	if err := WriteResult(cmd, &FileResponse{Body: io.NopCloser(strings.NewReader("new\n"))}, nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(real)
	info, _ := os.Stat(real)
	linkInfo, _ := os.Lstat(link)
	if string(data) != "new\n" || info.Mode().Perm() != 0o600 || linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Errorf("content = %q, mode = %v, link = %v", data, info.Mode(), linkInfo.Mode())
	}

	cmd, _ = outputCmd(t, os.DevNull)
	if err := WriteResult(cmd, &FileResponse{Body: io.NopCloser(strings.NewReader("x"))}, nil); err != nil {
		t.Errorf("a device path must be written directly: %v", err)
	}

	long := filepath.Join(dir, strings.Repeat("a", 250))
	cmd, _ = outputCmd(t, long)
	if err := WriteResult(cmd, &FileResponse{Body: io.NopCloser(strings.NewReader("x"))}, nil); err != nil {
		t.Errorf("a long file name: %v", err)
	}
}

func TestCheckOutputFile(t *testing.T) {
	dir := t.TempDir()
	file, readOnly := filepath.Join(dir, "file"), filepath.Join(dir, "ro")
	for path, mode := range map[string]os.FileMode{file: 0o600, readOnly: 0o400} {
		if err := os.WriteFile(path, []byte("keep"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for path, ok := range map[string]bool{
		"":                           true,
		file:                         true,
		filepath.Join(dir, "new"):    true,
		os.DevNull:                   true,
		dir:                          false,
		readOnly:                     os.Geteuid() == 0,
		filepath.Join(dir, "no/new"): false,
		filepath.Join(file, "new"):   false,
	} {
		cmd, _ := outputCmd(t, path)
		if err := CheckOutputFile(cmd); (err == nil) != ok {
			t.Errorf("%q: err = %v, want ok = %v", path, err, ok)
		}
	}
	if data, _ := os.ReadFile(file); string(data) != "keep" {
		t.Errorf("the check changed the file: %q", data)
	}
}

// A response with no body must not replace an existing file.
func TestOutputFileNoContent(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusMultipleChoices, http.StatusNotModified} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/csv")
			w.WriteHeader(status)
		}))
		path := filepath.Join(t.TempDir(), "out")
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd, _ := outputCmd(t, path)
		decoded, err := fileCall(t, gentleman.New(), srv.URL, true, streaming())
		if err != nil {
			t.Fatal(err)
		}
		err = WriteResult(cmd, decoded, func() error { return Formatter.Format(decoded) })
		if data, _ := os.ReadFile(path); err == nil || string(data) != "keep" {
			t.Errorf("%d: err = %v, file = %q", status, err, data)
		}
		srv.Close()
	}
}

func TestOutputFileInterrupted(t *testing.T) {
	dir := t.TempDir()
	cmd, _ := outputCmd(t, filepath.Join(dir, "out"))
	ctx, cancel := context.WithCancel(context.Background())
	cmd.SetContext(ctx)
	body, w := io.Pipe()
	defer time.AfterFunc(3*time.Second, func() { _ = w.Close() }).Stop()
	go func() {
		_, _ = w.Write([]byte("1\n"))
		cancel()
	}()
	err := WriteResult(cmd, &FileResponse{Body: body, MediaType: "text/csv"}, nil)
	entries, _ := os.ReadDir(dir)
	if err == nil || err.Error() != "interrupted" || len(entries) != 0 {
		t.Errorf("err = %v, entries = %v", err, entries)
	}
}

// writeInChild runs writeOutputFile(path) in a child test process with log
// opened for append, the way a shell sets up >>, as its fd. Only fd 1 and fd 3
// are supported. It returns what log holds afterwards; log starts as "old\n".
func writeInChild(t *testing.T, fd int, path func(log string) string) string {
	t.Helper()
	if _, err := os.Stat("/dev/stdout"); err != nil {
		t.Skip("no /dev/stdout")
	}
	log := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(log, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	child := exec.Command(os.Args[0], "-test.run=^TestWriteInChildHelper$")
	child.Env = append(os.Environ(), "BARTOLO_WRITE_PATH="+path(log))
	if fd == 1 {
		child.Stdout = out
	} else {
		child.ExtraFiles = []*os.File{out}
	}
	var stderr bytes.Buffer
	child.Stderr = &stderr
	if err := child.Run(); err != nil {
		t.Fatalf("child: %v %s", err, stderr.String())
	}
	data, _ := os.ReadFile(log)
	return string(data)
}

// TestWriteInChildHelper is the child process of writeInChild.
func TestWriteInChildHelper(t *testing.T) {
	path := os.Getenv("BARTOLO_WRITE_PATH")
	if path == "" {
		t.Skip("only run by writeInChild")
	}
	if err := writeOutputFile(path, bytes.NewBufferString("new\n").WriteTo); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestOutputFileRedirectKeepsEarlierContent(t *testing.T) {
	for _, tc := range []struct {
		name string
		fd   int
		path func(string) string
	}{
		{"/dev/stdout", 1, func(string) string { return "/dev/stdout" }},
		// Matched only by name: stdout is not log, so os.SameFile does not match.
		{"/dev/fd/3", 3, func(string) string { return "/dev/fd/3" }},
		// Matched only by os.SameFile: the redirected file under its own name.
		{"the file stdout goes to", 1, func(log string) string { return log }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := writeInChild(t, tc.fd, tc.path); got != "old\nnew\n" {
				t.Errorf("log.txt = %q, want %q", got, "old\nnew\n")
			}
		})
	}
}

func TestCheckOutputFileReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	for _, path := range []string{filepath.Join(dir, "new"), filepath.Join(dir, "file")} {
		cmd, _ := outputCmd(t, path)
		if err := CheckOutputFile(cmd); err == nil {
			t.Errorf("%q: no error for a read-only directory", path)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the check left files behind: %v", entries)
	}
}

func TestCheckOutputFileMissingDirectoryNamesIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	cmd, _ := outputCmd(t, filepath.Join(dir, "out.csv"))
	err := CheckOutputFile(cmd)
	if err == nil || !strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), ".part") {
		t.Errorf("err = %v, want it to name %s and no .part file", err, dir)
	}
}

// A regular file under /dev (tmpfs on Linux) is replaced like any other file.
func TestOutputFileRegularFileUnderDevIsReplaced(t *testing.T) {
	dir, err := os.MkdirTemp("/dev/shm", "bartolo-test-")
	if err != nil {
		t.Skip("no writable /dev/shm")
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "out.csv")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeOutputFile(path, bytes.NewBufferString("new\n").WriteTo); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "new\n" {
		t.Errorf("out.csv = %q, want %q", data, "new\n")
	}
}

// Each name rule of writtenInPlace on its own, with a regular file that is not
// stdout or stderr. The target rule is the macOS case: there /dev/stdout
// resolves to /dev/fd/1, while Linux resolves it to the real file.
func TestWrittenInPlaceByName(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	plain := f.Name()
	for _, tc := range []struct {
		name, path, target string
		want               bool
	}{
		{"plain file", plain, plain, false},
		{"target is an fd path", plain, "/dev/fd/1", true},
		{"path is an fd path", "/dev/fd/3", plain, true},
		{"proc fd path", "/proc/self/fd/4", plain, true},
	} {
		if got := writtenInPlace(tc.path, tc.target, info); got != tc.want {
			t.Errorf("%s: writtenInPlace(%q, %q) = %v, want %v", tc.name, tc.path, tc.target, got, tc.want)
		}
	}
}
