import Testing
@testable import PrintBridge

@Suite struct DesignSystemTests {
    // MARK: temperature trend

    @Test func heatingWhenTargetAboveCurrentPlusTolerance() {
        #expect(TemperatureTrend(current: 100, target: 250) == .heating)
        #expect(TemperatureTrend(current: 100, target: 102.5) == .heating)
    }

    @Test func coolingWhenTargetBelowCurrentMinusTolerance() {
        #expect(TemperatureTrend(current: 200, target: 60) == .cooling)
        #expect(TemperatureTrend(current: 60, target: 57.5) == .cooling)
    }

    @Test func neutralWithinTolerance() {
        #expect(TemperatureTrend(current: 100, target: 102) == .neutral)
        #expect(TemperatureTrend(current: 100, target: 98) == .neutral)
        #expect(TemperatureTrend(current: 250, target: 250) == .neutral)
    }

    @Test func noTargetIsCoolingOnlyWhenHot() {
        #expect(TemperatureTrend(current: 180, target: nil) == .cooling)
        #expect(TemperatureTrend(current: 180, target: 0) == .cooling)
        #expect(TemperatureTrend(current: 24, target: nil) == .neutral)
        #expect(TemperatureTrend(nil) == .neutral)
    }

    // MARK: status roles

    @Test func severityMapsToRole() {
        #expect(StatusRole(severity: .fatal) == .error)
        #expect(StatusRole(severity: .serious) == .error)
        #expect(StatusRole(severity: .common) == .warning)
        #expect(StatusRole(severity: .unknown) == .warning)
        #expect(StatusRole(severity: .info) == .info)
    }

    @Test func jobStateMapsToRole() {
        #expect(StatusRole(jobState: .running) == .active)
        #expect(StatusRole(jobState: .preparing) == .active)
        #expect(StatusRole(jobState: .paused) == .warning)
        #expect(StatusRole(jobState: .failed) == .error)
        #expect(StatusRole(jobState: .finished) == .success)
        #expect(StatusRole(jobState: .idle) == .neutral)
        #expect(StatusRole(jobState: .other("X")) == .neutral)
    }

    @Test func unknownStatesNeverLookSuccessful() {
        #expect(StatusRole(severity: .unknown) != .success)
        #expect(StatusRole(jobState: .other("?")) != .success)
    }

    @Test func severityRankOrdersMostSevereFirst() {
        let order: [HMSMessage.Severity] = [.fatal, .serious, .common, .info, .unknown]
        #expect(order.map(\.rank) == [0, 1, 2, 3, 4])
    }

    // MARK: HMS code

    @Test func groupsCodeInFours() {
        #expect(HMSCodeFormat.grouped("0500030000020070") == "0500_0300_0002_0070")
        #expect(HMSCodeFormat.grouped("0500_0300_0002_0070") == "0500_0300_0002_0070")
        #expect(HMSCodeFormat.grouped("12345") == "1234_5")
        #expect(HMSCodeFormat.grouped("") == "")
    }

    // MARK: contrast

    @Test func contrastMathMatchesWCAG() {
        let black = RGB(hex: 0x000000), white = RGB(hex: 0xFFFFFF)
        #expect(abs(black.contrast(with: white) - 21) < 0.01)
        #expect(abs(white.contrast(with: white) - 1) < 0.01)
    }

    @Test(arguments: [false, true])
    func statusForegroundsReadAsTextOnSurfaceAndTint(dark: Bool) {
        for colors in [Palette.success, Palette.warning, Palette.error, Palette.info] {
            let fg = colors.foreground.rgb(dark: dark)
            #expect(fg.contrast(with: Palette.cardSurface.rgb(dark: dark)) >= 4.5)
            #expect(fg.contrast(with: colors.tint.rgb(dark: dark)) >= 4.5)
        }
    }

    @Test(arguments: [false, true])
    func lightOnIconReadsOnCardSurface(dark: Bool) {
        #expect(Palette.lightOn.rgb(dark: dark).contrast(with: Palette.cardSurface.rgb(dark: dark)) >= 4.5)
    }

    @Test func trendHasDirectionSymbolUnlessNeutral() {
        #expect(TemperatureTrend.heating.symbol == "arrow.up")
        #expect(TemperatureTrend.cooling.symbol == "arrow.down")
        #expect(TemperatureTrend.neutral.symbol == nil)
    }

    @Test func bannerRolesAreAnnounced() {
        #expect(StatusRole.error.spokenLevel == "Error")
        #expect(StatusRole.warning.spokenLevel == "Warning")
        #expect(StatusRole.info.spokenLevel == "Info")
        #expect(StatusRole.neutral.spokenLevel == nil)
    }

    @Test func onlyErrorRoleIsDestructive() {
        #expect(StatusRole.error.buttonRole == .destructive)
        for role in StatusRole.allCases where role != .error { #expect(role.buttonRole == nil) }
    }

    @Test func everyRoleHasASymbol() {
        for role in StatusRole.allCases { #expect(!role.symbol.isEmpty) }
    }
}
