package sdkclient

import (
	"maps"
	"slices"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func (g *generator) rustClient(b *source) {
	b.WriteString(TSHeader)
	b.line(`#[allow(unused_imports)]`)
	b.line("use super::{models::*, runtime::*, schema::{self, Nullable, Presence}};")
	b.line("#[allow(unused_imports)]\nuse serde::{Deserialize, Serialize};")
	b.line("use serde_json::Value;")
	b.line("\n#[derive(Clone)]\npub struct %s {", g.ClientName)
	if len(g.services) == 1 && len(g.services[0].methods) == 0 {
		b.line("    #[allow(dead_code)] // No operations selected for this language.")
	}
	b.line("    transport: Transport,\n}")
	b.line("\nimpl ClientBuilder {")
	b.line("    pub fn build(self) -> Result<%s, Error> {", g.ClientName)
	b.line("        Ok(%s { transport: self.finish()? })\n    }\n}", g.ClientName)
	for _, s := range g.services {
		g.rustService(b, s)
	}
	g.rustErrors(b)
}

func (g *generator) rustService(b *source, s *service) {
	var methods source
	owner := s.class
	lifetime := "'_"
	transport := "&self.transport"
	if s.path == "" {
		methods.line("impl %s {", owner)
		methods.line("    pub fn builder() -> ClientBuilder {\n        ClientBuilder::default()\n    }")
	} else {
		owner = s.path
		lifetime = "'a"
		transport = "self.transport"
		b.line("\n#[derive(Clone, Copy)]")
		b.line("pub struct %s<'a> {\n    transport: &'a Transport,\n}", s.class)
		methods.line("impl<'a> %s<'a> {", s.class)
	}
	for _, child := range s.children {
		methods.line("\n    pub fn %s(&self) -> %s<%s> {", child.name, child.class, lifetime)
		methods.line("        %s { transport: %s }\n    }", child.class, transport)
	}
	for _, m := range s.methods {
		base := nativeType(owner) + nativeType(m.name)
		fields := make([]rustField, 0, len(m.params)+1)
		for _, arg := range m.params {
			fields = append(fields, rustField{
				name: arg.name, wire: arg.name, ty: g.rustType(arg.p.Type.Type),
				required: arg.p.Required, nullable: arg.p.Type.Nullable,
			})
		}
		if m.body != nil {
			fields = append(fields, rustField{
				name: m.bodyName, wire: m.bodyName, ty: g.rustType(m.body.Type.Type),
				required: m.op.Body.Required, nullable: m.body.Type.Nullable,
			})
		}
		sig, input := "", "()"
		if len(fields) > 0 {
			args := rustStruct{name: g.names.claim(base + "Params"), fields: fields}
			b.line("")
			args.render(b)
			sig = ", params: " + args.name
			input = "params"
		}
		result := g.rustResult(b, m, base)
		request := "Request<" + result + ">"
		if c := first(m.results); c != nil {
			switch c.Encoding {
			case sdkmodel.EncodingBinary:
				request = "DownloadRequest"
			case sdkmodel.EncodingEventStream, sdkmodel.EncodingJSONLines:
				if c.Encoding == sdkmodel.EncodingEventStream && !c.Envelope {
					result = "ServerEvent<" + result + ">"
				}
				request = "StreamRequest<" + result + ">"
			}
		}
		methods.line("\n    // %s", summary(m.op))
		methods.line("    pub fn %s(&self%s) -> %s {", m.name, sig, request)
		methods.line("        Request::new(%s, %s, %s)\n    }", transport, rustString(s.key(m)), input)
		if m.pages != "" {
			methods.line("\n    pub fn %s(&self%s) -> ResponseStream<%s> {", m.pages, sig, result)
			methods.line("        self.%s(params).pages()\n    }", m.name)
		}
	}
	methods.line("}")
	b.line("\n%s", methods.String())
}

// Dispatch distinct success bodies by status, not by guessing a JSON shape.
func (g *generator) rustResult(b *source, m *method, base string) string {
	c := first(m.results)
	if c == nil {
		return "()"
	}
	if len(m.results) <= 1 || streaming(c) || c.Encoding == sdkmodel.EncodingBinary {
		return g.rustRef(c.Type)
	}
	name := g.names.claim(base + "Result")
	b.line("\n#[derive(Clone, Debug, Deserialize)]\npub enum %s {", name)
	for _, code := range slices.Sorted(maps.Keys(m.results)) {
		if c := m.results[code]; c != nil {
			b.line("    Status%s(Box<%s>),", code, g.rustRef(c.Type))
		} else {
			b.line("    Status%s,", code)
		}
	}
	b.line("}")
	return name
}

func (g *generator) rustErrors(b *source) {
	used := scope{}
	var cases source
	b.line("\n#[derive(Debug)]\npub enum ApiErrorBody {")
	for _, s := range g.services {
		for _, m := range s.methods {
			for _, r := range m.op.Responses {
				if r.Success() || len(r.Contents) == 0 {
					continue
				}
				name := used.claim(nativeType(s.path+"_"+m.name) + upper(r.Status))
				b.line("    %s(Box<%s>),", name, g.rustRef(r.Contents[0].Type))
				cases.line("        (%s, %s) => serde_json::from_value(value).ok().map(ApiErrorBody::%s),",
					rustString(s.key(m)), rustString(r.Status), name)
			}
		}
	}
	b.line("}\n")
	b.line("pub(super) fn error_body(key: &str, status: &str, value: Value) -> Option<ApiErrorBody> {")
	if len(used) == 0 {
		b.line("    let _ = (key, status, value);\n    None")
	} else {
		b.line("    match (key, status) {")
		b.WriteString(cases.String())
		b.line("        _ => None,\n    }")
	}
	b.line("}")
}
