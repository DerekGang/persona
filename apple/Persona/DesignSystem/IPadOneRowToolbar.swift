import Foundation

/// iPadOS 26 puts the tab bar in a floating row at the top. A regular-width iPad's split detail can put its own
/// controls in system toolbar items, which iPadOS lays out beside that tab bar instead of adding a second row.
///
/// The same rule gates the sidebar's system toolbar head, so its first row stays on the detail column's line. Compact
/// widths, iPhones (including the open Duo) and older iPadOS versions keep the custom bars they had.
nonisolated enum IPadOneRowToolbar {
    static func uses(isPad: Bool, isRegularWidth: Bool, isSplitDetail: Bool,
                     tabBarAtTop: Bool = systemTabBarAtTop) -> Bool {
        isPad && isRegularWidth && isSplitDetail && tabBarAtTop
    }

    static var systemTabBarAtTop: Bool {
        if #available(iOS 26.0, *) { true } else { false }
    }
}
