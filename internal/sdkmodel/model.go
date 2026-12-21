// Package sdkmodel turns an OpenAPI document into the language-neutral model
// the SDK generators render: named types, the operations that use them, and
// the names both carry.
//
// The model resolves what every language would otherwise have to work out
// again: which schemas need a declared type and what it is called, which
// unions are discriminated, what is nullable as opposed to optional, and how
// `allOf` flattens. A generator walks the result and only decides syntax.
package sdkmodel

import "time"

// Model is an API as an SDK sees it.
type Model struct {
	Title       string
	Version     string
	Description string
	Servers     []Server
	Security    []*SecurityScheme
	// Timeout is the default request timeout, zero when the document sets none.
	Timeout time.Duration
	// Types are the declared types, sorted by name.
	Types []*Type
	// Operations are sorted by group, then name.
	Operations []*Operation
	// Warnings list the places where the document could not be modeled
	// exactly and what was used instead.
	Warnings []string
}

// Server is a base URL the API is served from.
type Server struct {
	URL         string
	Description string
}

// SecurityScheme is a way to authenticate, from components.securitySchemes.
type SecurityScheme struct {
	Name string
	// Type is "http", "apiKey", "oauth2", or "openIdConnect".
	Type string
	// Scheme is the HTTP auth scheme ("bearer", "basic") for Type "http".
	Scheme string
	// In and ParamName locate the credential for Type "apiKey".
	In          string
	ParamName   string
	Description string
}

// Kind is the shape of a Type.
type Kind string

// The kinds of Type. Object, Enum, and Union are declared: they have a name
// and a generator emits a definition for each. Maps and arrays are declared
// only to express recursion. The rest are written inline.
const (
	KindString  Kind = "string"
	KindInteger Kind = "integer"
	KindNumber  Kind = "number"
	KindBoolean Kind = "boolean"
	// KindAny is a value the document does not constrain.
	KindAny Kind = "any"
	// KindArray is a list of Elem.
	KindArray Kind = "array"
	// KindMap is an object with string keys and Elem values.
	KindMap    Kind = "map"
	KindObject Kind = "object"
	KindEnum   Kind = "enum"
	KindUnion  Kind = "union"
)

// Ref is one use of a type. Nullable belongs to the use, not the type: a field
// can hold null where another field of the same type cannot.
type Ref struct {
	Type     *Type
	Nullable bool
}

// Constraints describes OpenAPI validation rules for a primitive or collection.
// Pointers distinguish an absent upper bound from an explicit zero.
type Constraints struct {
	Minimum, Maximum, MultipleOf *float64
	ExclusiveMin, ExclusiveMax   bool
	MinLength, MinItems          uint64
	MaxLength, MaxItems          *uint64
	Pattern                      string
}

// Type is a type an SDK needs: declared (Name set) or structural.
type Type struct {
	Kind Kind
	// Name is the declared name, in PascalCase. Empty for structural types.
	Name string
	// Origin is where the type's schema sits in the document. It is the key
	// a name lock file is written under, so it stays the same for as long as
	// the schema stays where it is.
	Origin      string
	Title       string
	Description string
	Deprecated  bool
	// Format is the schema's `format` for a primitive: "date-time", "int64".
	Format      string
	Constraints Constraints

	// Elem is the element type of an array or the value type of a map.
	Elem Ref

	// Fields are an object's properties, in document order.
	Fields []*Field
	// Additional is the type of an object's properties beyond Fields, nil
	// when the schema says nothing or forbids them.
	Additional *Ref
	// Closed reports `additionalProperties: false`.
	Closed bool

	// Values are an enum's members, and Base their kind.
	Values []any
	Base   Kind

	// Variants are a union's alternatives.
	Variants []*Variant
	// OneOf distinguishes exclusive alternatives from anyOf and type arrays.
	OneOf bool
	// Discriminator is set when one property tells a union's variants apart.
	Discriminator *Discriminator

	// Input and Output report whether the type is reachable from a request
	// or from a response. A type can be both, or neither when no operation
	// uses it.
	Input  bool
	Output bool

	// alias forwards a placeholder made for a recursive reference to the type
	// it turned out to be. Build resolves every alias before it returns.
	alias *Ref
}

// Declared reports whether a generator emits a definition for the type.
func (t *Type) Declared() bool { return t.Name != "" }

// SharedScalar returns the public scalar type of a union whose alternatives
// have the same representation. UUID and ULID patterns need distinct
// validators, but callers should still pass a string for an ID.
func (t *Type) SharedScalar() *Type {
	if t == nil || t.Kind != KindUnion || t.Discriminator != nil || len(t.Variants) < 2 {
		return nil
	}
	first := t.Variants[0].Type
	if first.Nullable || first.Type == nil || first.Type.Declared() {
		return nil
	}
	switch first.Type.Kind {
	case KindString, KindInteger, KindNumber, KindBoolean:
	default:
		return nil
	}
	key := signature(first)
	for _, v := range t.Variants[1:] {
		if signature(v.Type) != key {
			return nil
		}
	}
	return first.Type
}

