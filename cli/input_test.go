package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/orq-ai/bartolo/cli"
)

func deepAssign(target, source string) string {
	var targetMap map[string]interface{}
	if err := json.Unmarshal([]byte(target), &targetMap); err != nil {
		panic(err)
	}

	var sourceMap map[string]interface{}
	if err := json.Unmarshal([]byte(source), &sourceMap); err != nil {
		panic(err)
	}

	cli.DeepAssign(targetMap, sourceMap)

	marshalled, err := json.MarshalIndent(targetMap, "", "  ")
	if err != nil {
		panic(err)
	}

	return string(marshalled)
}

func TestDeepAssignMerge(t *testing.T) {
	target := `{
		"foo": {
			"bar": {
				"baz": 1
			}
		}
	}`

	source := `{
		"foo": {
			"bar": {
				"blarg": true
			}
		}
	}`

	expected := `{
		"foo": {
			"bar": {
				"baz": 1,
				"blarg": true
			}
		}
	}`

	result := deepAssign(target, source)

	assert.JSONEq(t, expected, result)
}

func TestDeepAssignOverwrite(t *testing.T) {
	target := `{
		"foo": {
			"bar": {
				"baz": 1
			}
		}
	}`

	source := `{
		"foo": [1, 2, 3]
	}`

	expected := `{
		"foo": [1, 2, 3]
	}`

	result := deepAssign(target, source)

	assert.JSONEq(t, expected, result)
}

func TestPrintBodyExample(t *testing.T) {
	var buf bytes.Buffer
	orig := cli.Stdout
	cli.Stdout = &buf
	t.Cleanup(func() { cli.Stdout = orig })

	params := viper.New()
	params.Set("example", true)

	if !cli.PrintBodyExample(params, `{"hello": "world"}`) {
		t.Fatal("expected PrintBodyExample to print")
	}
	assert.Equal(t, "{\"hello\": \"world\"}\n", buf.String())
}

func TestPrintBodyExampleSkipsWhenUnsetOrEmpty(t *testing.T) {
	var buf bytes.Buffer
	orig := cli.Stdout
	cli.Stdout = &buf
	t.Cleanup(func() { cli.Stdout = orig })

	assert.False(t, cli.PrintBodyExample(viper.New(), `{"hello": "world"}`))

	params := viper.New()
	params.Set("example", true)
	assert.False(t, cli.PrintBodyExample(params, ""))
	assert.False(t, cli.PrintBodyExample(nil, `{"hello": "world"}`))

	assert.Empty(t, buf.String())
}

func TestPrintBodyExampleTakesPrecedenceOverFromFile(t *testing.T) {
	var buf bytes.Buffer
	orig := cli.Stdout
	cli.Stdout = &buf
	t.Cleanup(func() { cli.Stdout = orig })

	params := viper.New()
	params.Set("example", true)
	params.Set("from-file", "does-not-matter.json")

	assert.True(t, cli.PrintBodyExample(params, `{"hello": "world"}`))
	assert.Equal(t, "{\"hello\": \"world\"}\n", buf.String())
}

func TestGetBodyMergesFileAndShorthand(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "body.json")
	if err := os.WriteFile(filename, []byte(`{"hello":"world"}`), 0600); err != nil {
		t.Fatalf("write body file: %v", err)
	}

	params := viper.New()
	params.Set("from-file", filename)

	body, err := cli.GetBody("application/json", []string{"count:", "2"}, params)
	if err != nil {
		t.Fatalf("GetBody with file: %v", err)
	}

	assert.JSONEq(t, `{"hello":"world","count":2}`, body)
}

func TestGetBodyRejectsExplicitStdinWithoutPipe(t *testing.T) {
	params := viper.New()
	params.Set("stdin", true)

	if _, err := cli.GetBody("application/json", nil, params); err == nil {
		t.Fatal("expected stdin error")
	}
}

// withStdin points os.Stdin at f for the duration of the test.
func withStdin(t *testing.T, f *os.File) {
	t.Helper()

	previous := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = previous })
}

// idleStdinPipe installs an open pipe on stdin that nobody ever writes to,
// which is what CI runners and process spawners hand a child by default.
func idleStdinPipe(t *testing.T) {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("open pipe: %v", err)
	}
	t.Cleanup(func() {
		writer.Close()
		reader.Close()
	})

	withStdin(t, reader)
}

