package sdkmodel

// Page describes a forward cursor, either returned by the API or taken from
// the last item when has_more is true. Keep the inference shared by SDKs.
type Page struct {
	Cursor *Param
	Before *Param
	Next   *Field
	More   *Field
	Items  *Field
	ID     *Field
}

// Pagination only infers pagination for recognized request and response pairs.
// A list with a limit alone does not establish how to fetch the next page.
func (op *Operation) Pagination(response *Content) *Page {
	if op.Method != "GET" || response.Encoding != EncodingJSON || response.Type.Nullable {
		return nil
	}
	t := response.Type.Type
	if t.Kind != KindObject {
		return nil
	}
	query := map[string]*Param{}
	for _, p := range op.Params {
		if p.In == "query" && plainString(p.Type) && !p.Type.Nullable && !p.Required {
			query[p.Name] = p
		}
	}
	more := namedField(t, "has_more", "hasMore")
	if more != nil && (more.Type.Type.Kind != KindBoolean || more.Type.Nullable) {
		return nil
	}
	for _, pair := range [][2]string{{"cursor", "next_cursor"}, {"page_token", "next_page_token"}, {"pageToken", "nextPageToken"}} {
		next := namedField(t, pair[1])
		if p := query[pair[0]]; p != nil && next != nil && plainString(next.Type) {
			return &Page{Cursor: p, Next: next, More: more}
		}
	}
	cursor := query["starting_after"]
	if cursor == nil || more == nil {
		return nil
	}
	page := &Page{Cursor: cursor, Before: query["ending_before"], More: more}
	if next := namedField(t, "last_id"); next != nil && plainString(next.Type) {
		page.Next = next
		return page
	}
	items := namedField(t, "data")
	if items == nil || items.Type.Nullable || items.Type.Type.Kind != KindArray {
		return nil
	}
	elem := items.Type.Type.Elem
	if elem.Nullable || elem.Type.Kind != KindObject {
		return nil
	}
	id := namedField(elem.Type, "id", "_id")
	if id == nil || !plainString(id.Type) {
		return nil
	}
	page.Items, page.ID = items, id
	return page
}

func plainString(r Ref) bool {
	if r.Type.Kind != KindString {
		return false
	}
	switch r.Type.Format {
	case "date-time", "binary", "byte":
		return false
	}
	return true
}

func namedField(t *Type, names ...string) *Field {
	for _, name := range names {
		for _, f := range t.Fields {
			if f.Name == name {
				return f
			}
		}
	}
	return nil
}
