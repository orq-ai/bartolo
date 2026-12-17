import { ClientNameXXError } from "./clientnamexxerror.js";
export class APIError extends ClientNameXXError {
  constructor(message: string, httpMeta: { response: Response; request: Request; body: string }) {
    super(message, httpMeta);
  }
}
