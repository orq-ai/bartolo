package sdkclient

import (
	"embed"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/php/*.php
var phpRuntime embed.FS

func (g *generator) php() map[string][]byte {
	files := map[string][]byte{
		"composer.json": PackageJSON(map[string]any{
			"name": g.Package, "version": g.Version, "type": "library",
			"description": "PHP client for " + g.Namespace,
			"require":     map[string]string{"php": ">=8.2", "ext-curl": "*", "ext-json": "*"},
			"autoload":    map[string]any{"classmap": []string{"src/"}},
		}),
		"src/schema.json": g.schema(),
	}
	prefix := PHPHeader + "declare(strict_types=1);\n\nnamespace " + g.Namespace + ";\n"
	for _, file := range []string{"Codec.php", "Wire.php", "Transport.php", "Streams.php"} {
		raw, err := phpRuntime.ReadFile("runtime/php/" + file)
		if err != nil {
			panic(err)
		}
		files["src/"+file] = []byte(prefix + strings.TrimPrefix(string(raw), "<?php\n"))
	}
	var models, client source
	models.WriteString(prefix)
	for _, t := range g.model.Types {
		g.phpModel(&models, t)
	}
	client.WriteString(prefix)
	for _, s := range g.services {
		g.phpService(&client, s)
	}
	files["src/Models.php"] = []byte(models.String())
	files["src/Client.php"] = []byte(client.String())
	return files
}

func (g *generator) phpRef(r sdkmodel.Ref, optional, doc bool) string {
	if scalar := r.Type.SharedScalar(); scalar != nil {
		r.Type = scalar
	}
	typ := g.types[r.Type]
	if typ == "" {
		typ = g.phpType(r.Type, doc)
	}
	if typ == "mixed" {
		return typ
	}
	if r.Nullable {
		typ += "|null"
	}
	if optional {
		typ += "|Missing"
	}
	return typ
}

func (g *generator) phpType(t *sdkmodel.Type, doc bool) string {
	if t == nil {
		return "mixed"
	}
	switch t.Kind {
	case sdkmodel.KindInteger:
		return "int"
	case sdkmodel.KindNumber:
		return "float"
	case sdkmodel.KindString:
		return "string"
	case sdkmodel.KindBoolean:
		return "bool"
	case sdkmodel.KindArray, sdkmodel.KindMap:
		if !doc {
			return "array"
		}
		if t.Kind == sdkmodel.KindArray {
			return "list<" + g.phpRef(t.Elem, false, true) + ">"
		}
		return "array<string, " + g.phpRef(t.Elem, false, true) + ">"
	default:
		return "mixed"
	}
}

func (g *generator) phpModel(b *source, t *sdkmodel.Type) {
	if t.SharedScalar() != nil {
		return
	}
	name := g.types[t]
	switch t.Kind {
	case sdkmodel.KindObject:
		b.line("\nfinal readonly class %s extends Model\n{", name)
		b.line("    public function __construct(")
		for _, field := range orderedFields(t) {
			optional := !mandatory(field)
			typ := g.phpRef(field.Type, optional, false)
			if doc := g.phpRef(field.Type, optional, true); doc != typ {
				b.line("        /** @var %s */", doc)
			}
			def := ""
			if optional {
				def = " = Missing::Value"
			}
			b.line("        public %s $%s%s,", typ, g.fields[field], def)
		}
		if !t.Closed {
			doc := "mixed"
			if t.Additional != nil {
				doc = g.phpRef(*t.Additional, false, true)
			}
			b.line("        /** @var array<string, %s> */\n        public array $additionalProperties = [],", doc)
		}
		b.line("    ) {}\n}")
	case sdkmodel.KindUnion:
		b.line("\nfinal readonly class %s extends Choice\n{", name)
		for i, member := range g.variantNames(t) {
			typ := g.phpRef(t.Variants[i].Type, false, false)
			b.line("    public static function from%s(%s $value): self { return self::select(%d, $value); }", member, typ, i)
			b.line("    public function is%s(): bool { return $this->index === %d; }", member, i)
			b.line("    public function as%s(): %s { return $this->variant(%d); }", member, typ, i)
		}
		b.line("}")
	default:
		typ := g.phpType(t, false)
		b.line("\nfinal readonly class %s extends WireValue\n{", name)
		if t.Kind == sdkmodel.KindEnum {
			typ = g.phpType(&sdkmodel.Type{Kind: t.Base}, false)
		} else if doc := g.phpType(t, true); doc != typ {
			b.line("    /** @param %s $value */", doc)
		}
		b.line("    public function __construct(public %s $value) {}", typ)
		if t.Kind == sdkmodel.KindEnum {
			taken := reserve("jsonserialize")
			for i, v := range t.Values {
				member := taken.claimSymbol(nameOf(fmt.Sprint(v), PHP), PHP)
				b.line("    public static function %s(): self { return new self(Codec::definition(%s)['enum'][%d]); }", member, rubyString(name), i)
			}
		}
		b.line("}")
	}
}