// bodyFlagCommand builds a command carrying the shared and generated body
// flags, bound to a viper instance the same way the generated CLI binds them.
func bodyFlagCommand(t *testing.T, fields []cli.BodyField, sets map[string]string) (*cobra.Command, *viper.Viper) {
	t.Helper()

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFlags(cmd)
	cli.AddBodyFieldFlags(cmd, fields)

	for name, value := range sets {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set --%s=%s: %v", name, value, err)
		}
	}

	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	return cmd, params
}

// resolveBody runs GetBodyWithFlags under a deadline so a regression that
// reintroduces the blocking stdin read fails instead of hanging the suite.
func resolveBody(t *testing.T, cmd *cobra.Command, args []string, params *viper.Viper, fields []cli.BodyField) (string, error) {
	t.Helper()

	type outcome struct {
		body string
		err  error
	}

	done := make(chan outcome, 1)
	go func() {
		body, err := cli.GetBodyWithFlags(cmd, "application/json", args, params, fields)
		done <- outcome{body: body, err: err}
	}()

	select {
	case result := <-done:
		return result.body, result.err
	case <-time.After(10 * time.Second):
		t.Fatal("GetBodyWithFlags blocked on stdin")
		return "", nil
	}
}

func TestGetBodyIgnoresIdleStdinPipeWhenFlagsSupplyBody(t *testing.T) {
	idleStdinPipe(t)

	fields := []cli.BodyField{{Name: "key", FlagName: "key", Type: "string"}}
	cmd, params := bodyFlagCommand(t, fields, map[string]string{"key": "k"})

	body, err := resolveBody(t, cmd, nil, params, fields)
	if err != nil {
		t.Fatalf("GetBodyWithFlags: %v", err)
	}

	assert.JSONEq(t, `{"key":"k"}`, body)
}

func TestGetBodyIgnoresIdleStdinPipeWhenShorthandSuppliesBody(t *testing.T) {
	idleStdinPipe(t)

	body, err := resolveBody(t, nil, []string{"key:", "k"}, viper.New(), nil)
	if err != nil {
		t.Fatalf("GetBodyWithFlags: %v", err)
	}

	assert.JSONEq(t, `{"key":"k"}`, body)
}

func TestGetBodyIgnoresIdleStdinPipeWhenFileSuppliesBody(t *testing.T) {
	idleStdinPipe(t)

	filename := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(filename, []byte(`{"hello":"world"}`), 0600); err != nil {
		t.Fatalf("write body file: %v", err)
	}

	params := viper.New()
	params.Set("from-file", filename)

	body, err := resolveBody(t, nil, nil, params, nil)
	if err != nil {
		t.Fatalf("GetBodyWithFlags: %v", err)
	}

	assert.JSONEq(t, `{"hello":"world"}`, body)
}

// A pipe that actually carries data is still read even when flags also supply
// fields, so `cat body.json | cli create --key k` keeps working.
func TestGetBodyReadsPipedBodyUnderneathFlags(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("open pipe: %v", err)
	}
	t.Cleanup(func() { reader.Close() })

	if _, err := writer.WriteString(`{"hello":"world","key":"from-stdin"}`); err != nil {
		t.Fatalf("write pipe: %v", err)
	}
	writer.Close()

	withStdin(t, reader)

	fields := []cli.BodyField{{Name: "key", FlagName: "key", Type: "string"}}
	cmd, params := bodyFlagCommand(t, fields, map[string]string{"key": "from-flag"})

	body, err := resolveBody(t, cmd, nil, params, fields)
	if err != nil {
		t.Fatalf("GetBodyWithFlags: %v", err)
	}

	assert.JSONEq(t, `{"hello":"world","key":"from-flag"}`, body)
}

// A redirect from a regular file never blocks, so it is read regardless of what
// else supplied the body -- `cli command <input.json field: value` is a
// documented combination.
func TestGetBodyReadsRedirectedFileUnderneathShorthand(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(filename, []byte(`{"hello":"world"}`), 0600); err != nil {
		t.Fatalf("write body file: %v", err)
	}

	file, err := os.Open(filename)
	if err != nil {
		t.Fatalf("open body file: %v", err)
	}
	t.Cleanup(func() { file.Close() })

	withStdin(t, file)

	body, err := resolveBody(t, nil, []string{"count:", "2"}, viper.New(), nil)
	if err != nil {
		t.Fatalf("GetBodyWithFlags: %v", err)
	}

	assert.JSONEq(t, `{"hello":"world","count":2}`, body)
}

