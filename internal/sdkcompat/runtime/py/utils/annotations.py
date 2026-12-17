def get_discriminator(model, fieldname, key):
    if isinstance(model, dict):
        return model.get(fieldname, model.get(key))
    return getattr(model, key, None)
