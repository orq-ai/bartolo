package sdkclient

import (
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func (m *method) paramName(p *sdkmodel.Param) string {
	for _, a := range m.params {
		if a.p == p {
			return a.name
		}
	}
	panic("pagination parameter is not in the operation")
}

func (g *generator) tsPagination(b *source, m *method, arg, result string) {
	p := m.page
	cursor := m.paramName(p.Cursor)
	b.line("\n  /** Fetch forward pages on demand. */")
	b.line("  async *%s(%soptions: RequestOptions = {}): AsyncIterable<%s> {", m.pages, arg, result)
	if p.Before != nil {
		b.line(`    if (request.%s != null) throw new Error("Forward pagination cannot use ending_before");`, m.paramName(p.Before))
	}
	b.line("    const seen = new Set<string>();")
	b.line("    if (request.%s) seen.add(request.%s);", cursor, cursor)
	b.line("    for (;;) {")
	b.line("      const page = await this.%s(request, options);", m.name)
	b.line("      yield page;")
	if p.More != nil {
		b.line("      if (page.%s === false) return;", g.fields[p.More])
	}
	if p.Next != nil {
		b.line("      const next = page.%s;", g.fields[p.Next])
		if p.More == nil {
			b.line("      if (!next) return;")
		} else if !p.More.Required {
			b.line("      if (!next && !page.%s) return;", g.fields[p.More])
		}
	} else {
		if !p.More.Required {
			b.line("      if (!page.%s) return;", g.fields[p.More])
		}
		b.line("      const next = page.%s?.at(-1)?.%s;", g.fields[p.Items], g.fields[p.ID])
	}
	b.line(`      if (!next || seen.has(next)) throw new Error("Missing or repeated pagination cursor");`)
	b.line("      seen.add(next);")
	b.line("      request = { ...request, %s: next };\n    }\n  }", cursor)
}

func (g *generator) pyPagination(b *source, m *method, prefix, suffix, await, iterator, result string) {
	p := m.page
	cursor := m.paramName(p.Cursor)
	b.line("\n    %sdef %s%s(\n        self, *,", prefix, m.pages, suffix)
	var args []string
	for _, a := range m.params {
		def := ""
		if !a.p.Required {
			def = " = UNSET"
		}
		b.line("        %s: %s%s,", a.name, g.pyRef(a.p.Type, "models.", true), def)
		args = append(args, a.name+"="+a.name)
	}
	b.line("        options: RequestOptions | None = None,\n    ) -> %s[%s]:", iterator, result)
	b.line(`        """Fetch forward pages on demand."""`)
	if p.Before != nil {
		b.line("        if %s is not UNSET:", m.paramName(p.Before))
		b.line(`            raise ValueError("Forward pagination cannot use ending_before")`)
	}
	b.line("        _seen = set() if %s is UNSET else {%s}", cursor, cursor)
	b.line("        while True:")
	b.line("            _page = %sself.%s%s(%s, options=options)", await, m.name, suffix, strings.Join(args, ", "))
	b.line("            yield _page")
	if p.More != nil {
		b.line("            if _page.%s is False:\n                return", g.fields[p.More])
	}
	if p.Next != nil {
		b.line("            _next = _page.%s", g.fields[p.Next])
		if p.More == nil {
			b.line("            if not _next:\n                return")
		} else if !p.More.Required {
			b.line("            if not _next and not _page.%s:\n                return", g.fields[p.More])
		}
	} else {
		if !p.More.Required {
			b.line("            if not _page.%s:\n                return", g.fields[p.More])
		}
		b.line("            _next = _page.%s[-1].%s if _page.%s else None", g.fields[p.Items], g.fields[p.ID], g.fields[p.Items])
	}
	b.line("            if not _next or _next in _seen:")
	b.line(`                raise ValueError("Missing or repeated pagination cursor")`)
	b.line("            _seen.add(_next)\n            %s = _next", cursor)
}