func (g *generator) phpService(b *source, s *service) {
	b.line("\nfinal readonly class %s\n{", s.class)
	for _, child := range s.children {
		b.line("    public %s $%s;", child.class, child.name)
	}
	if s.path == "" {
		b.line(`    private Transport $transport;

    /** @param array<string, string|\Closure> $credentials
     *  @param array<string, string> $headers */
    public function __construct(
        ?string $serverUrl = null,
        #[\SensitiveParameter] string|\Closure|null $apiKey = null,
        #[\SensitiveParameter] array $credentials = [],
        array $headers = [],
        ?int $timeoutMs = null,
        ?int $retries = null,
    ) {
        $this->transport = new Transport($serverUrl, $apiKey, $credentials, $headers, $timeoutMs, $retries);`)
	} else {
		b.line("    public function __construct(private Transport $transport)\n    {")
	}
	for _, child := range s.children {
		b.line("        $this->%s = new %s($this->transport);", child.name, child.class)
	}
	b.line("    }")
	for _, m := range s.methods {
		var params, pairs, annotations []string
		for _, arg := range m.inputs() {
			typ := g.phpRef(arg.ref, !arg.required, false)
			if doc := g.phpRef(arg.ref, !arg.required, true); doc != typ {
				annotations = append(annotations, "@param "+doc+" $"+arg.name)
			}
			param := typ + " $" + arg.name
			if !arg.required {
				param += " = Missing::Value"
			}
			params = append(params, param)
			pairs = append(pairs, rubyString(arg.name)+" => $"+arg.name)
		}
		params = append(params, "?RequestOptions $options = null")
		result := m.result()
		emit := func(name, call string) {
			typ, doc := g.phpRef(result, false, false), g.phpRef(result, false, true)
			if result.Type == nil {
				typ, doc = "void", "void"
			}
			if m.stream() || call == "pages" {
				if m.event() {
					doc = "ServerEvent<" + doc + ">"
				}
				typ, doc = `\Generator`, `\Generator<int, `+doc+">"
			}
			b.line("")
			if doc != typ || len(annotations) != 0 {
				b.line("    /**")
				for _, line := range annotations {
					b.line("     * %s", line)
				}
				b.line("     * @return %s\n     */", doc)
			}
			prefix := "return "
			if typ == "void" {
				prefix = ""
			}
			b.line("    public function %s(%s): %s\n    {", name, strings.Join(params, ", "), typ)
			b.line("        %s$this->transport->%s(%s, [%s], $options);", prefix, call, rubyString(s.key(m)), strings.Join(pairs, ", "))
			b.line("    }")
		}
		if m.stream() {
			emit(m.name, "stream")
		} else {
			emit(m.name, "call")
		}
		if m.pages != "" {
			emit(m.pages, "pages")
		}
	}
	b.line("}")
}
