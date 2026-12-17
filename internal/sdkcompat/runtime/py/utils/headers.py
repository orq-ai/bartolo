def get_response_headers(headers):
    return {key: headers.get_list(key) for key in headers}
