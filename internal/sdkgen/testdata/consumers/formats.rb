# frozen_string_literal: true

require "formats-sdk"
client = FormatsSDK::Client.new(
  server_url: ENV.fetch("SDK_URL"),
  credentials: {project: "project", token: "token", session: "session", basic: "user:pass"}
)
basic = FormatsSDK::Client.new(
  server_url: ENV.fetch("SDK_URL"), credentials: {project: "incomplete", basic: "user:pass"}
)
raise unless basic.private.nil?
raise unless client.save(body: "file\0data".b) == "ok"
raise unless client.save_text(body: "café") == "ok"
job = client.legacy.submit(
  id: "a/b", id2: 7, id3: "header", stage: "blue", parts: %w[a b],
  filter: {part: 42}, body: {name: "demo", silent: false}
)
raise unless job.api_key == "a" && job.api_key2 == "b" && job.job_kind == "batch"
fields = {id: "ok", api_key: "a", api_key2: "b", job_kind: "batch"}
raise unless FormatsSDK::Models::Job.new(**fields).to_h == job.to_h
raise unless FormatsSDK::Models::Job.new(**job.to_h).to_h == job.to_h
raise unless FormatsSDK::Models::Job.new(id: "ok", "api_key" => "b").api_key2 == "b"
pages = client.search_pages.to_a
raise unless pages.size == 1 && pages.first.next_cursor.nil?
request = FormatsSDK::Models::WatchRequest.new(stream: false, channel: "logs")
raise unless client.watch_stream(body: request).first.data.id == "stream"
raise unless client.watch(body: request).id == "snapshot"
frame = client.frames_stream.first
raise unless frame.id == "x" && frame.data.id == "job"
raise unless client.payloads_stream.first.data.data.id == "nested"
