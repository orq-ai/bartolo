package gosdk

import "github.com/orq-ai/bartolo/internal/sdkmodel"

func (g *generator) pagination(s *source, m method, ret string) error {
	if len(m.result.contents) != 1 || m.body != nil {
		return nil
	}
	page := m.op.Pagination(m.result.contents[0].content)
	if page == nil {
		return nil
	}
	s.imports["iter"] = true
	s.imports["errors"] = true
	name := m.group.members.claim(m.name + "Pages")
	cursor := m.fields[page.Cursor]
	s.line("// %s fetches forward pages on demand. Breaking the loop stops requests.", name)
	s.line("func (s *%s) %s(ctx context.Context, params %s, opts ...Option) iter.Seq2[%s,error] {",
		m.group.name, name, m.params, ret)
	s.line("return func(yield func(%s,error)bool){", ret)
	if page.Before != nil {
		s.line("if params.%s!=nil {yield(nil,errors.New(\"forward pagination cannot use ending_before\"));return}", m.fields[page.Before])
	}
	s.line("next:=params")
	s.line("seen:=map[string]bool{}")
	s.line("if next.%s!=nil {seen[*next.%s]=true}", cursor, cursor)
	s.line("for {")
	s.line("page,err:=s.%s(ctx,next,opts...)", m.name)
	s.line("if err!=nil {yield(nil,err);return}")
	s.line("if page==nil || !yield(page,nil) {return}")
	if page.More != nil {
		more := "page." + g.fields[page.More]
		if page.More.Required {
			s.line("if !%s {return}", more)
		} else {
			s.line("if %s!=nil && !*%s {return}", more, more)
			if page.Next == nil {
				s.line("if %s==nil {return}", more)
			}
		}
	}
	s.line("var cursor string")
	if page.Next != nil {
		g.cursor(s, "page", page.Next)
		if page.More == nil {
			s.line("if cursor==\"\" {return}")
		} else if !page.More.Required {
			s.line("if cursor==\"\" && page.%s==nil {return}", g.fields[page.More])
		}
	} else {
		s.line("items:=page.%s", g.fields[page.Items])
		s.line("if len(items)>0 {")
		g.cursor(s, "items[len(items)-1]", page.ID)
		s.line("}")
	}
	s.line("if cursor==\"\" || seen[cursor] {yield(nil,errors.New(\"missing or repeated pagination cursor\"));return}")
	s.line("seen[cursor]=true")
	s.line("next.%s=&cursor", cursor)
	s.line("}\n}\n}\n")
	return nil
}

func (g *generator) cursor(s *source, owner string, f *sdkmodel.Field) {
	field := owner + "." + g.fields[f]
	switch {
	case f.Type.Nullable:
		s.line("cursor,_=%s.Get()", field)
	case f.Required:
		s.line("cursor=%s", field)
	default:
		s.line("if %s!=nil {cursor=*%s}", field, field)
	}
}
