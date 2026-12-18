# frozen_string_literal: true

require "forms-sdk"
client = FormsSDK::Client.new(server_url: ENV.fetch("SDK_URL"), api_key: "optional")
body = {meta: {}, list: ["a"]}
def invalid
  yield
  raise "accepted invalid input"
rescue FormsSDK::ValidationError
end
[0, 3, 8].each { |n| invalid { client.forms.submit(attempts: n, body: body) } }
[[], ["1"], %w[a b c]].each do |items|
  invalid { client.forms.submit(attempts: 4, body: body.merge(list: items)) }
end
invalid { client.forms.submit(attempts: 4, body: body.merge(unexpected: true)) }
raise unless client.forms.submit(attempts: 4, body: body).nil?
