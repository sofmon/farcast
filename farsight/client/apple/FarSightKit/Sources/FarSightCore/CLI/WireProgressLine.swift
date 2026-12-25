import Foundation

// A line `farcast` writes on stderr under `--events`, schema 1: a mirror of
// Go's eventLine (farsight/cli/internal/cli/events.go), by the rules of
// WireDocuments.swift. Mapped by `CLIDocuments.progress`.

/// What tells one of these lines from any other text, whatever its schema.
struct WireProgressHead: Decodable {
    let schema: Int
    let kind: String
}

/// `eventLine`: an event has `phase` and `state`, a warning `code`.
struct WireProgressLine: Decodable {
    let kind: String
    let command: String
    let at: Date
    let phase: String?
    let state: String?
    let code: String?
    let part: String?
    let attempt: Int?
    let retryInSeconds: Int?
    let until: Date?
    let instance: String?
    let role: String?
    let entry: String?
    let left: String?

    enum CodingKeys: String, CodingKey {
        case kind, command, at, phase, state, code, part, attempt, until, instance, role, entry, left
        case retryInSeconds = "retry_in_s"
    }
}
