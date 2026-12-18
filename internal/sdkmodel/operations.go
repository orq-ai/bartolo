package sdkmodel

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
)

var methodOrder = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE"}

// buildOperations models every operation the SDK exposes.
func (b *builder) buildOperations() error {
	if b.doc.Paths == nil {
		return nil
	}
	paths := b.doc.Paths.Map()
	// Where each client method comes from, to report a name used twice.
	sources := map[string]string{}
	for _, path := range sortedKeys(paths) {
		item := paths[path]
		if item == nil || ignored(item.Extensions) {
			continue
		}
		operations := item.Operations()
		for _, method := range methodOrder {
			op := operations[method]
			if op == nil || ignored(op.Extensions) {
				continue
			}
			built := b.operation(path, method, item, op)
			key := strings.Join(append(append([]string{}, built.Group...), built.Name), ".")
			source := method + " " + path
			if other, taken := sources[key]; taken {
				return fmt.Errorf("%s and %s are both the SDK method %q: set x-sdk-name or x-sdk-group on one of them", other, source, key)
			}
			sources[key] = source
			b.model.Operations = append(b.model.Operations, built)
		}
	}
	return nil
}

func (b *builder) operation(path, method string, item *openapi3.PathItem, op *openapi3.Operation) *Operation {
	id := op.OperationID
	if id == "" {
		id = pascal(strings.ToLower(method) + " " + path)
	}
	out := &Operation{
		ID:          id,
		Method:      method,
		Path:        path,
		Summary:     op.Summary,
		Description: op.Description,
		Deprecated:  op.Deprecated,
		Timeout:     timeout(op.Extensions),
		Overrides:   overrides(op.Extensions),
	}

	if group, ok := annotation(op.Extensions, annGroup); ok {
		out.Group = groupPath(group)
	} else if len(op.Tags) > 0 {
		out.Group = []string{lowerFirst(pascal(op.Tags[0]))}
	}
	if out.Name = annotationString(op.Extensions, annName); out.Name == "" {
		out.Name = lowerFirst(pascal(id))
	}

	at := loc{
		origin: "#/paths/" + escapePointer(path) + "/" + strings.ToLower(method),
		name:   typeName(id),
	}
	b.params(out, at, item, op)
	b.body(out, at, op)
	b.responses(out, at, op)
	b.security(out, op)
	return out
}

// params models the path item's parameters and the operation's, which win
// over a path-level parameter of the same name and location.
func (b *builder) params(out *Operation, at loc, item *openapi3.PathItem, op *openapi3.Operation) {
	index := map[string]int{}
	for _, ref := range append(append(openapi3.Parameters{}, item.Parameters...), op.Parameters...) {
		if ref == nil || ref.Value == nil || ignored(ref.Value.Extensions) {
			continue
		}
		p := ref.Value
		key := p.In + ":" + p.Name
		param := &Param{
			Name:        p.Name,
			SDKName:     annotationString(p.Extensions, annName),
			In:          p.In,
			Required:    p.Required || p.In == openapi3.ParameterInPath,
			Description: p.Description,
			Deprecated:  p.Deprecated,
		}
		param.Style, param.Explode = serialization(p)
		// The key is the parameter's location and name, not its index, so a
		// parameter added before it does not move its types.
		typeAt := at.child("parameters", "").child(key, p.Name).through("schema")
		switch {
		case p.Schema != nil:
			param.Type = b.ref(p.Schema, typeAt)
			if p.Schema.Value != nil {
				param.Default = p.Schema.Value.Default
			}
		default:
			if len(p.Content) > 0 {
				b.warn("%s: parameter %q is described by `content`, which is not supported; using any", at.origin, p.Name)
			}
			param.Type = b.any()
		}
		if i, exists := index[key]; exists {
			out.Params[i] = param
			continue
		}
		index[key] = len(out.Params)
		out.Params = append(out.Params, param)
	}
}

// serialization returns a parameter's style and explode, with the defaults
// OpenAPI gives each location.
func serialization(p *openapi3.Parameter) (string, bool) {
	style := p.Style
	if style == "" {
		switch p.In {
		case openapi3.ParameterInQuery, openapi3.ParameterInCookie:
			style = openapi3.SerializationForm
		default:
			style = openapi3.SerializationSimple
		}
	}
	if p.Explode != nil {
		return style, *p.Explode
	}
	return style, style == openapi3.SerializationForm
}

func (b *builder) body(out *Operation, at loc, op *openapi3.Operation) {
	if op.RequestBody == nil || op.RequestBody.Value == nil || len(op.RequestBody.Value.Content) == 0 {
		return
	}
	body := op.RequestBody.Value
	out.Body = &Body{
		Required:    body.Required,
		Description: body.Description,
		Contents:    b.contents(body.Content, at.child("requestBody", "Request"), ""),
	}
}

func (b *builder) responses(out *Operation, at loc, op *openapi3.Operation) {
	if op.Responses == nil {
		return
	}
	responses := op.Responses.Map()
	statuses := sortedKeys(responses)

	// The one successful response with a body is "<Operation>Response"; when
	// there are several, each carries its status.
	successes := 0
	for _, status := range statuses {
		if ref := responses[status]; isSuccess(status) && ref != nil && ref.Value != nil && len(ref.Value.Content) > 0 {
			successes++
		}
	}
	for _, status := range statuses {
		ref := responses[status]
		if ref == nil || ref.Value == nil {
			continue
		}
		response := &Response{Status: status}
		if ref.Value.Description != nil {
			response.Description = *ref.Value.Description
		}
		word, event := responseWords(status, successes > 1)
		responseAt := at.child("responses", "").child(status, word)
		response.Contents = b.contents(ref.Value.Content, responseAt, at.name+event)
		out.Responses = append(out.Responses, response)
	}
}

