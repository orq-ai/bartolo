package gosdk

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

type service struct {
	field      string
	name       string
	path       string
	children   []*service
	operations []*sdkmodel.Operation
	members    scope
}

func (g *generator) services() ([]*service, error) {
	root := &service{name: g.options.ClientName, members: scope{}}
	groups := []*service{root}
	index := map[string]*service{}
	for _, op := range g.model.Operations {
		op = op.ForLanguage("go")
		if op == nil {
			continue
		}
		parent := root
		for i, part := range op.Group {
			path := strings.Join(op.Group[:i+1], "\x00")
			child := index[path]
			if child == nil {
				field := exported(part)
				if parent.members[field] {
					return nil, fmt.Errorf("SDK group %q collides with %s.%s, set x-sdk-go.group", part, parent.name, field)
				}
				parent.members[field] = true
				child = &service{field: field, path: parent.path + field, members: scope{}}
				child.name = g.names.claim(child.path + "Service")
				parent.children = append(parent.children, child)
				groups = append(groups, child)
				index[path] = child
			}
			parent = child
		}
		method := exported(op.Name)
		if parent.members[method] {
			return nil, fmt.Errorf("%s %s collides with %s.%s, set x-sdk-go.name", op.Method, op.Path, parent.name, method)
		}
		parent.members[method] = true
		parent.operations = append(parent.operations, op)
	}
	return groups, nil
}

func (g *generator) client(s *source) error {
	groups, err := g.services()
	if err != nil {
		return err
	}
	root := groups[0]
	title := cmp.Or(oneLine(g.model.Title), "the API")
	s.pkgDoc = "provides a client for " + title + ". Use New to configure it."
	for _, group := range groups {
		if group == root {
			s.line("// %s is a client for %s. Construct it with New.", group.name, title)
		} else {
			s.line("// %s groups the %s operations.", group.name, group.path)
		}
		s.line("type %s struct {", group.name)
		s.line("client *transport")
		for _, child := range group.children {
			s.line("%s *%s", child.field, child.name)
		}
		s.line("}\n")
	}
	s.line("// New creates a client. Clients may be shared between goroutines.")
	s.line("func New(opts ...Option) (*%s,error) {", root.name)
	s.line("c, err := newTransport(defaults{")
	servers := make([]string, 0, len(g.model.Servers))
	for _, server := range g.model.Servers {
		servers = append(servers, server.URL)
	}
	s.line("servers: %s,", stringSlice(servers))
	s.line("agent: %q,", g.options.UserAgent)
	s.line("timeout: %d,", g.options.Timeout)
	s.line("retries: %d,", g.options.Retries)
	s.line("schemes: map[string]authScheme{")
	for _, scheme := range g.model.Security {
		kind := scheme.Type
		switch kind {
		case "http":
			kind = "http:" + scheme.Scheme
		case "oauth2", "openIdConnect":
			kind = "http:bearer"
		}
		s.line("%q: {kind:%q,in:%q,name:%q},", scheme.Name, kind, scheme.In, scheme.ParamName)
	}
	s.line("},")
	s.line("}, opts)")
	s.line("if err != nil {return nil,err}")
	s.line("return &%s{", root.name)
	root.initFields(s)
	s.line("},nil")
	s.line("}\n")
	for _, group := range groups {
		for _, op := range group.operations {
			if err := g.operation(s, group, op); err != nil {
				return err
			}
		}
	}
	return nil
}

func (group *service) initFields(s *source) {
	s.line("client:c,")
	for _, child := range group.children {
		s.line("%s:&%s{", child.field, child.name)
		child.initFields(s)
		s.line("},")
	}
}

type method struct {
	group  *service
	op     *sdkmodel.Operation
	name   string
	params string
	fields map[*sdkmodel.Param]string
	body   *sdkmodel.Content
	result result
}

