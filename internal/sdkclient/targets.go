package sdkclient

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"golang.org/x/mod/semver"
)

// UsesNamespace reports whether distribution and source names are independent.
func UsesNamespace(lang string) bool {
	switch lang {
	case PHP, Java, Kotlin, CSharp, Unity, Swift, Elixir:
		return true
	}
	return false
}

// UsesSchema selects the clients that ship the resolved wire contract.
func UsesSchema(lang string) bool {
	return UsesNamespace(lang) || lang == Rust || lang == Ruby || lang == Dart
}
func dotnet(lang string) bool { return lang == CSharp || lang == Unity }

var (
	snakePackage    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	dartKeywords    = reserve(`abstract as assert async await base break case catch class const continue covariant default deferred do dynamic else enum export extends extension external factory false final finally for Function hide if implements import in interface is late library mixin new null of on operator part required rethrow return sealed show static super switch sync this throw true try typedef var void when while with yield int double bool num hashCode runtimeType noSuchMethod toString toJson fromJson additionalProperties`)
	elixirKeywords  = reserve(`after alias and case catch cond def defmodule do else end false fn for if import in nil not or quote raise receive require rescue super true try unless unquote use when with xor new struct additional_properties`)
	composerPackage = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*/[a-z0-9]+([._-][a-z0-9]+)*$`)
	unityPackage    = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*){2,}$`)
	artifact        = regexp.MustCompile(`^[a-zA-Z0-9]+([._-][a-zA-Z0-9]+)*$`)
	// Keep service and field spelling consistent across the two JVM emitters.
	jvmKeywords = reserve(`abstract as assert boolean break byte case catch char class companion const constructor
        continue default do double else enum extends false final finally
        float for fun goto if implements import in instanceof int interface is long native new
        null object package private protected public record return sealed
        short static strictfp super switch synchronized this throw throws transient true try typealias typeof val var
        void volatile when while yield equals hashCode wait notify notifyAll clone finalize getClass copy serialVersionUID`)
	phpKeywords = reserve(`__halt_compiler abstract and array as bool break callable case catch class clone const continue declare default
        die do echo else elseif empty enddeclare endfor endforeach endif endswitch endwhile enum eval exit extends false final finally
        float fn for foreach function global goto if implements include instanceof insteadof int interface isset list match mixed
        namespace never new null object or parent print private protected public readonly require return self static string switch
        this throw trait true try unset use var void while xor yield iterable resource numeric`)
	swiftKeywords = reserve(`associatedtype borrowing break case catch class consuming continue convenience copy default defer deinit
        do dynamic else enum extension fallthrough false fileprivate for func guard if import in indirect init inout internal is let
        macro nil nonisolated open operator package private protocol public repeat rethrows return self some static struct subscript
        super switch throw throws true try typealias var where while as any actor async await isolated mutating sending typeOf
        hashValue rawValue codingKeys encode decode description debugDescription`)
	csKeywords = reserve(`abstract as base bool break byte case catch char checked class const continue decimal default delegate do
        double else enum event explicit extern false finally fixed float for foreach goto if implicit in int interface internal is
        lock long namespace new null object operator out override params private protected public readonly ref return sbyte sealed
        short sizeof stackalloc static string struct switch this throw true try typeof uint ulong unchecked unsafe ushort using
        virtual void volatile while async await getType equals getHashCode memberwiseClone finalize`)
)

func csMember(v string) string {
	switch v {
	case "getType_", "equals_", "getHashCode_", "memberwiseClone_", "finalize_", "toString_":
		return upper(v)
	}
	return upper(strings.TrimSuffix(v, "_"))
}

func memberReserved(lang, v string) bool {
	switch lang {
	case Dart:
		return dartKeywords[v]
	case PHP:
		return v == "this" || v == "GLOBALS" || v == "jsonSerialize" || v == "additionalProperties"
	case Java, Kotlin:
		return jvmKeywords[v]
	case Swift:
		return swiftKeywords[v]
	default:
		return csKeywords[v]
	}
}

