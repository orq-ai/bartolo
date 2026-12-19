defmodule SDK_ROOT.ValidationError do
  defexception [:message]
end

defmodule SDK_ROOT.ApiError do
  defexception [:status, :headers, :body, :detail]
  def message(e), do: "API returned HTTP #{e.status}"
end

defmodule SDK_ROOT.TransportError do
  defexception [:message]
end

defmodule SDK_ROOT.Codec do
  @moduledoc false
  alias SDK_ROOT.ValidationError

  @external_resource Path.expand("../../priv/schema.json", __DIR__)
  @revision File.read!(@external_resource) |> :erlang.phash2()
  def definition do
    key = {__MODULE__, @revision}

    case :persistent_term.get(key, nil) do
      nil ->
        data =
          Application.app_dir(:SDK_APP, "priv/schema.json") |> File.read!() |> Jason.decode!()

        :persistent_term.put(key, data)
        data

      data ->
        data
    end
  end

  defp invalid(name), do: raise(ValidationError, message: "Invalid #{name}")
  defp require_valid(ok, name), do: if(!ok, do: invalid(name))

  # Only compiled, schema-derived names become atoms. Never intern JSON keys.
  def encode(%module{} = object) do
    name = List.last(Module.split(module))
    spec = definition()["types"][name] || invalid("model")

    cond do
      spec["fields"] ->
        extra = encode(object.additional_properties)

        Enum.reduce(spec["fields"], extra, fn f, acc ->
          value = Map.fetch!(object, String.to_existing_atom(f["name"]))

          if is_nil(value) and (!f["required"] or f["readOnly"] == true or f["writeOnly"] == true) do
            acc
          else
            Map.put(acc, f["wire"], encode(value))
          end
        end)

      spec["variants"] ->
        raw = encode(object.value)

        if object.variant != :unknown do
          selected = tagged(spec, raw)
          chosen = Enum.find_index(module.variants(), &(&1 == object.variant))

          if is_nil(chosen) or (selected != nil and selected["branch"] != chosen) or
               (is_nil(selected) and spec["tagged"] == true) do
            invalid("#{name} discriminator")
          end
        end

        raw

      true ->
        encode(object.value)
    end
  end

  def encode(map) when is_map(map), do: Map.new(map, fn {k, v} -> {to_string(k), encode(v)} end)
  def encode(list) when is_list(list), do: Enum.map(list, &encode/1)
  def encode(value), do: value

  defp tagged(%{"property" => prop} = spec, raw) when is_map(raw) do
    if is_binary(raw[prop]) do
      spec["tags"][raw[prop]] ||
        Enum.find_value(spec["tagPatterns"] || [], fn p ->
          if pattern?(p["pattern"], raw[prop]), do: p["rule"]
        end)
    end
  end

  defp tagged(_, _), do: nil

  def decode(rule, value, mode \\ :response)
  def decode(nil, value, _), do: value
  def decode(%{"nullable" => true}, nil, _), do: nil
  def decode(%{"kind" => "any"}, value, _), do: value
  def decode(%{"kind" => "boolean"}, v, _) when is_boolean(v), do: v
  def decode(%{"kind" => "binary"}, v, _) when is_binary(v), do: v

  def decode(%{"kind" => "string"} = r, v, _) when is_binary(v) do
    require_valid(String.valid?(v), "UTF-8")
    check_length(r, length(String.to_charlist(v)))
    if r["pattern"], do: require_valid(pattern?(r["pattern"], v), "string pattern")
    v
  end

  def decode(%{"kind" => kind} = r, v, _) when kind in ["number", "integer"] and is_number(v) do
    if kind == "integer", do: require_valid(v == trunc(v), "integer")
    if min = r["min"], do: require_valid(v > min or (v == min and !r["exclusiveMin"]), "minimum")
    if max = r["max"], do: require_valid(v < max or (v == max and !r["exclusiveMax"]), "maximum")

    if step = r["multipleOf"],
      do: require_valid(step > 0 and abs(v / step - round(v / step)) < 1.0e-8, "multipleOf")

    if kind == "integer", do: trunc(v), else: v
  end

  def decode(%{"kind" => "array"} = r, v, m) when is_list(v) do
    check_length(r, length(v))
    Enum.map(v, &decode(r["item"], &1, m))
  end

  def decode(%{"kind" => "map"} = r, v, m) when is_map(v),
    do: Map.new(v, fn {k, x} -> {k, decode(r["item"], x, m)} end)

  def decode(%{"kind" => kind}, v, mode) do
    spec = definition()["types"][kind] || invalid(kind)
    module = Module.concat([SDK_ROOT.Models, kind])

    cond do
      spec["fields"] ->
        object(module, spec, v, mode)

      spec["enum"] ->
        decode(%{"kind" => spec["base"]}, v, mode)
        if mode != :response, do: require_valid(v in spec["enum"], kind)
        v

      spec["variants"] ->
        union(module, spec, v, mode)

      spec["collection"] ->
        struct!(module, value: decode(spec["collection"], v, mode))
    end
  end

  defp object(module, spec, v, mode) when is_map(v) do
    obj = struct(module)

    {result, rest} =
      Enum.reduce(spec["fields"], {obj, v}, fn f, {acc, left} ->
        wire = f["wire"]
        skip = if mode == :request, do: f["readOnly"], else: f["writeOnly"]

        cond do
          skip ->
            if mode == :request and Map.has_key?(v, wire), do: invalid("read-only field #{wire}")
            {acc, Map.delete(left, wire)}

          Map.has_key?(v, wire) ->
            key = String.to_existing_atom(f["name"])

            {Map.put(acc, key, decode(f["type"], Map.fetch!(v, wire), mode)),
             Map.delete(left, wire)}

          f["required"] ->
            invalid("missing #{wire}")

          true ->
            {acc, left}
        end
      end)

    if spec["closed"] and map_size(rest) > 0, do: invalid("additional property")
    extras = Map.new(rest, fn {key, x} -> {key, decode(spec["extra"], x, mode)} end)
    Map.put(result, :additional_properties, extras)
  end

  defp object(_, _, _, _), do: invalid("object")

  defp union(module, spec, v, mode) do
    selected = tagged(spec, v)

    cond do
      selected != nil ->
        variant(module, selected, decode(selected, v, mode))

      spec["tagged"] == true ->
        if mode != :response or not is_map(v) or not is_binary(v[spec["property"]]),
          do: invalid("discriminator")

        struct!(module, variant: :unknown, value: v)

      true ->
        trial = if mode == :response, do: :trial, else: mode

        cases =
          Enum.reduce_while(spec["variants"], [], fn rule, acc ->
            try do
              item = {rule, decode(rule, v, trial)}
              if spec["oneOf"], do: {:cont, [item | acc]}, else: {:halt, [item]}
            rescue
              ValidationError -> {:cont, acc}
            end
          end)

        case cases do
          [{rule, value}] -> if spec["scalar"], do: value, else: variant(module, rule, value)
          [] -> invalid("union, no matching alternative")
          _ -> invalid("ambiguous oneOf")
        end
    end
  end

  defp variant(module, rule, value),
    do: struct!(module, variant: Enum.fetch!(module.variants(), rule["branch"]), value: value)

  defp check_length(r, n) do
    if min = r["minLength"], do: require_valid(n >= min, "minimum length")
    if max = r["maxLength"], do: require_valid(n <= max, "maximum length")
  end

  defp pattern?(p, s) do
    case Regex.compile(p, "u") do
      {:ok, regex} -> Regex.match?(regex, s)
      _ -> invalid("regular expression")
    end
  end
end