// Without any other source stdin is the only thing that can supply the body, so
// it is still read to completion.
func TestGetBodyReadsPipedBodyWhenNothingElseSuppliesIt(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("open pipe: %v", err)
	}
	t.Cleanup(func() { reader.Close() })

	go func() {
		writer.WriteString(`{"hello":"world"}`)
		writer.Close()
	}()

	withStdin(t, reader)

	body, err := resolveBody(t, nil, nil, viper.New(), nil)
	if err != nil {
		t.Fatalf("GetBodyWithFlags: %v", err)
	}

	assert.JSONEq(t, `{"hello":"world"}`, body)
}

func applyBody(t *testing.T, fields []cli.BodyField, sets map[string][]string, base string) string {
	t.Helper()

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)

	for name, values := range sets {
		for _, value := range values {
			if err := cmd.Flags().Set(name, value); err != nil {
				t.Fatalf("set --%s=%s: %v", name, value, err)
			}
		}
	}

	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	body, err := cli.ApplyBodyFlags(cmd, params, "application/json", base, fields)
	if err != nil {
		t.Fatalf("ApplyBodyFlags: %v", err)
	}
	return body
}

func TestApplyBodyFlagsNullableScalars(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "display_name", FlagName: "display-name", Type: "string-nullable"},
		{Name: "count", FlagName: "count", Type: "int64-nullable"},
	}

	body := applyBody(t, fields, map[string][]string{
		"display-name": {"null"},
		"count":        {"7"},
	}, ``)

	assert.JSONEq(t, `{"display_name":null,"count":7}`, body)
}

func TestApplyBodyFlagsRepeatableSlices(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "tags", FlagName: "tag", Type: "string-slice"},
		{Name: "scores", FlagName: "score", Type: "int64-slice"},
	}

	body := applyBody(t, fields, map[string][]string{
		"tag":   {"alpha", "beta"},
		"score": {"1", "2", "3"},
	}, ``)

	assert.JSONEq(t, `{"tags":["alpha","beta"],"scores":[1,2,3]}`, body)
}

func TestApplyBodyFlagsStringMap(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "string-map"},
	}

	body := applyBody(t, fields, map[string][]string{
		"metadata": {"region=eu", "tier=gold"},
	}, ``)

	assert.JSONEq(t, `{"metadata":{"region":"eu","tier":"gold"}}`, body)
}

func TestApplyBodyFlagsJSONMapKeepsTypes(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	body := applyBody(t, fields, map[string][]string{
		"metadata": {`{"price":499,"active":true,"tier":"enterprise"}`},
	}, ``)

	assert.JSONEq(t, `{"metadata":{"price":499,"active":true,"tier":"enterprise"}}`, body)
}

func TestApplyBodyFlagsJSONMapKeyValueStaysString(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	body := applyBody(t, fields, map[string][]string{
		"metadata": {"price=499", "region=eu,tier=gold"},
	}, ``)

	assert.JSONEq(t, `{"metadata":{"price":"499","region":"eu","tier":"gold"}}`, body)
}

func TestApplyBodyFlagsJSONMapMergesInOrder(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	body := applyBody(t, fields, map[string][]string{
		"metadata": {`{"price":499,"tier":"gold"}`, "tier=enterprise"},
	}, ``)

	assert.JSONEq(t, `{"metadata":{"price":499,"tier":"enterprise"}}`, body)
}

