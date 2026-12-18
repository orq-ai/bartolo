"""Register custom hooks here. Bartolo only creates this file once."""

from .globalhook import GlobalHook


def init_hooks(hooks):
    hooks.register_before_request_hook(GlobalHook())