func (g *generator) operation(s *source, group *service, op *sdkmodel.Operation) error {
	s.imports["context"] = true
	bodies := []*sdkmodel.Content{nil}
	if op.Body != nil && len(op.Body.Contents) > 0 {
		bodies = op.Body.Contents
	}
	results := operationResults(op)
	for i, body := range bodies {
		name := exported(op.Name)
		if i > 0 {
			name = group.members.claim(name + suffix(body))
		}
		m := method{group: group, op: op, name: name, body: body, fields: map[*sdkmodel.Param]string{}}
		if len(op.Params) > 0 || body != nil {
			m.params = g.names.claim(group.path + name + "Params")
			g.parameters(s, &m)
		}
		for j, res := range results {
			m.name = name
			if j > 0 {
				m.name = group.members.claim(name + suffix(res.contents[0].content))
			}
			m.result = res
			if err := g.emitMethod(s, m); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *generator) parameters(s *source, m *method) {
	s.line("// %s holds the arguments for %s.%s.", m.params, m.group.name, m.name)
	s.line("type %s struct {", m.params)
	used := scope{"Body": m.body != nil}
	for _, p := range m.op.Params {
		name := exported(cmp.Or(p.SDKName, p.Name))
		if used[name] {
			name = exported(p.In) + name
		}
		m.fields[p] = used.claim(name)
		s.doc("", p.Description, p.Deprecated)
		s.line("%s %s", m.fields[p], g.ref(s, p.Type, !p.Required))
	}
	if m.body != nil {
		var typ string
		switch m.body.Encoding {
		case sdkmodel.EncodingBinary, sdkmodel.EncodingOther:
			s.imports["io"] = true
			typ = "io.Reader"
		default:
			typ = g.fieldType(s, m.body.Type, !m.op.Body.Required, m.body.Encoding == sdkmodel.EncodingMultipart)
		}
		s.doc("", m.op.Body.Description, false)
		s.line("Body %s", typ)
	}
	s.line("}\n")
}

func (g *generator) emitMethod(s *source, m method) error {
	op := m.op
	ret := g.resultType(s, &m)
	sig := "error"
	if ret != "" {
		sig = "(" + ret + ",error)"
	}
	description := "calls " + op.Method + " " + op.Path + "."
	if summary := cmp.Or(op.Summary, op.Description); summary != "" {
		description += " " + summary
	}
	s.doc(m.name, description, op.Deprecated)
	args := "ctx context.Context, "
	if m.params != "" {
		args += "params " + m.params + ", "
	}
	s.line("func (s *%s) %s(%sopts ...Option) %s {", m.group.name, m.name, args, sig)
	g.enableStreaming(s, m)
	s.line("resp,err:=s.client.do(ctx,request{")
	s.line("method:%q,path:%q,", op.Method, op.Path)
	if len(op.Security) > 0 {
		s.line("security:[][]string{")
		for _, r := range op.Security {
			s.line("%s,", stringSlice(slices.Sorted(maps.Keys(r))))
		}
		s.line("},")
	}
	if op.Timeout > 0 {
		s.line("timeout:%d,", op.Timeout)
	}
	if len(op.Params) > 0 {
		s.line("params:[]parameter{")
		for _, p := range op.Params {
			s.line("{name:%q,in:%q,style:%q,explode:%t,required:%t,value:params.%s},",
				p.Name, p.In, p.Style, p.Explode, p.Required, m.fields[p])
		}
		s.line("},")
	}
	if m.body != nil {
		s.line("body:payload{encoding:%q, mediaType:%q, required:%t, value:params.Body},",
			m.body.Encoding, m.body.MediaType, op.Body.Required)
	}
	if m.result.mediaType != "" {
		s.line("accept:%q,", m.result.mediaType)
	}
	g.emitErrors(s, op)
	s.line("}, opts)")
	if ret == "" {
		s.line("if err!=nil{return err}")
		s.line("return discard(resp)")
	} else {
		s.line("if err!=nil{return nil,err}")
		g.readResult(s, m)
	}
	s.line("}\n")
	return g.pagination(s, m, ret)
}

func (g *generator) emitErrors(s *source, op *sdkmodel.Operation) {
	var started bool
	for _, r := range op.Responses {
		if r.Success() {
			continue
		}
		if !started {
			s.line("errors:map[string]errorDecoder{")
			started = true
		}
		decoder := "nil"
		for _, c := range r.Contents {
			if c.Encoding == sdkmodel.EncodingJSON {
				decoder = "decodeError[" + g.ref(s, c.Type, false) + "]"
				break
			}
		}
		s.line("%q:%s,", r.Status, decoder)
	}
	if started {
		s.line("},")
	}
}

// Some JSON APIs choose streaming from a request field as well as Accept.
// Parameters are passed by value. Copy an optional body before setting the
// field so calling the stream method never mutates the caller's payload.
func (g *generator) enableStreaming(s *source, m method) {
	if m.body == nil || m.body.Encoding != sdkmodel.EncodingJSON || len(m.result.contents) == 0 {
		return
	}
	if m.result.contents[0].content.Encoding != sdkmodel.EncodingEventStream {
		return
	}
	for _, f := range m.body.Type.Type.Fields {
		if f.Name != "stream" || f.Type.Type.Kind != sdkmodel.KindBoolean || f.ReadOnly {
			continue
		}
		value := "true"
		if f.Type.Nullable {
			value = "Some(true)"
		} else if !f.Required {
			value = "Ptr(true)"
		}
		switch {
		case m.body.Type.Nullable:
			s.line("body,_:=params.Body.Get()")
			s.line("body.%s=%s", g.fields[f], value)
			s.line("params.Body=Some(body)")
		case !m.op.Body.Required:
			s.line("var body %s", g.ref(s, m.body.Type, false))
			s.line("if params.Body!=nil {body=*params.Body}")
			s.line("body.%s=%s", g.fields[f], value)
			s.line("params.Body=&body")
		default:
			s.line("params.Body.%s=%s", g.fields[f], value)
		}
		return
	}
}