func TestJSONMapFlagRejectsBadValues(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	tests := []struct {
		value   string
		wantErr string
	}{
		{`{"price":`, `invalid argument "{\"price\":" for "--metadata" flag: invalid JSON object: unexpected end of JSON input`},
		{`["price"]`, `invalid argument "[\"price\"]" for "--metadata" flag: must be a JSON object, got an array`},
		{"price", `invalid argument "price" for "--metadata" flag: price must be formatted as key=value`},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			cmd := &cobra.Command{Use: "test"}
			cli.AddBodyFieldFlags(cmd, fields)

			err := cmd.Flags().Set("metadata", tt.value)
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestApplyBodyFlagsJSONMapQuotedKeyValue(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	body := applyBody(t, fields, map[string][]string{"metadata": {`"a=b"`}}, ``)

	assert.JSONEq(t, `{"metadata":{"a":"b"}}`, body)
}

func TestApplyBodyFlagsJSONMapEmptyObjectSendsEmpty(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	body := applyBody(t, fields, map[string][]string{"metadata": {`{}`}}, ``)

	assert.JSONEq(t, `{"metadata":{}}`, body)
}

func TestApplyBodyFlagsJSONMapValueWithEquals(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map"},
	}

	body := applyBody(t, fields, map[string][]string{"metadata": {"a=b=c"}}, ``)

	assert.JSONEq(t, `{"metadata":{"a":"b=c"}}`, body)
}

func TestApplyBodyFlagsJSONFallback(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "documents", FlagName: "documents", Type: "json"},
		{Name: "invoke_options", FlagName: "invoke-options", Type: "json"},
	}

	body := applyBody(t, fields, map[string][]string{
		"documents":      {`[{"id":"a"},{"id":"b"}]`},
		"invoke-options": {`{"timeout":30}`},
	}, ``)

	assert.JSONEq(t, `{"documents":[{"id":"a"},{"id":"b"}],"invoke_options":{"timeout":30}}`, body)
}

func TestApplyBodyFlagsJSONOrString(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "model", FlagName: "model", Type: "json-or-string"},
	}

	// Bare string passes through verbatim — no double-quoting required.
	bare := applyBody(t, fields, map[string][]string{"model": {"openai/gpt-4o"}}, ``)
	assert.JSONEq(t, `{"model":"openai/gpt-4o"}`, bare)

	// Structured values (object/array) are parsed as JSON.
	obj := applyBody(t, fields, map[string][]string{"model": {`{"id":"openai/gpt-4o","retry":{"count":2}}`}}, ``)
	assert.JSONEq(t, `{"model":{"id":"openai/gpt-4o","retry":{"count":2}}}`, obj)

	arr := applyBody(t, []cli.BodyField{{Name: "input", FlagName: "input", Type: "json-or-string"}},
		map[string][]string{"input": {`[{"role":"user"}]`}}, ``)
	assert.JSONEq(t, `{"input":[{"role":"user"}]}`, arr)

	// A plain string containing spaces stays a string.
	text := applyBody(t, []cli.BodyField{{Name: "input", FlagName: "input", Type: "json-or-string"}},
		map[string][]string{"input": {"plain text"}}, ``)
	assert.JSONEq(t, `{"input":"plain text"}`, text)

	// Backward compat: the old double-quoting workaround (a JSON string literal)
	// still decodes to the same bare string, not a doubly-quoted one.
	quoted := applyBody(t, fields, map[string][]string{"model": {`"openai/gpt-4o"`}}, ``)
	assert.JSONEq(t, `{"model":"openai/gpt-4o"}`, quoted)
}

func TestApplyBodyFlagsJSONOrStringRejectsInvalidJSON(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "model", FlagName: "model", Type: "json-or-string"},
	}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	// A value that opens like structured JSON but is malformed still errors.
	if err := cmd.Flags().Set("model", `{"id":`); err != nil {
		t.Fatalf("set model: %v", err)
	}
	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	if _, err := cli.ApplyBodyFlags(cmd, params, "application/json", ``, fields); err == nil {
		t.Fatal("expected JSON parse error for malformed object")
	}
}

func TestApplyBodyFlagsJSONRejectsInvalid(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "documents", FlagName: "documents", Type: "json"},
	}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	if err := cmd.Flags().Set("documents", "not json"); err != nil {
		t.Fatalf("set documents: %v", err)
	}
	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	if _, err := cli.ApplyBodyFlags(cmd, params, "application/json", ``, fields); err == nil {
		t.Fatal("expected JSON parse error")
	}
}

func TestApplyBodyFlagsEnumStringRejectsInvalid(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "color", FlagName: "color", Type: "enum-string", Enum: []string{"red", "green", "blue"}},
	}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	if err := cmd.Flags().Set("color", "purple"); err != nil {
		t.Fatalf("set color: %v", err)
	}
	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	_, err := cli.ApplyBodyFlags(cmd, params, "application/json", ``, fields)
	if err == nil {
		t.Fatal("expected enum validation error")
	}
}

