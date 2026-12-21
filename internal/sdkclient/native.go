package sdkclient

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"golang.org/x/mod/semver"
)

var (
	httpStatus   = regexp.MustCompile(`^(default|[1-5]([0-9]{2}|XX))$`)
	packageName  = regexp.MustCompile(`^[a-z][a-z0-9]*([-_][a-z0-9]+)*$`)
	publicName   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	gemVersion   = regexp.MustCompile(`^[0-9]+(\.[a-zA-Z0-9]+)*(-[a-zA-Z0-9]+(\.[a-zA-Z0-9]+)*)?$`)
	rustKeywords = reserve(`as async await break const continue crate dyn else enum extern false fn for if impl in let loop
		match mod move mut pub ref return self static struct super trait true type unsafe use where while abstract
		become box do final macro override priv typeof unsized virtual yield try gen union`)
	rubyKeywords = reserve(`alias and begin break case class def defined do else elsif end ensure false for if in module
		next nil not or redo rescue retry return self super then true undef unless until when while yield
		allocate initialize send public_send method methods object_id hash inspect freeze to_s to_h to_json
		respond_to_missing respond_to singleton_class raise loop require require_relative proc lambda tap extend
		instance_variable_get instance_variable_set dup clone equal display format puts print eval binding
		instance_eval define_singleton_method __send__`)
)

func nativeReserved(lang string) scope {
	if lang == Rust {
		return reserve(`Self Option Some None Result Ok Err String Vec Box Value Map BTreeMap HashMap
			Serialize Deserialize Serializer Deserializer Default Clone Debug PartialEq From Into TryFrom
			Transport ClientBuilder Request StreamRequest DownloadRequest Nullable Presence Error ApiError
			ApiErrorBody ServerEvent ResponseStream StreamMode BinaryMode Bytes HeaderMap Duration Stream Iterator JsonValue Unknown`)
	}
	return reserve(`Class File IO Kernel Module Object Array String Integer Symbol Float Hash Set Date Time Data Timeout Numeric StringIO
		Exception StandardError ArgumentError TypeError Net URI JSON OpenSSL Gem Encoding Regexp Math Struct
		Enumerable Enumerator Proc Range Comparable Models Model Service Runtime APIError ValidationError
		Codec Streams ServerEvent TransportError Error SCHEMA UNSET`)
}

func (o Options) checkNative() error {
	if o.Distribution != "" {
		return fmt.Errorf("distribution is only supported for Python")
	}
	if !packageName.MatchString(o.Package) {
		return fmt.Errorf("invalid %s package %q", o.Language, o.Package)
	}
	reserved := nativeReserved(o.Language)
	if o.Language == Rust {
		if len(o.Package) > 64 || rustKeywords[o.Package] || reserve("test build deps examples incremental")[o.Package] {
			return fmt.Errorf("invalid Rust crate %q", o.Package)
		}
		if !packageVersion.MatchString(o.Version) || !semver.IsValid("v"+o.Version) {
			return fmt.Errorf("invalid Rust crate version %q", o.Version)
		}
	} else {
		if !gemVersion.MatchString(o.Version) {
			return fmt.Errorf("invalid Ruby gem version %q", o.Version)
		}
		if !publicName.MatchString(o.ModuleName) || reserved[o.ModuleName] {
			return fmt.Errorf("invalid Ruby module %q", o.ModuleName)
		}
	}
	if !publicName.MatchString(o.ClientName) || reserved[o.ClientName] {
		return fmt.Errorf("invalid client_name %q", o.ClientName)
	}
	reserved[o.ClientName] = true
	for _, origin := range slices.Sorted(maps.Keys(o.TypeNames)) {
		name := o.TypeNames[origin]
		if !publicName.MatchString(name) || reserved[name] {
			return fmt.Errorf("invalid or duplicate type_names entry %q for %s", name, origin)
		}
		reserved[name] = true
	}
	return nil
}

// Only OpenAPI status codes can become Rust result variants. Keep the
// operation path relative to the configured authority in both transports.
func checkNativeOperation(op *sdkmodel.Operation) error {
	if !strings.HasPrefix(op.Path, "/") {
		return fmt.Errorf("%s: expected an absolute operation path", op.ID)
	}
	for _, r := range op.Responses {
		if !httpStatus.MatchString(r.Status) {
			return fmt.Errorf("%s: invalid response status %q", op.ID, r.Status)
		}
	}
	return nil
}

