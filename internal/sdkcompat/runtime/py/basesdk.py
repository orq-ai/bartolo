class BaseSDK:
    def __init__(self, sdk_config, parent_ref=None):
        self.sdk_configuration = sdk_config
        self.parent_ref = parent_ref

    def _get_url(self, server_url=None, url_params=None):
        return server_url or self.sdk_configuration.get_server_details()[0]
