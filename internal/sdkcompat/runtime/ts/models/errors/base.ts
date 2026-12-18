export class ClientNameXXError extends Error {
  readonly statusCode: number;
  readonly body: string;
  readonly headers: Headers;
  readonly contentType: string;
  readonly rawResponse: Response;

  constructor(message: string, httpMeta: { response: Response; request: Request; body: string }) {
    super(message);
    this.name = new.target.name;
    this.rawResponse = httpMeta.response;
    this.statusCode = this.rawResponse.status;
    this.headers = this.rawResponse.headers;
    this.contentType = this.headers.get("content-type") ?? "";
    this.body = httpMeta.body;
  }
}
