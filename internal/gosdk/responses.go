package gosdk

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

type result struct {
	mediaType string
	contents  []statusContent
	envelope  string
}

type statusContent struct {
	status  string
	content *sdkmodel.Content
}

// Emit one method per media type. For JSON + SSE this is Create and
// CreateStream, or Stream and StreamJSON when the operation is named Stream.
func operationResults(op *sdkmodel.Operation) []result {
	results := []result{}
	indices := map[string]int{}
	for _, r := range op.Responses {
		if !r.Success() {
			continue
		}
		for _, c := range r.Contents {
			i, ok := indices[c.MediaType]
			if !ok {
				i = len(results)
				indices[c.MediaType] = i
				results = append(results, result{mediaType: c.MediaType})
			}
			results[i].contents = append(results[i].contents, statusContent{status: r.Status, content: c})
		}
	}
	if len(results) == 0 {
		return []result{{}}
	}
	preferred := sdkmodel.EncodingJSON
	if strings.HasSuffix(strings.ToLower(op.Name), "stream") {
		preferred = sdkmodel.EncodingEventStream
	}
	for i, r := range results {
		if r.contents[0].content.Encoding == preferred {
			results[0], results[i] = results[i], results[0]
			break
		}
	}
	return results
}

func suffix(c *sdkmodel.Content) string {
	switch c.Encoding {
	case sdkmodel.EncodingEventStream:
		return "Stream"
	case sdkmodel.EncodingJSONLines:
		return "JSONLines"
	case sdkmodel.EncodingBinary:
		return "Download"
	case sdkmodel.EncodingOther:
		return exported(c.MediaType)
	default:
		return exported(string(c.Encoding))
	}
}

func (g *generator) resultType(s *source, m *method) string {
	contents := m.result.contents
	if len(contents) == 0 {
		return ""
	}
	first := contents[0].content
	typ := g.responseType(s, first)
	for _, c := range contents[1:] {
		if g.responseType(s, c.content) == typ && c.content.Sentinel == first.Sentinel && c.content.Envelope == first.Envelope {
			continue
		}
		name := g.names.claim(m.group.path + m.name + "Result")
		m.result.envelope = name
		s.line("// %s holds the response for exactly one HTTP status.", name)
		s.line("type %s struct {", name)
		s.line("StatusCode int")
		for _, item := range contents {
			s.line("Status%s %s", exportedStatus(item.status), g.responseType(s, item.content))
		}
		s.line("}\n")
		return "*" + name
	}
	return typ
}

func exportedStatus(status string) string {
	return strings.TrimPrefix(exported(status), "X")
}

func (g *generator) responseType(s *source, c *sdkmodel.Content) string {
	switch c.Encoding {
	case sdkmodel.EncodingEventStream, sdkmodel.EncodingJSONLines:
		return "*Stream[" + g.eventType(s, c) + "]"
	case sdkmodel.EncodingJSON:
		if c.Type.Type.Format != "binary" {
			return "*" + g.ref(s, c.Type, false)
		}
	case sdkmodel.EncodingText:
		return "*string"
	}
	s.imports["io"] = true
	return "io.ReadCloser"
}

func (g *generator) eventType(s *source, c *sdkmodel.Content) string {
	// Some APIs describe the JSON Lines file rather than an individual line.
	if c.Encoding == sdkmodel.EncodingJSONLines && c.Type.Type.Kind == sdkmodel.KindString {
		s.imports["encoding/json"] = true
		return "json.RawMessage"
	}
	return g.ref(s, c.Type, false)
}

func (g *generator) readResult(s *source, m method) {
	if m.result.envelope == "" {
		g.readContent(s, m.result.contents[0].content, "")
		return
	}
	s.line("result := &%s{StatusCode:resp.StatusCode}", m.result.envelope)
	s.line("switch {")
	for _, item := range m.result.contents {
		if item.status == "2XX" {
			continue
		}
		code, err := strconv.Atoi(item.status)
		if err != nil {
			continue
		}
		s.line("case resp.StatusCode==%d:", code)
		g.readContent(s, item.content, "result.Status"+exportedStatus(item.status))
	}
	s.line("default:")
	last := m.result.contents[len(m.result.contents)-1]
	if last.status == "2XX" {
		g.readContent(s, last.content, "result.Status2XX")
	} else {
		s.imports["fmt"] = true
		s.line("closeBody(resp.Body)")
		s.line("return nil, fmt.Errorf(\"unexpected HTTP status %%d\",resp.StatusCode)")
	}
	s.line("}")
	s.line("return result,err")
}

func (g *generator) readContent(s *source, c *sdkmodel.Content, target string) {
	var expr string
	switch c.Encoding {
	case sdkmodel.EncodingEventStream, sdkmodel.EncodingJSONLines:
		mode := "eventData"
		if c.Encoding == sdkmodel.EncodingJSONLines {
			mode = "jsonLines"
		} else if c.Envelope {
			mode = "eventFrame"
		}
		expr = fmt.Sprintf("openStream[%s](resp,%s,%q),nil", g.eventType(s, c), mode, c.Sentinel)
	case sdkmodel.EncodingText:
		expr = "readText(resp)"
	case sdkmodel.EncodingJSON:
		if c.Type.Type.Format != "binary" {
			expr = "readJSON[" + g.ref(s, c.Type, false) + "](resp)"
		}
	}
	if expr == "" {
		expr = "resp.Body,nil"
	}
	if target == "" {
		s.line("return %s", expr)
	} else {
		s.line("%s,err=%s", target, expr)
	}
}
