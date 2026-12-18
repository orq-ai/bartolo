package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"reflect"
	"slices"
	"strings"
)

// File streams a multipart field. The caller owns Reader and closes it after use.
type File struct {
	Name        string
	ContentType string
	Reader      io.Reader
}

type payload struct {
	encoding  string
	mediaType string
	value     any
	required  bool
}

func (p payload) attach(req *http.Request) error {
	if absent(p.value) {
		if p.required {
			return errors.New("missing request body")
		}
		return nil
	}
	contentType := p.mediaType
	var body io.Reader
	switch p.encoding {
	case "json":
		data, err := json.Marshal(p.value)
		if err != nil {
			return fmt.Errorf("encode JSON request: %w", err)
		}
		body = bytes.NewReader(data)
	case "text":
		v, err := wireValue(p.value)
		if err != nil {
			return err
		}
		body = strings.NewReader(scalar(v))
	case "binary", "other":
		reader, ok := p.value.(io.Reader)
		if !ok {
			return errors.New("binary body must implement io.Reader")
		}
		body = reader
	case "form":
		v, err := wireValue(p.value)
		if err != nil {
			return err
		}
		fields, ok := v.(map[string]any)
		if !ok {
			return errors.New("form data must be an object")
		}
		values := make(url.Values)
		for _, k := range slices.Sorted(maps.Keys(fields)) {
			parameter{name: k, style: "form", explode: true}.addQuery(values, fields[k])
		}
		body = strings.NewReader(values.Encode())
	case "multipart":
		reader, writer := io.Pipe()
		form := multipart.NewWriter(writer)
		contentType = form.FormDataContentType()
		go func() {
			err := writeForm(form, p.value)
			if err == nil {
				err = form.Close()
			}
			_ = writer.CloseWithError(err)
		}()
		body = reader
	default:
		return fmt.Errorf("unsupported body encoding %q", p.encoding)
	}
	// Let net/http set ContentLength and GetBody for replayable readers.
	encoded, err := http.NewRequestWithContext(req.Context(), req.Method, req.URL.String(), body)
	if err != nil {
		if closer, ok := body.(io.Closer); ok {
			closeBody(closer)
		}
		return err
	}
	req.Body, req.ContentLength, req.GetBody = encoded.Body, encoded.ContentLength, encoded.GetBody
	req.Header.Set("Content-Type", contentType)
	return nil
}

func writeForm(form *multipart.Writer, value any) error {
	v := reflect.Indirect(reflect.ValueOf(value))
	if v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String {
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
		for _, key := range keys {
			if err := writePart(form, key.String(), v.MapIndex(key).Interface()); err != nil {
				return err
			}
		}
		return nil
	}
	if v.Kind() != reflect.Struct {
		return errors.New("multipart request must be an object")
	}
	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if err := writePart(form, name, v.Field(i).Interface()); err != nil {
			return fmt.Errorf("multipart field %q: %w", name, err)
		}
	}
	return nil
}

func writePart(form *multipart.Writer, name string, value any) error {
	if absent(value) {
		return nil
	}
	if strings.ContainsAny(name, "\r\n") {
		return errors.New("invalid part name")
	}
	v := reflect.Indirect(reflect.ValueOf(value))
	if file, ok := v.Interface().(File); ok {
		return writeFile(form, name, file)
	}
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() != reflect.Uint8 {
		for i := 0; i < v.Len(); i++ {
			if err := writePart(form, name, v.Index(i).Interface()); err != nil {
				return err
			}
		}
		return nil
	}
	field, err := wireValue(value)
	if err != nil {
		return err
	}
	return form.WriteField(name, scalar(field))
}

func writeFile(form *multipart.Writer, name string, file File) error {
	if file.Reader == nil || file.Name == "" || strings.ContainsAny(file.Name+file.ContentType, "\r\n") {
		return errors.New("invalid multipart file")
	}
	if file.ContentType == "" {
		file.ContentType = "application/octet-stream"
	}
	header := make(textproto.MIMEHeader)
	disposition := mime.FormatMediaType("form-data", map[string]string{
		"name": name, "filename": file.Name,
	})
	header.Set("Content-Disposition", disposition)
	header.Set("Content-Type", file.ContentType)
	part, err := form.CreatePart(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(part, file.Reader)
	return err
}