func TestApplyBodyFlagsOverridesStructuredBody(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, []cli.BodyField{
		{
			Name:        "instructions",
			FlagName:    "instructions",
			Type:        "string",
			Description: "Agent instructions",
		},
	})

	if err := cmd.Flags().Set("instructions", "updated"); err != nil {
		t.Fatalf("set flag: %v", err)
	}

	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	body, err := cli.ApplyBodyFlags(cmd, params, "application/json", `{"instructions":"original"}`, []cli.BodyField{
		{
			Name:     "instructions",
			FlagName: "instructions",
			Type:     "string",
		},
	})
	if err != nil {
		t.Fatalf("ApplyBodyFlags: %v", err)
	}

	assert.JSONEq(t, `{"instructions":"updated"}`, body)
}

// A body field whose name matches a global flag used to take that flag's long
// name, which made cobra drop the global from the command entirely — including
// its shorthand, so `-o` stopped resolving on a command with an `output-format`
// body field.
func TestBodyFieldFlagsDoNotShadowGlobalFlags(t *testing.T) {
	root := &cobra.Command{Use: "orq"}
	root.PersistentFlags().StringP("output-format", "o", "toon", "Output format")
	root.PersistentFlags().Bool("raw", false, "Output result of --jmespath as raw")

	cmd := &cobra.Command{Use: "generate", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(cmd)

	fields := []cli.BodyField{
		{Name: "output_format", FlagName: "output-format", Type: "string"},
		{Name: "raw", FlagName: "raw", Type: "bool"},
		{Name: "prompt", FlagName: "prompt", Type: "string"},
	}
	cli.AddBodyFieldFlags(cmd, fields)

	// The body fields moved out of the way...
	assert.NotNil(t, cmd.Flags().Lookup("body-output-format"))
	assert.NotNil(t, cmd.Flags().Lookup("body-raw"))
	assert.Nil(t, cmd.Flags().Lookup("output-format"), "body field must not claim a global flag name")

	// ...so the globals and their shorthands still resolve on this command.
	root.SetArgs([]string{"generate", "-o", "json", "--body-output-format", "png", "--prompt", "a cat"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}

	outputFormat, err := root.PersistentFlags().GetString("output-format")
	if err != nil {
		t.Fatalf("get global output-format: %v", err)
	}
	assert.Equal(t, "json", outputFormat)

	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	body, err := cli.ApplyBodyFlags(cmd, params, "application/json", ``, fields)
	if err != nil {
		t.Fatalf("ApplyBodyFlags: %v", err)
	}

	// The renamed flag still writes the original body key.
	assert.JSONEq(t, `{"output_format":"png","prompt":"a cat"}`, body)
}

// The JMESPath filter is named `jmespath` so that `query` — by far the most
// common colliding field name — stays available to endpoints.
func TestBodyFieldNamedQueryKeepsItsFlag(t *testing.T) {
	root := &cobra.Command{Use: "orq"}
	root.PersistentFlags().StringP("jmespath", "j", "", "Filter / project results using JMESPath")

	cmd := &cobra.Command{Use: "search", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(cmd)

	fields := []cli.BodyField{{Name: "query", FlagName: "query", Type: "string"}}
	cli.AddBodyFieldFlags(cmd, fields)

	assert.NotNil(t, cmd.Flags().Lookup("query"), "endpoints keep the obvious --query name")

	root.SetArgs([]string{"search", "--query", "checkout", "-j", "data[0].trace_id"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}

	jmespath, err := root.PersistentFlags().GetString("jmespath")
	if err != nil {
		t.Fatalf("get global jmespath: %v", err)
	}
	assert.Equal(t, "data[0].trace_id", jmespath)

	params := viper.New()
	if err := params.BindPFlags(cmd.Flags()); err != nil {
		t.Fatalf("bind flags: %v", err)
	}

	body, err := cli.ApplyBodyFlags(cmd, params, "application/json", ``, fields)
	if err != nil {
		t.Fatalf("ApplyBodyFlags: %v", err)
	}
	assert.JSONEq(t, `{"query":"checkout"}`, body)
}

// pflag panics when a flag is registered twice, so a body field colliding with
// one of the shared request-body flags has to be renamed as well.
func TestBodyFieldFlagsDoNotCollideWithRequestBodyFlags(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFlags(cmd)
	cli.AddExampleFlag(cmd)

	fields := []cli.BodyField{
		{Name: "example", FlagName: "example", Type: "string"},
		{Name: "stdin", FlagName: "stdin", Type: "bool"},
	}

	assert.NotPanics(t, func() { cli.AddBodyFieldFlags(cmd, fields) })
	assert.NotNil(t, cmd.Flags().Lookup("body-example"))
	assert.NotNil(t, cmd.Flags().Lookup("body-stdin"))

	// The real request-body flags kept their types.
	assert.Equal(t, "string", cmd.Flags().Lookup("from-file").Value.Type())
	assert.Equal(t, "bool", cmd.Flags().Lookup("example").Value.Type())
}

func TestApplyBodyFlagsNormalizesDateTime(t *testing.T) {
	cli.PinTimeForTest(t, bodyTestNow)

	fields := []cli.BodyField{
		{Name: "from", FlagName: "from", Type: "datetime"},
		{Name: "to", FlagName: "to", Type: "datetime"},
	}

	body := applyBody(t, fields, map[string][]string{
		"from": {"24h"},
		"to":   {"2026-08-31T17:40:00+02:00"},
	}, ``)

	var decoded struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &decoded))

	assert.Equal(t, "2026-08-31T12:00:00Z", decoded.From)

	// Offset and all, byte-for-byte.
	assert.Equal(t, "2026-08-31T17:40:00+02:00", decoded.To)
}

var bodyTestNow = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

// A nullable date-time normalizes like any other and still sends JSON null.
func TestApplyBodyFlagsNullableDateTime(t *testing.T) {
	cli.PinTimeForTest(t, bodyTestNow)

	fields := []cli.BodyField{{Name: "expires_at", FlagName: "expires-at", Type: "datetime-nullable"}}

	for _, tc := range []struct {
		name  string
		value string
		want  string
	}{
		{"relative", "24h", `{"expires_at":"2026-08-31T12:00:00Z"}`},
		{"explicit null", "null", `{"expires_at":null}`},
		{"rfc3339 verbatim", "2026-08-31T17:40:00+02:00", `{"expires_at":"2026-08-31T17:40:00+02:00"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.JSONEq(t, tc.want, applyBody(t, fields, map[string][]string{"expires-at": {tc.value}}, ``))
		})
	}
}

// `from: 24h` means what `--from 24h` means.
func TestShorthandNormalizesDateTimeFields(t *testing.T) {
	cli.PinTimeForTest(t, bodyTestNow)

	fields := []cli.BodyField{
		{Name: "from", FlagName: "from", Type: "datetime"},
		{Name: "note", FlagName: "note", Type: "string"},
	}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	params := viper.New()
	require.NoError(t, params.BindPFlags(cmd.Flags()))

	body, err := cli.GetBodyWithFlags(cmd, "application/json", []string{"from: 24h, note: hi"}, params, fields)
	require.NoError(t, err)
	assert.JSONEq(t, `{"from":"2026-08-31T12:00:00Z","note":"hi"}`, body)

	_, err = cli.GetBodyWithFlags(cmd, "application/json", []string{"from: banana"}, params, fields)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "from")
	assert.Contains(t, err.Error(), "is not a timestamp")
}

func TestApplyBodyFlagsRejectsUnparseableDateTime(t *testing.T) {
	fields := []cli.BodyField{{Name: "from", FlagName: "from", Type: "datetime"}}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	require.NoError(t, cmd.Flags().Set("from", "banana"))

	params := viper.New()
	require.NoError(t, params.BindPFlags(cmd.Flags()))

	_, err := cli.ApplyBodyFlags(cmd, params, "application/json", ``, fields)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--from")
	assert.Contains(t, err.Error(), "24h")
}

func TestDateTimeBodyFlagHelpMentionsRelativeValues(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, []cli.BodyField{{Name: "from", FlagName: "from", Type: "datetime"}})

	assert.Contains(t, cmd.Flags().Lookup("from").Usage, cli.DateTimeFlagHelp)
}

var bodyRunStatuses = []string{"RUN_STATUS_UNSPECIFIED", "RUN_STATUS_RUNNING", "RUN_STATUS_COMPLETED"}

func TestBodyFlagsNormalizeDurations(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "window", FlagName: "window", Type: "duration"},
		{Name: "ttl", FlagName: "ttl", Type: "duration-nullable"},
	}

	assert.JSONEq(t, `{"window":"604800s"}`, applyBody(t, fields, map[string][]string{"window": {"7d"}}, ``))
	assert.JSONEq(t, `{"ttl":"5400s"}`, applyBody(t, fields, map[string][]string{"ttl": {"1h30m"}}, ``))
	assert.JSONEq(t, `{"ttl":null}`, applyBody(t, fields, map[string][]string{"ttl": {"null"}}, ``))
}

func TestShorthandNormalizesDurationFields(t *testing.T) {
	fields := []cli.BodyField{{Name: "window", FlagName: "window", Type: "duration"}}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	params := viper.New()
	require.NoError(t, params.BindPFlags(cmd.Flags()))

	for input, want := range map[string]string{
		"window: 7d":     `{"window":"604800s"}`,
		"window: 604800": `{"window":"604800s"}`,
		"window: 1.5":    `{"window":"1.5s"}`,
		"window: 007":    `{"window":"7s"}`,
		"window: 90m":    `{"window":"5400s"}`,
		"window: 3600s":  `{"window":"3600s"}`,
	} {
		body, err := cli.GetBodyWithFlags(cmd, "application/json", []string{input}, params, fields)
		require.NoError(t, err, input)
		assert.JSONEq(t, want, body, input)
	}

	_, err := cli.GetBodyWithFlags(cmd, "application/json", []string{"window: banana"}, params, fields)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "window")
}

func TestBodyFlagsResolveEnums(t *testing.T) {
	fields := []cli.BodyField{
		{Name: "status", FlagName: "status", Type: "enum-string", Enum: bodyRunStatuses},
		{Name: "previous", FlagName: "previous", Type: "string-nullable", Enum: bodyRunStatuses},
	}

	assert.JSONEq(t, `{"status":"RUN_STATUS_COMPLETED"}`, applyBody(t, fields, map[string][]string{"status": {"completed"}}, ``))
	assert.JSONEq(t, `{"previous":"RUN_STATUS_RUNNING"}`, applyBody(t, fields, map[string][]string{"previous": {"running"}}, ``))
	assert.JSONEq(t, `{"previous":null}`, applyBody(t, fields, map[string][]string{"previous": {"null"}}, ``))
}

func TestEnumBodyFlagHelpAndCompletionUseDisplayValues(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, []cli.BodyField{{Name: "status", FlagName: "status", Type: "enum-string", Enum: bodyRunStatuses}})

	assert.Contains(t, cmd.Flags().Lookup("status").Usage, "one of: running, completed")
	assert.NotContains(t, cmd.Flags().Lookup("status").Usage, "UNSPECIFIED")

	completions, _ := cmd.GetFlagCompletionFunc("status")
	require.NotNil(t, completions)
	values, _ := completions(cmd, nil, "")
	assert.Equal(t, []string{"running", "completed"}, values)
}

func TestShorthandResolvesEnumFields(t *testing.T) {
	fields := []cli.BodyField{{Name: "status", FlagName: "status", Type: "enum-string", Enum: bodyRunStatuses}}

	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, fields)
	params := viper.New()
	require.NoError(t, params.BindPFlags(cmd.Flags()))

	body, err := cli.GetBodyWithFlags(cmd, "application/json", []string{"status: completed"}, params, fields)
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":"RUN_STATUS_COMPLETED"}`, body)

	_, err = cli.GetBodyWithFlags(cmd, "application/json", []string{"status: banana"}, params, fields)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not one of")
}

func TestAddBodyFieldFlagsJSONMapHelp(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cli.AddBodyFieldFlags(cmd, []cli.BodyField{
		{Name: "metadata", FlagName: "metadata", Type: "json-map", Description: "Metadata of the chunk"},
	})

	usage := cmd.Flags().Lookup("metadata").Usage
	assert.Contains(t, usage, "Metadata of the chunk")
	assert.Contains(t, usage, cli.JSONMapFlagHelp)
}
