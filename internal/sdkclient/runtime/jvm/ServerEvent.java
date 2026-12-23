/** The event ID persists until a subsequent id field resets it. */
public record ServerEvent<T>(T data, String event, String id, Long retryMs) {}
