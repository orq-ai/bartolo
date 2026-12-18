"""Application hook. Bartolo only creates this file once."""

from .types import BeforeRequestHook


class GlobalHook(BeforeRequestHook):
    def before_request(self, hook_ctx, request):
        return request