// RubyModule is the default top-level constant for a gem, e.g. shelf-sdk -> ShelfSDK.
func RubyModule(pkg string) string {
	name := nativeType(pkg)
	if strings.HasSuffix(name, "Sdk") {
		return strings.TrimSuffix(name, "Sdk") + "SDK"
	}
	return name
}

func nativeType(raw string) string {
	return strings.TrimSuffix(upper(nameOf(raw, TypeScript)), "_")
}

func snakeName(words []string, lang string) string {
	name := strings.Join(words, "_")
	if lang == Rust {
		if rustKeywords[name] || name == "builder" || name == "new" || name == "additional_properties" {
			return name + "_"
		}
	} else if rubyKeywords[name] || name == "runtime" || name == "additional_properties" {
		return name + "_"
	}
	return name
}

// The generated schema is data, never executable code. Wire strings are kept
// here so even unusual OpenAPI names can be sent without quoting ambiguities.
const SchemaHeader = `{"generated":"bartolo sdk"`

type packageSchema struct {
	Generated  string                `json:"generated"`
	Server     string                `json:"server"`
	UserAgent  string                `json:"userAgent"`
	TimeoutMS  int64                 `json:"timeout"`
	Retries    int                   `json:"retries"`
	Types      map[string]any        `json:"types"`
	Operations map[string]nativeCall `json:"operations"`
}

type nativeCall struct {
	operation
	Errors map[string]*content `json:"errors,omitempty"`
	Page   *pageKeys           `json:"page,omitempty"`
	Stream bool                `json:"stream,omitempty"`
}

type pageKeys struct {
	Cursor string `json:"cursor"`
	Before string `json:"before,omitempty"`
	Next   string `json:"next,omitempty"`
	More   string `json:"more,omitempty"`
	Items  string `json:"items,omitempty"`
	ID     string `json:"id,omitempty"`
}

func (m *method) pageKeys() *pageKeys {
	p := m.page
	if p == nil {
		return nil
	}
	k := &pageKeys{Cursor: m.paramName(p.Cursor)}
	if p.Before != nil {
		k.Before = m.paramName(p.Before)
	}
	if p.Next != nil {
		k.Next = p.Next.Name
	}
	if p.More != nil {
		k.More = p.More.Name
	}
	if p.Items != nil {
		k.Items, k.ID = p.Items.Name, p.ID.Name
	}
	return k
}

// A method can have a separate streaming sibling for the same operationId.
func (s *service) key(m *method) string {
	return s.class + "." + m.name
}

// Some endpoints select SSE through a boolean in the JSON body as well
// as the Accept header. Do not invent a field when the schema lacks one.
func (m *method) streamFlag() bool {
	response := first(m.results)
	if response == nil || response.Encoding != sdkmodel.EncodingEventStream ||
		m.body == nil || m.body.Encoding != sdkmodel.EncodingJSON || m.body.Type.Type == nil {
		return false
	}
	for _, f := range m.body.Type.Type.Fields {
		if f.Name == "stream" && !f.ReadOnly && f.Type.Type.Kind == sdkmodel.KindBoolean {
			return true
		}
	}
	return false
}

func (g *generator) schema() []byte {
	schema := packageSchema{
		Generated: "bartolo sdk", Server: g.server(), UserAgent: g.UserAgent,
		TimeoutMS: g.TimeoutMS, Retries: g.Retries,
		Types: map[string]any{}, Operations: map[string]nativeCall{},
	}
	for _, t := range g.model.Types {
		schema.Types[g.types[t]] = g.typeCodec(t)
	}
	for _, svc := range g.services {
		for _, m := range svc.methods {
			call := nativeCall{
				operation: g.wire(m), Page: m.pageKeys(), Stream: m.streamFlag(),
				Errors: map[string]*content{},
			}
			for _, r := range m.op.Responses {
				if !r.Success() && len(r.Contents) > 0 {
					call.Errors[r.Status] = g.content(r.Contents[0])
				}
			}
			schema.Operations[svc.key(m)] = call
		}
	}
	return []byte(literal(schema) + "\n")
}
