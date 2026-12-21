# frozen_string_literal: true

require "json"

module BartoloSDK
  SCHEMA = JSON.parse(File.binread(File.join(__dir__, "schema.json")), freeze: true)
  UNSET = Object.new.freeze

  class Error < StandardError; end
  class ValidationError < Error; end
  class TransportError < Error; end

  class APIError < Error
    attr_reader :status, :headers, :body, :detail

    def initialize(status, headers, body, detail)
      @status, @headers, @body, @detail = status, headers, body, detail
      super("API returned HTTP #{status}")
    end
  end

  class Model
    def initialize(**attributes)
      kind = self.class.name.split("::").last
      Codec.object(attributes, SCHEMA.fetch("types").fetch(kind), :new, kind, self)
    end

    def to_h
      Codec.plain(@_wire)
    end

    def to_json(*args)
      to_h.to_json(*args)
    end

    def self.from_fields(values, fields, model = allocate)
      model.instance_variable_set(:@_wire, values)
      fields.each { |f| model.instance_variable_set("@#{f["name"]}", values[f["wire"]]) }
      model
    end
  end

  module Codec
    module_function

    def plain(value)
      case value
      when Model then value.to_h
      when Hash then value.transform_values { |v| plain(v) }
      when Array then value.map { |v| plain(v) }
      else value
      end
    end

    def invalid(path, message)
      raise ValidationError, "#{path}: #{message}"
    end

    # :write returns wire values. :read and :new construct model objects
    # from a response or keyword arguments, respectively.
    def convert(value, rule, mode, path = "$")
      return value unless rule
      kind = rule.fetch("kind")
      return nil if value.nil? && (rule["nullable"] || kind == "any")

      schema = SCHEMA["types"][kind]
      if schema
        if schema["fields"]
          klass = Models.const_get(kind, false)
          if value.is_a?(Model)
            invalid(path, "expected #{kind}") unless value.is_a?(klass)
            value = value.to_h
          end
          return object(value, schema, mode, path, mode == :write ? nil : klass.allocate)
        end
        if schema["enum"]
          return value if schema["enum"].include?(value)
          # Allow new enum members in responses while preserving the wire type.
          return convert(value, {"kind" => schema["base"]}, mode, path) if mode == :read

          invalid(path, "unknown #{kind} value")
        end
        if schema["variants"]
          return union(value, schema, mode, path)
        end
        return convert(value, schema.fetch("collection"), mode, path)
      end

      case kind
      when "string"
        invalid(path, "expected a string") unless value.is_a?(String)
        length(value, rule, path)
        if rule["pattern"]
          pattern = Regexp.new(rule["pattern"], timeout: 0.1)
          invalid(path, "pattern mismatch") unless pattern.match?(value)
        end
      when "binary"
        invalid(path, "expected bytes or an IO") unless value.is_a?(String) || value.respond_to?(:read)
      when "integer", "number"
        valid = value.is_a?(Integer) || (kind == "number" && value.is_a?(Float) && value.finite?)
        invalid(path, "expected #{kind}") unless valid
        number(value, rule, path)
      when "boolean"
        invalid(path, "expected a boolean") unless value == true || value == false
      when "array"
        invalid(path, "expected an array") unless value.is_a?(Array)
        length(value, rule, path)
        return value.each_with_index.map { |v, i| convert(v, rule["item"], mode, "#{path}[#{i}]") }
      when "map"
        invalid(path, "expected an object") unless value.is_a?(Hash)
        return value.to_h { |k, v| [k.to_s, convert(v, rule["item"], mode, "#{path}.#{k}")] }
      when "any"
        return plain(value)
      else
        invalid(path, "unknown type #{kind}")
      end
      value
    rescue RegexpError, Regexp::TimeoutError
      invalid(path, "invalid or timed-out schema pattern")
    end

    def length(value, rule, path)
      invalid(path, "too short") if rule["minLength"] && value.length < rule["minLength"]
      invalid(path, "too long") if rule["maxLength"] && value.length > rule["maxLength"]
    end

    def number(value, rule, path)
      if (min = rule["min"]) && (value < min || (rule["exclusiveMin"] && value == min))
        invalid(path, "below minimum")
      end
      if (max = rule["max"]) && (value > max || (rule["exclusiveMax"] && value == max))
        invalid(path, "above maximum")
      end
      if (step = rule["multipleOf"]) && step.positive?
        ratio = value.fdiv(step)
        valid = ratio.finite? && (ratio - ratio.round).abs <= Float::EPSILON * [1, ratio.abs].max
        invalid(path, "not a multiple of #{step}") unless valid
      end
    end

    def object(value, schema, mode, path, model)
      invalid(path, "expected an object") unless value.is_a?(Hash)
      fields = schema.fetch("fields")
      # Keyword symbols use SDK names. JSON and Model#to_h use wire names.
      # For example, api-key and api_key must survive a model round trip.
      aliases = fields.to_h { |f| [f["name"], f["wire"]] }
      wires = fields.to_h { |f| [f["wire"], f] }
      values = {}
      value.each do |key, item|
        wire = key.to_s
        if mode != :read && (key.is_a?(Symbol) || !wires.key?(wire))
          wire = aliases.fetch(wire, wire)
        end
        invalid("#{path}.#{key}", "duplicate field") if values.key?(wire)
        if (field = wires[wire])
          next if mode == :read ? field["writeOnly"] : field["readOnly"]
          rule = field["type"]
        else
          invalid("#{path}.#{key}", "unexpected field") if schema["closed"]
          rule = schema["extra"]
        end
        values[wire] = convert(item, rule, mode, "#{path}.#{key}")
      end
      fields.each do |f|
        next if mode == :read ? f["writeOnly"] : f["readOnly"]
        invalid("#{path}.#{f["wire"]}", "required") if f["required"] && !values.key?(f["wire"])
      end
      model ? model.class.from_fields(values, fields, model) : values
    end

    def union(value, schema, mode, path)
      raw = value.is_a?(Model) ? value.to_h : value
      invalid(path, "unexpected null") if value.nil?
      if (property = schema["property"]) && (!schema["tags"].empty? || schema["tagPatterns"])
        data = raw.is_a?(Hash) ? raw.transform_keys(&:to_s) : {}
        key = data[property]
        if !data.key?(property) && mode != :read
          schema["variants"].each do |variant|
            field = SCHEMA["types"].dig(variant["kind"], "fields")&.find { |f| f["wire"] == property }
            next unless field && data.key?(field["name"])
            key = data[field["name"]]
            break
          end
        end
        selected = schema["tags"][key.to_s] unless key.nil?
        if !selected && key.is_a?(String)
          selected = schema["tagPatterns"]&.find do |entry|
            Regexp.new(entry["pattern"], timeout: 0.1).match?(key)
          end&.fetch("rule")
        end
        return convert(value, selected, mode, path) if selected
        return raw if mode == :read

        invalid(path, "missing or unknown discriminator")
      end
      candidates = schema["variants"].filter_map do |rule|
        begin
          candidate = convert(value, rule, mode, path)
          [candidate]
        rescue ValidationError
          nil
        end
      end
      # Keep false and nil alternatives, which filter_map would otherwise drop.
      return candidates.first.first if candidates.length == 1
      invalid(path, "ambiguous oneOf") if schema["oneOf"] && mode != :read && candidates.length > 1
      return raw if mode == :read || candidates.any?

      invalid(path, "no matching variant")
    end
  end
end
