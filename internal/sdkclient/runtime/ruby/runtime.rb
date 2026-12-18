# frozen_string_literal: true

require "net/http"
require "stringio"
require "time"
require "timeout"
require "uri"
require_relative "streams"

module BartoloSDK
  class Runtime
    RETRY_STATUSES = [408, 429, 500, 502, 503, 504].freeze
    IDEMPOTENT = %w[GET HEAD PUT DELETE OPTIONS].freeze
    NETWORK_ERRORS = [Timeout::Error, SocketError, IOError, SystemCallError, Net::HTTPBadResponse,
                      OpenSSL::SSL::SSLError].freeze

    def initialize(server_url: SCHEMA["server"], api_key: nil, credentials: {}, headers: {},
                   timeout_ms: nil, retries: SCHEMA["retries"], user_agent: SCHEMA["userAgent"],
                   http_factory: nil)
      @server = server_url
      @api_key, @credentials = api_key, credentials.transform_keys(&:to_s)
      @headers = {"User-Agent" => user_agent}.merge(headers)
      @timeout_ms, @retries = timeout_ms, retries
      @http_factory = http_factory
    end

    def inspect
      "#<#{self.class}>"
    end

    def call(key, args, options)
      op = SCHEMA["operations"].fetch(key)
      if op["results"].values.compact.any? { |c| %w[event-stream json-lines binary].include?(c["encoding"]) }
        return Enumerator.new { |out| execute(op, args, **options) { |item| out << item } }
      end
      execute(op, args, **options)
    end

    def pages(key, args, options)
      page = SCHEMA["operations"].fetch(key).fetch("page")
      cursor = page.fetch("cursor")
      Enumerator.new do |out|
        if page["before"] && !args[page["before"]].equal?(UNSET)
          raise ValidationError, "Forward pagination cannot use ending_before"
        end
        current = args.dup
        seen = {current[cursor] => true}
        loop do
          result = call(key, current, options)
          out << result
          data = result.to_h
          more = data[page["more"]]
          break if more == false
          token = if page["next"]
                    data[page["next"]]
                  elsif more
                    data[page["items"]]&.last&.fetch(page["id"], nil)
                  end
          break if !more && token.to_s.empty?
          raise ValidationError, "Missing or repeated cursor" if token.to_s.empty? || seen[token]

          seen[token] = true
          current[cursor] = token
        end
      end
    end

    private

    def execute(op, args, timeout_ms: nil, retries: @retries, headers: {}, &block)
      timeout_ms ||= @timeout_ms || op["timeout"] || SCHEMA["timeout"]
      unless retries.is_a?(Integer) && retries >= 0 && timeout_ms.is_a?(Numeric) && timeout_ms >= 0
        raise ArgumentError, "timeout_ms and retries must be non-negative"
      end
      seconds = timeout_ms.zero? ? nil : timeout_ms / 1000.0
      uri, request = prepare(op, args, headers)
      replayable = IDEMPOTENT.include?(op["method"]) || request.key?("Idempotency-Key")
      retries = 0 if !replayable || request.body_stream || op.dig("body", "encoding") == "multipart"
      Timeout.timeout(seconds, TransportError, "Request timed out") do
        catch(:complete) do
          (0..retries).each do |attempt|
            http = @http_factory ? @http_factory.call(uri) : Net::HTTP.new(uri.hostname, uri.port)
            http.use_ssl = uri.scheme == "https"
            http.max_retries = 0
            http.open_timeout = http.read_timeout = http.write_timeout = seconds
            delay = 0.1 * (2**[attempt, 6].min)
            started = false
            begin
              http.start do |session|
                session.request(request) do |response|
                  started = true
                  if attempt < retries && RETRY_STATUSES.include?(response.code.to_i)
                    delay = retry_after(response["Retry-After"]) || delay
                    break
                  end
                  # Leaving this block closes the connection even on a stream
                  # sentinel or when the caller stops consuming an Enumerator.
                  throw :complete, decode(op, response, &block)
                end
              end
            rescue *NETWORK_ERRORS
              if started || attempt == retries
                raise TransportError, "HTTP request failed", cause: nil
              end
            end
            raise TransportError, "Request timed out" if seconds && delay >= seconds
            sleep(delay)
          end
        end
      end
    end

    def retry_after(header)
      return nil unless header
      return header.to_i if header.match?(/\A[0-9]+\z/)

      [Time.httpdate(header) - Time.now, 0].max
    rescue ArgumentError
      nil
    end

    def prepare(op, args, headers)
      uri = URI.parse(@server)
      unless uri.is_a?(URI::HTTP) && uri.hostname && !uri.userinfo && !uri.query && !uri.fragment
        raise ArgumentError, "Set server_url to an HTTP(S) base URL"
      end
      path = op["path"].dup
      query, cookies = [], []
      defaults = @headers.dup
      defaults["Accept"] = op["accept"] if op["accept"]
      put = lambda do |where, name, value|
        case where
        when "path"
          raise ValidationError, "Invalid path segment" if %w[. ..].include?(value)
          path.gsub!("{#{name}}") { escape(value) }
        when "header" then defaults[name] = value
        when "query" then query << [name, value]
        when "cookie" then cookies << "#{escape(name)}=#{escape(value)}"
        end
      end
      op.fetch("params", []).each do |param|
        item = args.fetch(param["key"])
        next if item.equal?(UNSET)
        value = Codec.convert(item, param["type"], :write, param["name"])
        entries(param, value).each { |k, v| put.call(param["in"], k, v) }
      end
      authorize(op.fetch("security", []), put)
      defaults["Cookie"] = cookies.join("; ") unless cookies.empty?
      uri.path = uri.path.sub(%r{/+\z}, "") + path
      uri.query = URI.encode_www_form(query) unless query.empty?
      body = args["body"]
      body = {} if op["stream"] && (body.equal?(UNSET) || body.nil?)
      with_body = op["body"] && !body.equal?(UNSET)
      request = Net::HTTPGenericRequest.new(op["method"], !!with_body, op["method"] != "HEAD", uri, defaults)
      encode(request, op, body) if with_body
      headers.each { |k, v| request[k] = v }
      [uri, request]
    rescue URI::Error
      raise ArgumentError, "Invalid server URL or request path", cause: nil
    end

    def authorize(choices, put)
      choices.each do |group|
        next if group.empty?
        next unless group.all? { |c| c["in"] && (@credentials[c["id"]] || (group.one? && @api_key)) }
        group.each do |c|
          token = @credentials[c["id"]] || @api_key
          token = token.call if token.respond_to?(:call)
          raise ValidationError, "Missing credential #{c["id"]}" if token.to_s.empty?

          token = [token].pack("m0") if c["scheme"] == "Basic"
          token = "#{c["scheme"]} #{token}" if c["scheme"]
          put.call(c["in"], c["name"], token)
        end
        return
      end
      raise ValidationError, "Missing required credentials" unless choices.empty? || choices.include?([])
    end

    def escape(value)
      URI.encode_www_form_component(value).gsub("+", "%20").gsub("%7E", "~").gsub("*", "%2A")
    end

    def scalar(value)
      value.is_a?(String) ? value : JSON.generate(value)
    end

    def entries(param, value)
      name = param["name"]
      expand = param["explode"] && %w[query cookie].include?(param["in"])
      case value
      when Array
        return value.map { |v| [name, scalar(v)] } if expand
        sep = {"pipeDelimited" => "|", "spaceDelimited" => " "}.fetch(param["style"], ",")
        [[name, value.map { |v| scalar(v) }.join(sep)]]
      when Hash
        return value.map { |k, v| ["#{name}[#{k}]", scalar(v)] } if param["style"] == "deepObject"
        return value.map { |k, v| [k, scalar(v)] } if expand
        sep = param["explode"] ? "=" : ","
        [[name, value.map { |k, v| k + sep + scalar(v) }.join(",")]]
      else [[name, scalar(value)]]
      end
    end

    def encode(request, op, input)
      content = op["body"]
      rule = content["type"]
      value = Codec.convert(input, rule, :write, "body")
      value["stream"] = true if op["stream"]
      case content["encoding"]
      when "form"
        request.set_form_data(value.transform_values { |v| v.is_a?(Array) ? v.map { |e| scalar(e) } : scalar(v) })
      when "multipart"
        fields = SCHEMA["types"].dig(rule["kind"], "fields") || []
        files = fields.select { |f| (f["type"]["item"] || f["type"])["kind"] == "binary" }
        parts = value.flat_map do |k, values|
          (values.is_a?(Array) ? values : [values]).map do |v|
            if files.any? { |f| f["wire"] == k }
              file = v.is_a?(String) ? StringIO.new(v.b) : v
              [k, file, {filename: file.respond_to?(:path) ? File.basename(file.path) : k}]
            else
              [k, scalar(v)]
            end
          end
        end
        request.set_form(parts, "multipart/form-data")
      when "binary"
        if value.respond_to?(:read)
          request.body_stream = value
          request["Transfer-Encoding"] = "chunked"
        else
          request.body = value.b
        end
      when "text" then request.body = value.to_s
      else request.body = JSON.generate(value)
      end
      request["Content-Type"] = content["media"] unless content["encoding"] == "multipart"
    end

    def representation(choices, status)
      return nil unless choices
      return choices[status] if choices.key?(status)

      choices["#{status[0]}XX"] || choices["default"]
    end

    def decode(op, response, &block)
      status = response.code
      unless status.start_with?("2")
        body = +"".b
        response.read_body do |chunk|
          body << chunk.b.byteslice(0, 65_536 - body.bytesize)
          break if body.bytesize >= 65_536
        end
        content = representation(op["errors"], status)
        detail = begin
          deserialize(content, body) if content
        rescue ValidationError
          nil
        end
        raise APIError.new(status.to_i, response.to_hash, body, detail)
      end
      results = op["results"]
      unless results.empty? || results.key?(status) || results.key?("2XX")
        raise ValidationError, "Unexpected response status #{status}"
      end
      content = representation(results, status)
      return nil unless content
      return Streams.new(content).each(response, &block) if block

      deserialize(content, response.body)
    end

    def deserialize(content, body)
      raise ValidationError, "Missing response body" if body.nil?
      value = case content["encoding"]
              when "json" then JSON.parse(body)
              when "text" then body.dup.force_encoding(Encoding::UTF_8)
              else body
              end
      Codec.convert(value, content["type"], :read)
    rescue JSON::ParserError
      raise ValidationError, "Invalid response JSON", cause: nil
    end
  end
end
