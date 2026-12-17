from importlib import import_module


def dynamic_import(package, modname, retries=3):
    return import_module(modname, package)


def lazy_getattr(attr_name, *, package, dynamic_imports, sub_packages=None):
    if attr_name in (sub_packages or ()):
        return import_module("." + attr_name, package)
    if attr_name not in dynamic_imports:
        raise AttributeError(attr_name)
    module = dynamic_imports[attr_name]
    if isinstance(module, tuple):
        module, attr_name = module
    return getattr(dynamic_import(package, module), attr_name)


def lazy_dir(*, dynamic_imports, sub_packages=None):
    return sorted(set(dynamic_imports) | set(sub_packages or ()))
