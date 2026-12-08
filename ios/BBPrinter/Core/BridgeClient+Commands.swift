import Foundation

nonisolated extension BridgeClient {
    func send(_ action: some BridgeAction) async throws {
        try await send(json: action.envelope, to: "api/v1/commands")
    }

    func send(_ command: PrinterCommand) async throws {
        try await send(command.action)
    }
}
