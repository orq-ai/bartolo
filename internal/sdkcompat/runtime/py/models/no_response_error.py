class NoResponseError(Exception):
    message: str

    def __init__(self, message):
        super().__init__(message)
        self.message = message
