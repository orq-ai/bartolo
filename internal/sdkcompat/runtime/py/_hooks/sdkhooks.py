from .registration import init_hooks
from .types import BeforeRequestContext, AfterSuccessContext, AfterErrorContext


class SDKHooks:
    def __init__(self):
        self._init = []
        self._before = []
        self._after = []
        self._error = []
        init_hooks(self)

    def register_sdk_init_hook(self, hook):
        self._init.append(hook)

    def register_before_request_hook(self, hook):
        self._before.append(hook)

    def register_after_success_hook(self, hook):
        self._after.append(hook)

    def register_after_error_hook(self, hook):
        self._error.append(hook)

    def sdk_init(self, base_url, client):
        for hook in self._init:
            base_url, client = hook.sdk_init(base_url, client)
        return base_url, client

    def before_request(self, context, request):
        for hook in self._before:
            request = hook.before_request(BeforeRequestContext(context), request)
            if isinstance(request, Exception):
                raise request
        return request

    def after_success(self, context, response):
        for hook in self._after:
            response = hook.after_success(AfterSuccessContext(context), response)
            if isinstance(response, Exception):
                raise response
        return response

    def after_error(self, context, response, error):
        for hook in self._error:
            response, error = hook.after_error(AfterErrorContext(context), response, error)
        return response, error