// Literal returns the single value of an enum that allows exactly one, which
// is how a schema spells a constant.
func (t *Type) Literal() (any, bool) {
	if t.Kind == KindEnum && len(t.Values) == 1 {
		return t.Values[0], true
	}
	return nil, false
}

// Field is a property of an object.
type Field struct {
	// Name is the property's name on the wire.
	Name string
	// SDKName overrides the name the SDK exposes it under (x-sdk-name).
	SDKName     string
	Type        Ref
	Required    bool
	Description string
	// Default is the schema's default value, nil when it has none.
	Default    any
	Deprecated bool
	ReadOnly   bool
	WriteOnly  bool
}

// Variant is one alternative of a union.
type Variant struct {
	Type Ref
	// Tags are the discriminator values that select this variant.
	Tags []string
	// TagPattern selects an open set of values such as "provider:tool".
	// Explicit mappings take priority over a matching pattern.
	TagPattern string
	// OpenAPI's implicit mapping uses the original component name, even
	// after a language renderer, name lock or allOf wrapper renames it.
	implicitTag string
}

// Discriminator names the property that selects a union's variant.
type Discriminator struct {
	Property string
	// Inferred reports that the document declares no discriminator and this
	// one was found: every variant requires Property with a distinct constant.
	Inferred bool
}

// Operation is one API call: a method on the SDK's client.
type Operation struct {
	// ID is the document's operationId, or one made from the method and path.
	ID     string
	Method string
	Path   string
	// Group is the path of client namespaces the method sits under:
	// ["agents", "responses"] for client.agents.responses.create.
	Group []string
	// Name is the method name as the document gives it, usually camelCase.
	Name        string
	Summary     string
	Description string
	Deprecated  bool
	Params      []*Param
	Body        *Body
	// Responses are sorted by status.
	Responses []*Response
	// Timeout overrides Model.Timeout, zero when the operation sets none.
	Timeout time.Duration
	// Security lists alternatives in preference order. All schemes in one
	// requirement must be satisfied together. An empty requirement permits
	// anonymous access. Public records an explicit security: [].
	Security []SecurityRequirement
	Public   bool
	// Overrides holds per-language settings (x-sdk-<language>), keyed by
	// language.
	Overrides map[string]Override
}

// SecurityRequirement maps each required scheme to its scopes.
type SecurityRequirement map[string][]string

// ForLanguage applies overrides without mutating the shared model. It returns
// nil for operations excluded from this language.
func (op *Operation) ForLanguage(language string) *Operation {
	override, ok := op.Overrides[language]
	if !ok {
		return op
	}
	if override.Ignore {
		return nil
	}
	out := *op
	if override.Name != "" {
		out.Name = override.Name
	}
	if len(override.Group) > 0 {
		out.Group = override.Group
	}
	return &out
}

// Override is what one language changes about an operation.
type Override struct {
	Name   string
	Group  []string
	Ignore bool
}

// Param is a path, query, header, or cookie parameter.
type Param struct {
	Name        string
	SDKName     string // Language-neutral override. Name stays on the wire.
	In          string
	Type        Ref
	Required    bool
	Style       string
	Explode     bool
	Description string
	// Default is the value the API uses when the parameter is not sent, nil
	// when the schema gives none.
	Default    any
	Deprecated bool
}

// Body is an operation's request body.
type Body struct {
	Required    bool
	Description string
	// Contents are the media types it may be sent as, JSON first.
	Contents []*Content
}

// Encoding is how a body is written to or read from the wire.
type Encoding string

// The encodings the SDK runtimes implement.
const (
	EncodingJSON      Encoding = "json"
	EncodingMultipart Encoding = "multipart"
	EncodingForm      Encoding = "form"
	EncodingBinary    Encoding = "binary"
	EncodingText      Encoding = "text"
	// EncodingEventStream is a server-sent event stream. Content.Type is the
	// type of each event's data.
	EncodingEventStream Encoding = "event-stream"
	// EncodingJSONLines is newline-delimited JSON. Content.Type is the type
	// of each line.
	EncodingJSONLines Encoding = "json-lines"
	EncodingOther     Encoding = "other"
)

// Content is a body in one media type.
type Content struct {
	MediaType string
	Encoding  Encoding
	Type      Ref
	// Sentinel is the event data that ends an event stream ("[DONE]"), empty
	// when the stream ends by closing.
	Sentinel string
	// Envelope means the schema describes the SSE frame, including its
	// data property, rather than only the JSON after "data:".
	Envelope bool
}

// Response is what an operation returns for a status.
type Response struct {
	// Status is a code ("200"), a range ("4XX"), or "default".
	Status      string
	Description string
	// Contents are the media types it may come back as, JSON first. Empty
	// for a response without a body.
	Contents []*Content
}

// Success reports whether the response is a 2xx.
func (r *Response) Success() bool {
	return len(r.Status) == 3 && r.Status[0] == '2'
}
