/// Extracts event payloads from a server-sent event stream, line by line.
/// The bridge sends one `data:` line per event, and `URLSession`'s line sequence
/// drops the blank separator lines, so each data line is dispatched on its own.
nonisolated struct SSEParser {
    func payload(fromLine line: String) -> String? {
        guard line.hasPrefix("data:") else { return nil } // comments (": ping"), event names
        let value = line.dropFirst("data:".count)
        return String(value.first == " " ? value.dropFirst() : value)
    }
}