func packageReserved(lang string) scope {
	s := reserve(`Runtime Transport Service Codec RequestOptions ClientOptions ValidationError ApiError APIError SDKError
        ApiException ValidationException RequestException TransportException ServerEvent HttpTransport Models Model Missing
        Wire Streams WireValue WireConverter Converter AdditionalProperties Presence Operation BartoloSchema Body Request Response Optional Error Schema JSONValue JsonValue SDKRuntime`)
	switch lang {
	case Dart:
		maps.Copy(s, reserve(`Object Map List Iterable Set Future FutureOr Stream StreamIterator Completer Timer StackTrace TimeoutException RegExp DateTime String StringBuffer StringSink Uri Exception ArgumentError StateError FormatException UnsupportedError Encoding LineSplitter Base64Codec Utf8Codec Uint8List Duration Never Null Type BigInt Record Match Pattern Iterator StringConversionSink Comparable MapEntry Credential Function AsyncError Zone`))
	case Elixir:
		maps.Copy(s, reserve(`Map List String Exception Kernel Schema Runtime Module Keyword Enum Error ServerEvent UnknownVariant ValidationError Transport TransportError APIError MixProject`))
	case Java, Kotlin:
		maps.Copy(s, reserve(`Object String Character Void Long Integer Short Number Int Boolean Double Float Byte ByteArray Unit Any Array
            List Map Set Class System AutoCloseable Predicate IOException Dispatchers JsonNode TypeReference JsonProperty JsonValue JsonCreator JsonInclude
            ObjectMapper Jackson Kotlin Pair TypeReference JsonProcessingException HttpClient CompletableFuture Consumer
            Throwable Exception IllegalArgumentException RuntimeException JsonNode ApiException Codec RequestOptions LinkedHashSet HashMap LinkedHashMap Arrays JsonIgnore Properties Iterator Stream`))
	case CSharp, Unity:
		maps.Copy(s, reserve(`String Object System Task CancellationToken HttpClient HttpMessageHandler JsonProperty JsonConverter
            JsonIgnore JsonSerializer JsonConstructor JsonExtensionData JsonConvert JsonToken JsonReader JsonWriter NullValueHandling Newtonsoft
            Byte Array List Dictionary Action Func JToken JObject JArray JValue IDisposable IEnumerable IReadOnlyList Exception
            IDictionary IAsyncEnumerable HttpRequestMessage HttpResponseMessage HttpMethod JsonSerializerSettings HttpContent JTokenType Nullable Type ValueType JsonException Uri Stream StreamReader ArgumentException Encoding TimeSpan JsonSerializationException`))
	case PHP:
		for word := range phpKeywords {
			s[upper(word)] = true
		}
		maps.Copy(s, reserve(`Choice ResponseState JsonSerializable Generator Throwable RuntimeException InvalidArgumentException Stringable ArrayObject
          ArgumentCountError stdClass Traversable JsonException LogicException Exception DateTime Closure SensitiveParameter`))
	case Swift:
		maps.Copy(s, reserve(`Pages Exchange HTTPPart SessionDelegate StreamFrames WireValue String Any AnyObject Self Bool Int Int32 Int64 Double Float Data URL Date UUID JSONSerialization
            Foundation Decoder Encoder Decodable Encodable Codable CodingKeys CodingKey DecodingError EncodingError Result
            Sendable Set Array Dictionary Task URLSession URLRequest HTTPURLResponse URLResponse JSONEncoder JSONDecoder
            URLSessionConfiguration AsyncThrowingStream AsyncSequence AsyncIteratorProtocol UInt64 CharacterSet DateFormatter URLComponents URLRequest JSONDecoder PropertyListDecoder Never RawRepresentable KeyPath Hashable Equatable StringProtocol NSNull NSNumber`))
	}
	return s
}

// DefaultNamespace derives a legal import path independently of the manifest.
func DefaultNamespace(lang, pkg string) string {
	switch lang {
	case PHP:
		_, pkg, _ = strings.Cut(pkg, "/")
	case Java, Kotlin:
		words := Words(pkg)
		for i, word := range words {
			if word[0] >= '0' && word[0] <= '9' {
				word = "n" + word
			}
			if jvmKeywords[word] || i == 0 && (word == "java" || word == "kotlin" && lang == Kotlin) {
				word += "_"
			}
			words[i] = word
		}
		return strings.Join(words, ".")
	case Unity:
		_, pkg, _ = strings.Cut(pkg, ".")
	}
	return nativeType(pkg)
}

