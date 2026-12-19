defmodule SDK_ROOT.Transport do
  @moduledoc false
  alias SDK_ROOT.{ApiError, Codec, Streams, TransportError, ValidationError}

  @verbs %{
    "GET" => :get,
    "HEAD" => :head,
    "OPTIONS" => :options,
    "PUT" => :put,
    "POST" => :post,
    "PATCH" => :patch,
    "DELETE" => :delete,
    "TRACE" => :trace
  }

  def call(config, key, params, options) do
    {_, data} = execute(config, key, Map.new(params), options)
    {:ok, data}
  rescue
    error in [ApiError, TransportError, ValidationError, Jason.DecodeError, Jason.EncodeError] ->
      {:error, error}
  end

  def pages(config, key, params, options) do
    page = Codec.definition()["operations"][key]["page"]
    args = string_keys(params)
    cursor = page["cursor"]
    if args[page["before"]], do: invalid("cannot paginate backwards")

    Stream.unfold({args, MapSet.new([args[cursor]])}, fn
      nil ->
        nil

      :repeated ->
        invalid("repeated cursor")

      :absent ->
        invalid("missing cursor")

      {values, seen} ->
        {raw, result} = execute(config, key, values, options)

        next =
          if page["next"] do
            raw[page["next"]]
          else
            item = List.last(raw[page["items"]] || [])
            item[page["id"]]
          end

        state =
          cond do
            page["more"] && raw[page["more"]] != true -> nil
            next in [nil, ""] -> if page["more"], do: :absent, else: nil
            MapSet.member?(seen, next) -> :repeated
            true -> {Map.put(values, cursor, next), MapSet.put(seen, next)}
          end

        {result, state}
    end)
  end

  defp execute(config, key, params, opts) do
    schema = Codec.definition()
    op = schema["operations"][key] || invalid("unknown operation")
    args = string_keys(params)
    names = Enum.map(op["params"] || [], & &1["key"])
    allowed = if op["body"], do: ["body" | names], else: names
    if Map.keys(args) -- allowed != [], do: invalid("unexpected arguments")
    timeout = opts[:timeout_ms] || config[:timeout_ms] || op["timeout"] || schema["timeout"]
    retries = opts[:retries] || config[:retries] || schema["retries"]

    unless is_integer(timeout) and timeout >= 0 and is_integer(retries) and retries >= 0,
      do: invalid("invalid timeout or retries")

    deadline = if timeout > 0, do: now() + timeout
    base = String.trim_trailing(config[:server_url] || schema["server"], "/")
    uri = URI.parse(base)

    if uri.scheme not in ["http", "https"] || uri.host in [nil, ""] || uri.userinfo || uri.query ||
         uri.fragment,
       do: invalid("set server_url to an absolute HTTP(S) URL")

    headers = Map.merge(%{"user-agent" => schema["userAgent"]}, headers(config[:headers]))
    headers = if op["accept"], do: Map.put(headers, "accept", op["accept"]), else: headers
    initial = %{path: op["path"], query: [], cookies: [], headers: headers}

    request =
      Enum.reduce(op["params"] || [], initial, fn p, acc ->
        case Map.fetch(args, p["key"]) do
          {:ok, val} ->
            wire = Codec.encode(val)
            Codec.decode(p["type"], wire, :request)
            parameter(acc, p, wire)

          :error ->
            if p["required"], do: invalid("missing " <> p["key"]), else: acc
        end
      end)

    request = auth(request, op["security"] || [], config)

    headers =
      case request.cookies do
        [] -> request.headers
        cookies -> Map.put(request.headers, "cookie", Enum.join(cookies, "; "))
      end

    url =
      case request.query do
        [] -> base <> request.path
        query -> base <> request.path <> "?" <> URI.encode_query(query, :rfc3986)
      end

    {body, headers} = body(op, args, headers)
    headers = Map.merge(headers, headers(opts[:headers]))
    method = Map.fetch!(@verbs, op["method"])

    can_retry =
      method in [:get, :head, :options, :put, :delete] or (headers["idempotency-key"] || "") != ""

    streaming =
      Enum.any?(op["results"], fn {_, c} -> c["encoding"] in ["event-stream", "json-lines"] end)

    request =
      Keyword.merge(
        config[:req_options] || [],
        [
          method: method,
          url: url,
          headers: headers,
          retry: false,
          redirect: false,
          decode_body: false,
          compressed: false
        ] ++ body
      )

    request = if streaming, do: Keyword.put(request, :into, :self), else: request
    send_request(request, op, deadline, if(can_retry, do: retries, else: 0), 0)
  end

  defp body(op, args, h) do
    c = op["body"]

    cond do
      !Map.has_key?(args, "body") ->
        if op["required"], do: invalid("missing body")
        {[], h}

      true ->
        raw = Codec.encode(args["body"])
        raw = if op["stream"] && is_map(raw), do: Map.put(raw, "stream", true), else: raw
        Codec.decode(c["type"], raw, :request)

        case c["encoding"] do
          "multipart" ->
            fields = Codec.definition()["types"][c["type"]["kind"]]["fields"] || []
            files = for f <- fields, f["type"]["kind"] == "binary", do: f["wire"]

            form =
              Enum.map(raw, fn {name, v} ->
                if name in files,
                  do: {name, {v, filename: "upload", content_type: "application/octet-stream"}},
                  else: {name, string(v)}
              end)

            {[form_multipart: form], h}

          encoding ->
            bytes =
              case encoding do
                x when x in ["binary", "text"] ->
                  raw

                "form" ->
                  URI.encode_query(
                    Enum.flat_map(raw, fn {name, v} ->
                      Enum.map(List.wrap(v), &{name, string(&1)})
                    end)
                  )

                _ ->
                  Jason.encode!(raw)
              end

            {[body: bytes], Map.put(h, "content-type", c["media"])}
        end
    end
  end

  defp auth(req, [], _), do: req

  defp auth(req, groups, config) do
    creds = string_keys(config[:credentials] || %{})

    Enum.find_value(groups, fn group ->
      if group != [] do
        values =
          Enum.map(group, fn p ->
            id = p["id"]

            credential =
              creds[id] || (config[:credential] && config[:credential].(id)) ||
                (length(group) == 1 && config[:api_key])

            {p, credential}
          end)

        if Enum.all?(values, fn {p, x} ->
             is_binary(x) and x != "" and p["in"] in ["query", "header", "cookie"]
           end) do
          Enum.reduce(values, req, fn {p, x}, acc ->
            value =
              case p["scheme"] do
                "Basic" -> "Basic " <> Base.encode64(x)
                "Bearer" -> "Bearer " <> x
                _ -> x
              end

            parameter(acc, p, value)
          end)
        end
      end
    end) || if([] in groups, do: req, else: invalid("missing API credentials"))
  end

  defp parameter(req, p, v) do
    name = p["name"]

    simple = fn ->
      cond do
        is_list(v) ->
          Enum.map_join(v, ",", &string/1)

        is_map(v) ->
          Enum.map_join(v, ",", fn {k, x} ->
            k <> if(p["explode"], do: "=", else: ",") <> string(x)
          end)

        true ->
          string(v)
      end
    end

    case p["in"] do
      "path" ->
        value = simple.()
        if value in [".", ".."], do: invalid("unsafe path component")

        %{
          req
          | path:
              String.replace(
                req.path,
                "{" <> name <> "}",
                URI.encode(value, &URI.char_unreserved?/1)
              )
        }

      "header" ->
        %{req | headers: Map.put(req.headers, String.downcase(name), simple.())}

      "cookie" ->
        %{
          req
          | cookies:
              req.cookies ++ [name <> "=" <> URI.encode(simple.(), &URI.char_unreserved?/1)]
        }

      "query" ->
        pairs =
          cond do
            is_list(v) && p["explode"] ->
              Enum.map(v, &{name, string(&1)})

            is_list(v) ->
              [
                {name,
                 Enum.map_join(
                   v,
                   %{"pipeDelimited" => "|", "spaceDelimited" => " "}[p["style"]] || ",",
                   &string/1
                 )}
              ]

            is_map(v) && p["style"] == "deepObject" ->
              Enum.map(v, fn {k, x} -> {name <> "[" <> k <> "]", string(x)} end)

            is_map(v) && p["explode"] ->
              Enum.map(v, fn {k, x} -> {k, string(x)} end)

            true ->
              [{name, simple.()}]
          end

        %{req | query: req.query ++ pairs}
    end
  end

  defp send_request(options, op, deadline, left, attempt) do
    timeout = if deadline, do: deadline - now(), else: :infinity
    if timeout != :infinity and timeout <= 0, do: expired()
    options = Keyword.put(options, :receive_timeout, timeout)

    case Req.request(options) do
      {:ok, resp} when resp.status in [408, 429, 500, 502, 503, 504] and left > 0 ->
        if match?(%Req.Response.Async{}, resp.body), do: Req.cancel_async_response(resp)
        wait = delay(List.first(Req.Response.get_header(resp, "retry-after")), attempt)
        if deadline && now() + wait >= deadline, do: expired()
        Process.sleep(wait)
        send_request(options, op, deadline, left - 1, attempt + 1)

      {:ok, resp} when resp.status in 200..299 ->
        c = content(op["results"], resp.status)

        case c["encoding"] do
          x when x in ["event-stream", "json-lines"] ->
            {nil, Streams.parse(resp.body, c)}

          _ ->
            bytes = read_body(resp.body)

            if is_nil(c) || resp.status == 204 do
              {nil, nil}
            else
              raw = payload(bytes, c)
              {raw, Codec.decode(c["type"], raw)}
            end
        end

      {:ok, resp} ->
        bytes = read_body(resp.body)
        c = content(op["errors"], resp.status)

        detail =
          try do
            Codec.decode(c["type"], payload(bytes, c))
          rescue
            _ in [Jason.DecodeError, ValidationError] -> nil
          end

        raise ApiError, status: resp.status, headers: resp.headers, body: bytes, detail: detail

      {:error, _} ->
        raise TransportError, message: "HTTP request failed"
    end
  end

  defp content(table, status),
    do: table[to_string(status)] || table["#{div(status, 100)}XX"] || table["default"]

  defp payload(bytes, %{"encoding" => enc}) when enc in ["binary", "text"], do: bytes
  defp payload(bytes, _), do: Jason.decode!(bytes)
  defp read_body(bytes) when is_binary(bytes), do: bytes
  defp read_body(stream), do: Enum.into(stream, "")
  defp string(v) when is_list(v) or is_map(v), do: Jason.encode!(v)
  defp string(v), do: to_string(v)
  defp string_keys(values), do: Map.new(values, fn {k, v} -> {to_string(k), v} end)

  defp headers(values),
    do: Map.new(values || [], fn {k, v} -> {String.downcase(to_string(k)), v} end)

  defp invalid(message), do: raise(ValidationError, message: message)
  defp expired, do: raise(TransportError, message: "request timeout")
  defp now, do: System.monotonic_time(:millisecond)

  defp delay(value, attempt) do
    case Integer.parse(value || "") do
      {secs, ""} when secs >= 0 ->
        secs * 1000

      _ ->
        case :httpd_util.convert_request_date(String.to_charlist(value || "")) do
          {{_, _, _}, {_, _, _}} = date ->
            seconds =
              :calendar.datetime_to_gregorian_seconds(date) -
                :calendar.datetime_to_gregorian_seconds(:calendar.universal_time())

            max(0, seconds) * 1000

          _ ->
            min(6400, 200 * Integer.pow(2, min(attempt, 5)))
        end
    end
  end
end
