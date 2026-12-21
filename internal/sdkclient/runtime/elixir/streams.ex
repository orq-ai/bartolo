defmodule SDK_ROOT.ServerEvent do
  defstruct [:data, :event, :id, :retry_ms]

  @type t(item) :: %__MODULE__{
          data: item,
          event: String.t() | nil,
          id: String.t() | nil,
          retry_ms: non_neg_integer() | nil
        }
end

defmodule SDK_ROOT.Streams do
  @moduledoc false
  alias SDK_ROOT.{Codec, ServerEvent}

  # Keep the response enumerable lazy: halting Enum.take/2 must cancel
  # the HTTP stream, including if the server never sends another frame.
  def parse(chunks, content) do
    lines = chunks |> Stream.concat([:end]) |> Stream.transform("", &split/2)

    if content["encoding"] == "json-lines" do
      lines
      |> Stream.reject(&(&1 == ""))
      |> Stream.map(&Codec.decode(content["type"], Jason.decode!(&1)))
    else
      lines
      |> Stream.transform(%{data: []}, &frame/2)
      |> Stream.take_while(&(&1.data != (content["sentinel"] || "[DONE]")))
      |> Stream.map(&decode(&1, content))
    end
  end

  defp split(:end, last), do: {[strip_cr(last), ""], ""}

  defp split(chunk, rest) do
    parts = :binary.split(rest <> chunk, "\n", [:global])
    {last, lines} = List.pop_at(parts, -1)
    {Enum.map(lines, &strip_cr/1), last}
  end

  defp strip_cr(data), do: String.trim_trailing(data, "\r")

  defp frame("", state) do
    evt =
      case state.data do
        [] -> []
        lines -> [%{state | data: Enum.reverse(lines) |> Enum.join("\n")}]
      end

    {evt, %{data: [], id: state[:id]}}
  end

  defp frame(line, state) do
    {key, val} =
      case :binary.split(line, ":") do
        [k, " " <> v] -> {k, v}
        [k, v] -> {k, v}
        [k] -> {k, ""}
      end

    next =
      case key do
        "data" ->
          %{state | data: [val | state.data]}

        "id" ->
          if String.contains?(val, "\0"), do: state, else: Map.put(state, :id, val)

        "event" ->
          Map.put(state, :event, val)

        "retry" ->
          case Integer.parse(val) do
            {n, ""} when n >= 0 -> Map.put(state, :retry, n)
            _ -> state
          end

        _ ->
          state
      end

    {[], next}
  end

  defp decode(frame, content) do
    data = if content["type"]["kind"] == "string", do: frame.data, else: Jason.decode!(frame.data)

    if content["envelope"] do
      value = %{
        "id" => frame[:id],
        "event" => frame[:event],
        "retry" => frame[:retry],
        "data" => data
      }

      Codec.decode(content["type"], Map.reject(value, fn {k, v} -> k != "data" and is_nil(v) end))
    else
      %ServerEvent{
        data: Codec.decode(content["type"], data),
        id: frame[:id],
        event: frame[:event],
        retry_ms: frame[:retry]
      }
    end
  end
end
