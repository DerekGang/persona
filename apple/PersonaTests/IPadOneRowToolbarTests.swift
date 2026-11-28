import Testing
@testable import Persona

struct IPadOneRowToolbarTests {
    @Test func regularIPadSplitUsesTheSystemRow() {
        #expect(IPadOneRowToolbar.uses(isPad: true, isRegularWidth: true, isSplitDetail: true, tabBarAtTop: true))
    }

    @Test func compactWidthKeepsTheCustomBars() {
        #expect(!IPadOneRowToolbar.uses(isPad: true, isRegularWidth: false, isSplitDetail: true, tabBarAtTop: true))
    }

    @Test func phonesAndNonSplitPagesKeepTheirBars() {
        #expect(!IPadOneRowToolbar.uses(isPad: false, isRegularWidth: true, isSplitDetail: true, tabBarAtTop: true))
        #expect(!IPadOneRowToolbar.uses(isPad: true, isRegularWidth: true, isSplitDetail: false, tabBarAtTop: true))
        #expect(!IPadOneRowToolbar.uses(isPad: true, isRegularWidth: true, isSplitDetail: true, tabBarAtTop: false))
    }
}
