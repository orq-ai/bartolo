from .clientnamexxerror import ClientNameXXError


class ResponseValidationError(ClientNameXXError):
    def __init__(self, message, raw_response, cause, body=None):
        super().__init__(f"{message}: {cause}", raw_response, body)
        self.__cause__ = cause

    @property
    def cause(self):
        return self.__cause__
