"""Exercise new routes, nested models and validators using only the original naming profiles."""

import json

from pathlib import Path

src = Path("openapi.yaml").read_text()
native_ops, extra_ops = [], []
for group, name in (
    ("agents", "status"),
    ("agents.responses", "status"),
    ("agents.revisions", "get"),
    ("history", "get"),
):
    ops = extra_ops if group in ("agents", "agents.revisions") else native_ops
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
marker = '    InvokeDeploymentRequest:\n      type: "object"\n      properties:\n'
assert src.count(marker) == 1
options = """    DeliveryOptions:
      type: object
      required: [client_tag, attemptCount, mode]
      properties:
        client_tag: {type: string, minLength: 3, maxLength: 8, pattern: '^[a-z]+$'}
        attemptCount: {type: integer, minimum: 2, maximum: 8, multipleOf: 2}
        mode: {type: string, enum: [normal, fast]}
        supported: {$ref: "#/components/schemas/CapabilitiesResponse"}
        labels: {type: array, items: {type: string}, minItems: 1, maxItems: 2}
"""
src = src.replace(
    marker, options + marker + '        delivery_options: {$ref: "#/components/schemas/DeliveryOptions"}\n'
)
before, invoke = src.split("\n  /v2/deployments/invoke:\n", 1)
props = "                properties:\n"
invoke = invoke.replace(
    props, props + '                  delivery_receipt: {$ref: "#/components/schemas/DeliveryOptions"}\n', 1
)
src = before + "\n  /v2/deployments/invoke:\n" + invoke
extended = src.replace("\npaths:\n", "\npaths:\n" + "".join(native_ops), 1)
Path("extra.yaml").write_text("paths:\n" + "".join(extra_ops))
Path("extended.yaml").write_text(extended)

# Change the HTTP layout on a published method in a second revision.
# Existing calls still pass options in the same position.
marker = '      operationId: "RetrieveAgentRequest"\n'
assert extended.count(marker) == 1
before, retrieve = extended.split(marker)
retrieve = retrieve.replace(
    "      parameters:\n",
    """      parameters:
        - name: extra_fields
          in: query
          explode: false
          schema: {type: array, items: {type: string}}
""",
    1,
).replace(
    "      responses:\n",
    """      responses:
        "422":
          description: Unsupported fields
          content:
            application/json:
              schema:
                type: object
                required: [detail]
                properties:
                  detail: {type: string}
""",
    1,
)
expanded = before + marker + retrieve
# Add the first query parameter to a method with no request and to one
# whose public request used to be just a JSON body.
for operation in ("PIICapabilities", "DeploymentInvoke"):
    marker = f'      operationId: "{operation}"\n'
    assert expanded.count(marker) == 1
    expanded = expanded.replace(
        marker,
        marker
        + """      parameters:
        - name: dry_run
          in: query
          schema: {type: boolean}
""",
        1,
    )
Path("expanded.yaml").write_text(expanded)

config = Path(".bartolo.json")
data = json.loads(config.read_text())
data["sdk"]["extra_spec"] = "extra.yaml"
for lang in ("typescript", "python"):
    data["sdk"]["languages"][lang]["strict_validation"] = True
config.write_text(json.dumps(data))
