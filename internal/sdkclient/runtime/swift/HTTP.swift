import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

enum HTTPPart {
    case response(HTTPURLResponse)
    case bytes(Data)
}

// A shared session retains connection pooling. Each task has its own byte
// stream. URLSession.bytes(for:) is unavailable on some FoundationNetworking
// implementations, so keep the delegate path identical on Apple and Linux.
final class SessionDelegate: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    private let lock = NSLock()
    private var streams: [Int: AsyncThrowingStream<HTTPPart, Error>.Continuation] = [:]

    func parts(for task: URLSessionDataTask) -> AsyncThrowingStream<HTTPPart, Error> {
        AsyncThrowingStream { stream in
            lock.lock()
            streams[task.taskIdentifier] = stream
            lock.unlock()
            stream.onTermination = { _ in task.cancel() }
            task.resume()
        }
    }

    private func channel(_ task: URLSessionTask) -> AsyncThrowingStream<HTTPPart, Error>.Continuation? {
        lock.lock()
        defer { lock.unlock() }
        return streams[task.taskIdentifier]
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse,
                    completionHandler: @escaping @Sendable (URLSession.ResponseDisposition) -> Void) {
        guard let http = response as? HTTPURLResponse else { completionHandler(.cancel); return }
        channel(dataTask)?.yield(.response(http))
        completionHandler(.allow)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        channel(dataTask)?.yield(.bytes(data))
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        lock.lock()
        let stream = streams.removeValue(forKey: task.taskIdentifier)
        lock.unlock()
        stream?.finish(throwing: error)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}
