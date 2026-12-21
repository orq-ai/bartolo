# frozen_string_literal: true

module BartoloSDK
  ServerEvent = Data.define(:data, :event, :id, :retry_ms)

  # Net::HTTP can split a UTF-8 code point or CRLF across chunks. Only turn
  # bytes into text when an entire line is available.
  class Streams
    def initialize(content)
      @content = content
      @lines = []
      @id = nil
    end

    def each(response, &block)
      return response.read_body(&block) if @content["encoding"] == "binary"

      buffer = +"".b
      catch(:finished) do
        response.read_body do |chunk|
          buffer << chunk.b
          while (ending = buffer.index("\n"))
            line(buffer.slice!(0..ending).chomp.force_encoding(Encoding::UTF_8), &block)
          end
        end
        line(buffer.force_encoding(Encoding::UTF_8), &block) unless buffer.empty?
        line("", &block)
      end
    rescue JSON::ParserError
      raise ValidationError, "Invalid JSON in stream", cause: nil
    end

    private

    def line(text)
      if @content["encoding"] == "json-lines"
        yield Codec.convert(JSON.parse(text), @content["type"], :read) unless text.strip.empty?
      elsif text.empty?
        unless @lines.empty?
          data = @lines.join("\n")
          throw :finished if data == @content["sentinel"]
          yield event(data)
        end
        @lines.clear
        @event = @retry_ms = nil
      else
        key, _, value = text.partition(":")
        value = value.delete_prefix(" ")
        case key
        when "id" then @id = value unless value.include?("\0")
        when "event" then @event = value
        when "retry" then @retry_ms = value.to_i if value.match?(/\A[0-9]+\z/)
        when "data" then @lines << value
        end
      end
    end

    def event(data)
      rule = @content["type"]
      parsed = begin
        JSON.parse(data)
      rescue JSON::ParserError
        raise unless %w[string any].include?(rule&.dig("kind"))
        data
      end
      if @content["envelope"]
        frame = {"event" => @event, "id" => @id, "retry" => @retry_ms}.compact
        Codec.convert(frame.merge("data" => parsed), rule, :read)
      else
        ServerEvent.new(Codec.convert(parsed, rule, :read), @event, @id, @retry_ms)
      end
    end
  end
end
