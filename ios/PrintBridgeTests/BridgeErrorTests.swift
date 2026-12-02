import Foundation
import Testing
@testable import PrintBridge

@Suite struct BridgeErrorTests {
    @Test(arguments: [
        (401, #"{"error":"unauthorized","code":"unauthorized"}"#, BridgeError.unauthorized),
        (403, "<html>Forbidden</html>", .accessDenied),
        (403, #"{"error":"login required","code":"login_required","reason":"missing"}"#, .loginRequired),
        (403, #"{"error":"login required","code":"login_required","reason":"store_unavailable"}"#, .loginRequired),
        (403, #"{"error":"this device was revoked","code":"device_revoked"}"#, .deviceRevoked),
        (401, #"{"error":"invalid credentials","code":"invalid_credentials"}"#, .invalidCredentials),
        (429, #"{"error":"too many failed attempts","code":"locked"}"#, .locked(retryAfter: nil)),
        (503, #"{"error":"sso is not available","code":"sso_unavailable"}"#, .ssoUnavailable),
        (403, #"{"error":"sso login denied","code":"sso_denied"}"#, .ssoDenied),
        (403, #"{"error":"some other thing"}"#, .server(status: 403, message: "some other thing")),
        (409, #"{"error":"no printer configured","code":"not_configured"}"#, .notConfigured),
        (409, #"{"error":"no printer configured"}"#, .notConfigured),
        (409, #"{"error":"file exists","code":"conflict"}"#, .conflict),
        (412, #"{"error":"precondition failed: printer_busy","code":"precondition_failed","reason":"printer_busy"}"#,
         .preconditionFailed(code: "printer_busy", message: "precondition failed: printer_busy")),
        (412, #"{"error":"not now","code":"precondition_failed"}"#, .preconditionFailed(code: "precondition_failed", message: "not now")),
        (404, #"{"error":"no such file","code":"not_found"}"#, .notFound),
        (413, #"{"error":"file too large","code":"too_large"}"#, .tooLarge),
        (429, #"{"error":"too many commands","code":"rate_limited"}"#, .tooManyRequests),
        (400, #"{"error":"invalid action: \"x\"","code":"invalid_action"}"#, .server(status: 400, message: #"invalid action: "x""#)),
        (502, #"{"error":"printer did not accept the command","code":"printer_unavailable"}"#,
         .server(status: 502, message: "printer did not accept the command")),
    ])
    func `maps status and code`(status: Int, body: String, expected: BridgeError) {
        #expect(BridgeError.from(status: status, body: Data(body.utf8)) == expected)
    }

    @Test func `locked keeps the Retry-After seconds`() {
        let body = Data(#"{"error":"x","code":"locked"}"#.utf8)
        #expect(BridgeError.from(status: 429, body: body, retryAfter: 900) == .locked(retryAfter: 900))
        #expect(BridgeError.locked(retryAfter: 900).errorDescription?.contains("15 minutes") == true)
        #expect(BridgeError.locked(retryAfter: 30).errorDescription?.contains("in a minute") == true)
    }

    @Test func `only login_required and device_revoked demand a new login`() {
        #expect(BridgeError.loginRequired.requiresLogin && BridgeError.deviceRevoked.requiresLogin)
        #expect(!BridgeError.invalidCredentials.requiresLogin && !BridgeError.accessDenied.requiresLogin)
        #expect(!BridgeError.locked(retryAfter: 5).requiresLogin)
    }

    @Test func `every case has a Dutch description`() {
        let cases: [BridgeError] = [.accessDenied, .unauthorized, .loginRequired, .deviceRevoked, .invalidCredentials,
                                    .locked(retryAfter: 90), .locked(retryAfter: nil), .ssoUnavailable, .ssoDenied, .notConfigured, .tooManyRequests,
                                    .invalidResponse, .preconditionFailed(code: "printer_busy", message: "x"),
                                    .conflict, .tooLarge, .notFound, .server(status: 500, message: "x")]
        for error in cases {
            #expect(error.errorDescription?.isEmpty == false)
        }
    }
}