// responseWords returns what a response's types add to the operation's name,
// and what the events of its stream are called.
func responseWords(status string, severalSuccesses bool) (word, event string) {
	switch {
	case !isSuccess(status):
		return "Error" + pascal(status), ""
	case severalSuccesses:
		return "Response" + status, "Event" + status
	}
	return "Response", "Event"
}

func isSuccess(status string) bool { return len(status) == 3 && status[0] == '2' }

// contents models a body's media types, JSON first. The first one's types are
// named after at; each of the others adds its media subtype. eventName, when
// set, names the events of an event stream.
func (b *builder) contents(content openapi3.Content, at loc, eventName string) []*Content {
	mediaTypes := sortedKeys(content)
	sort.SliceStable(mediaTypes, func(i, j int) bool {
		return encodingOf(mediaTypes[i]) == EncodingJSON && encodingOf(mediaTypes[j]) != EncodingJSON
	})
	var out []*Content
	for i, mediaType := range mediaTypes {
		media := content[mediaType]
		if media == nil {
			continue
		}
		c := &Content{
			MediaType: mediaType,
			Encoding:  encodingOf(mediaType),
			Sentinel:  annotationString(media.Extensions, annSentinel),
		}
		typeAt := at.child("content", "").child(mediaType, "").through("schema")
		switch {
		case c.Encoding == EncodingEventStream && eventName != "":
			typeAt.name = eventName
		case i > 0:
			typeAt.name += pascal(subtype(mediaType))
		}
		switch {
		case media.Schema != nil:
			c.Type = b.ref(media.Schema, typeAt)
		case c.Encoding == EncodingBinary:
			c.Type = Ref{Type: &Type{Kind: KindString, Format: "binary"}}
		case c.Encoding == EncodingText:
			c.Type = Ref{Type: &Type{Kind: KindString}}
		default:
			c.Type = b.any()
		}
		if c.Encoding == EncodingEventStream {
			c.Envelope = eventEnvelope(c.Type.Type)
			if v, ok := media.Extensions["x-sdk-sse-envelope"]; ok {
				c.Envelope = truthy(decoded(v))
			}
		}
		out = append(out, c)
	}
	return out
}

// Schemas can describe either the payload inside data: or the whole SSE
// frame (as in Speakeasy's data-only and event-discriminated conventions).
func eventEnvelope(t *Type) bool {
	if t.Kind == KindUnion {
		return t.Discriminator != nil && t.Discriminator.Property == "event"
	}
	if t.Kind != KindObject {
		return false
	}
	hasData := false
	for _, f := range t.Fields {
		switch f.Name {
		case "data":
			hasData = true
		case "id", "event", "retry":
		default:
			return false
		}
	}
	return hasData
}

var mediaEncodings = map[string]Encoding{
	"application/json":                  EncodingJSON,
	"multipart/form-data":               EncodingMultipart,
	"application/x-www-form-urlencoded": EncodingForm,
	"text/event-stream":                 EncodingEventStream,
	"application/jsonl":                 EncodingJSONLines,
	"application/jsonlines":             EncodingJSONLines,
	"application/x-jsonlines":           EncodingJSONLines,
	"application/x-ndjson":              EncodingJSONLines,
	"application/octet-stream":          EncodingBinary,
	"application/pdf":                   EncodingBinary,
}

// encodingOf classifies a media type by how a runtime reads and writes it.
func encodingOf(mediaType string) Encoding {
	mediaType = strings.ToLower(strings.TrimSpace(strings.SplitN(mediaType, ";", 2)[0]))
	if encoding, ok := mediaEncodings[mediaType]; ok {
		return encoding
	}
	main, sub, _ := strings.Cut(mediaType, "/")
	switch {
	case strings.HasSuffix(sub, "+json"):
		return EncodingJSON
	case main == "text":
		return EncodingText
	case main == "image" || main == "audio" || main == "video":
		return EncodingBinary
	}
	return EncodingOther
}

func subtype(mediaType string) string {
	_, sub, _ := strings.Cut(strings.SplitN(mediaType, ";", 2)[0], "/")
	return sub
}

// security records which schemes authenticate the operation: its own
// requirements, or the document's when it has none.
func (b *builder) security(out *Operation, op *openapi3.Operation) {
	requirements := b.doc.Security
	if op.Security != nil {
		requirements = *op.Security
		out.Public = len(requirements) == 0
	}
	for _, requirement := range requirements {
		out.Security = append(out.Security, SecurityRequirement(requirement))
	}
}

// timeout reads a timeout annotation, in milliseconds.
func timeout(ext map[string]any) time.Duration {
	value, _ := annotation(ext, annTimeout)
	var ms float64
	switch v := value.(type) {
	case float64:
		ms = v
	case int:
		ms = float64(v)
	case int64:
		ms = float64(v)
	case uint64:
		ms = float64(v)
	}
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms * float64(time.Millisecond))
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	runes := []rune(s)
	// Lower a leading run of capitals as one word: "APIKeys" is "apiKeys".
	for i := range runes {
		last := i == len(runes)-1
		if !unicode.IsUpper(runes[i]) || (i > 0 && !last && !unicode.IsUpper(runes[i+1])) {
			break
		}
		runes[i] = unicode.ToLower(runes[i])
	}
	return string(runes)
}
