"""Add routes without editing any of the published operations or components."""

from pathlib import Path

src = Path("openapi.yaml").read_text()
ops = []
for group, name in (
    ("agents", "status"),
    ("agents.responses", "status"),
    ("agents.revisions", "get"),
    ("history", "get"),
):
    ops.append(f"""  /v2/{group}/{name}:
    get:
      operationId: {group}_{name}
      x-sdk-group: {group}
      x-sdk-name: {name}
      parameters:
        - {{name: filter_string, in: query, required: true, schema: {{type: string}}}}
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                type: object
                required: [is_ready]
                properties:
                  is_ready: {{type: boolean}}
""")
    if group == "agents":
        ops.append("""            text/event-stream:
              x-sdk-sse-sentinel: "[DONE]"
              schema:
                type: object
                required: [event, data, id, retry]
                properties:
                  event: {type: string}
                  id: {type: string}
                  retry: {type: integer}
                  data:
                    type: object
                    required: [is_ready]
                    properties:
                      is_ready: {type: boolean}
""")
Path("extended.yaml").write_text(src.replace("\npaths:\n", "\npaths:\n" + "".join(ops), 1))
