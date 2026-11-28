import Testing
@testable import Persona

/// The routed-task chip's dismiss control must keep a full finger-sized hit target (#18013).
struct RouteChipTests {
    @Test @MainActor func closeButtonKeepsAtLeastA44PointTarget() {
        #expect(RouteChip.closeTapTarget >= 44)
    }
}