func (o Options) checkNamespace() error {
	if o.Distribution != "" {
		return fmt.Errorf("distribution is only supported for Python")
	}
	if !packageVersion.MatchString(o.Version) || !semver.IsValid("v"+o.Version) {
		return fmt.Errorf("invalid %s SDK version %q", o.Language, o.Version)
	}
	pattern, separator := artifact, "."
	switch o.Language {
	case Dart, Elixir:
		pattern = snakePackage
	case PHP:
		pattern, separator = composerPackage, `\`
	case Unity:
		pattern = unityPackage
	case Swift:
		separator = ""
	}
	if !pattern.MatchString(o.Package) || len(o.Package) > 128 {
		return fmt.Errorf("invalid %s package %q", o.Language, o.Package)
	}
	if o.Language == Dart && (dartKeywords[o.Package] || o.Package == "http") {
		return fmt.Errorf("invalid Dart package %q", o.Package)
	}
	if o.Language == Elixir && (len(o.Package) > 100 || elixirKeywords[o.Package] || reserve("elixir mix req jason hex logger finch mint")[o.Package]) {
		return fmt.Errorf("invalid Elixir package %q", o.Package)
	}
	parts := []string{o.Namespace}
	if separator != "" {
		parts = strings.Split(o.Namespace, separator)
	}
	if o.Language == Dart {
		parts = nil
	}
	for i, part := range parts {
		invalid := !identifier.MatchString(part)
		switch o.Language {
		case Elixir:
			invalid = invalid || !publicName.MatchString(part) || i == 0 && reserve("Elixir Kernel String Map Mix Req Jason Enum System Module")[part]
		case Java, Kotlin:
			invalid = invalid || jvmKeywords[part] || i == 0 && (part == "java" || part == "kotlin" && o.Language == Kotlin)
		case PHP:
			invalid = invalid || phpKeywords[strings.ToLower(part)]
		case Swift:
			invalid = invalid || swiftKeywords[part] || part == "Swift" || part == "Foundation" || part == "FoundationNetworking"
		case CSharp, Unity:
			invalid = invalid || csKeywords[part] || part == "System" || part == "Newtonsoft"
		}
		if invalid {
			return fmt.Errorf("invalid %s namespace %q", o.Language, o.Namespace)
		}
	}
	if o.Retries > 2147483647 {
		return fmt.Errorf("retries out of range")
	}
	reserved := packageReserved(o.Language)
	check := func(name string) bool {
		if !publicName.MatchString(name) || reserved[name] || o.Language == PHP && phpKeywords[strings.ToLower(name)] {
			return false
		}
		if o.Language == PHP || o.Language == Elixir {
			for other := range reserved {
				if strings.EqualFold(name, other) {
					return false
				}
			}
		}
		reserved[name] = true
		return true
	}
	if !check(o.ClientName) {
		return fmt.Errorf("invalid client_name %q", o.ClientName)
	}
	for _, origin := range slices.Sorted(maps.Keys(o.TypeNames)) {
		if !check(o.TypeNames[origin]) {
			return fmt.Errorf("invalid or duplicate type_names entry %q for %s", o.TypeNames[origin], origin)
		}
	}
	return nil
}

// A language may require all mandatory arguments before the optional ones.
// Keep schema order within each group, and retain the original wire keys.
type input struct {
	name     string
	ref      sdkmodel.Ref
	required bool
}

func (m *method) inputs() []input {
	args := make([]input, 0, len(m.params)+1)
	for _, p := range m.params {
		args = append(args, input{p.name, p.p.Type, p.p.Required})
	}
	if m.body != nil {
		args = append(args, input{m.bodyName, m.body.Type, m.op.Body.Required})
	}
	slices.SortStableFunc(args, func(a, b input) int { return cmp.Compare(boolRank(a.required), boolRank(b.required)) })
	return args
}
func boolRank(required bool) int {
	if required {
		return 0
	}
	return 1
}

// A single type is safe only when every non-empty success has that shape.
// Heterogeneous statuses keep their own validation rules on the wire.
func (m *method) result() sdkmodel.Ref {
	firstContent := first(m.results)
	if firstContent == nil {
		return sdkmodel.Ref{}
	}
	r := firstContent.Type
	for _, c := range m.results {
		if c == nil || c.Type.Nullable {
			r.Nullable = true
			if c == nil {
				continue
			}
		}
		if r.Type != c.Type.Type && !reflect.DeepEqual(r.Type, c.Type.Type) {
			return sdkmodel.Ref{Type: &sdkmodel.Type{Kind: sdkmodel.KindAny}, Nullable: true}
		}
	}
	return r
}

func (m *method) stream() bool { return streaming(first(m.results)) }

func orderedFields(t *sdkmodel.Type) []*sdkmodel.Field {
	fields := slices.Clone(t.Fields)
	slices.SortStableFunc(fields, func(a, b *sdkmodel.Field) int { return cmp.Compare(boolRank(mandatory(a)), boolRank(mandatory(b))) })
	return fields
}
func mandatory(f *sdkmodel.Field) bool { return f.Required && !f.ReadOnly && !f.WriteOnly }

// variantNames supplies distinct, stable factory names even when two
// alternatives erase to the same runtime type (for instance List<T>).
func (g *generator) variantNames(t *sdkmodel.Type) []string {
	used := reserve("Unknown Raw Value unknown raw value")
	names := make([]string, len(t.Variants))
	for i, v := range t.Variants {
		base := g.types[v.Type.Type]
		if base == "" {
			base = nativeType(string(v.Type.Type.Kind))
		}
		names[i] = used.claimSymbol(base, g.Language)
	}
	return names
}

func (m *method) event() bool {
	c := first(m.results)
	return c != nil && c.Encoding == sdkmodel.EncodingEventStream && !c.Envelope
}
