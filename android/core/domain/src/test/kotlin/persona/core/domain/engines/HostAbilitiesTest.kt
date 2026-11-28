package persona.core.domain.engines

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.domain.sort.SessionRename
import persona.core.domain.sort.canClose
import persona.core.domain.sort.canRename

class HostAbilitiesTest {
    private fun host(kind: String, abilities: PaneAbilities? = null) =
        PaneHost(kind = kind, newTab = true, abilities = abilities)

    @Test fun legacyFallbackMatchesTheOldClientBehavior() {
        assertEquals(HostAbilities.ALL, HostAbilities.fallback(null))
        assertEquals(HostAbilities.ALL, HostAbilities.fallback(""))
        assertEquals(HostAbilities.ALL, HostAbilities.fallback("herdr"))
        assertEquals(
            HostAbilities(rename = true, closePane = true, git = true),
            HostAbilities.fallback("orca"),
        )
        assertEquals(HostAbilities(rename = true), HostAbilities.fallback("tern"))
        assertEquals(HostAbilities(rename = true), HostAbilities.fallback("rex"))
        for (kind in listOf("herdr-core", "botmux", "paseo", "future")) {
            assertEquals("fallback for $kind", HostAbilities.NONE, HostAbilities.fallback(kind))
        }
        assertEquals(HostAbilities.fallback("orca"), HostAbilities.of(host("orca")))
    }

    @Test fun reportedAbilitiesWinInBothDirections() {
        assertEquals(
            HostAbilities(rename = true, split = true, closeTab = true),
            HostAbilities.of(host("orca", PaneAbilities(rename = true, split = true, closeTab = true))),
        )
        assertEquals(HostAbilities.NONE, HostAbilities.of(host("herdr", PaneAbilities())))
        assertEquals(
            HostAbilities.ALL,
            HostAbilities.of(host("herdr-core", PaneAbilities(
                rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = true))),
        )
        assertEquals(HostAbilities.NONE, HostAbilities.of(host("future")))
    }

    @Test fun snapshotIsImmutableAndDropsHostsNoLongerListed() {
        val empty = HostAbilitiesSnapshot.EMPTY
        val one = empty.remember(
            "m1",
            PanesResponse(listOf(
                host("herdr", PaneAbilities(closePane = false)),
                host("herdr-core", PaneAbilities(rename = true, closePane = true)),
            )),
        )
        val two = one.remember("m2", PanesResponse(listOf(host("orca", PaneAbilities(rename = false)))))

        assertEquals(HostAbilities.NONE, one.forHost("m1", "herdr"))
        assertEquals(HostAbilities(rename = true, closePane = true), one.forHost("m1", "herdr-core"))
        assertEquals(HostAbilities.fallback("orca"), empty.forHost("m2", "orca"))
        assertFalse(two.forHost("m2", "orca").rename)
        assertEquals("the first snapshot did not mutate", HostAbilities.NONE, one.forHost("m1", "herdr"))

        val withoutCore = two.remember("m1", PanesResponse(listOf(host("herdr", PaneAbilities(closePane = true)))))
        assertEquals(HostAbilities(closePane = true), withoutCore.forHost("m1", "herdr"))
        assertEquals("an unlisted host returns to its legacy fallback", HostAbilities.NONE,
            withoutCore.forHost("m1", "herdr-core"))
        assertEquals(HostAbilities(rename = true, closePane = true), one.forHost("m1", "herdr-core"))
        assertEquals(HostAbilities.ALL, withoutCore.clear("m1").forHost("m1", "herdr"))
    }

    @Test fun everySessionActionFollowsTheResolvedHost() {
        val herdr = Session("m1", "s1", paneId = "w1:p1", workspaceId = "w1", spaceId = "w1", slotId = "t1",
            spaceKind = "herdr")
        val orca = Session("m1", "s2", paneId = "orca:p1", workspaceId = "o1", spaceId = "o1", slotId = "t2",
            spaceKind = "orca")
        val herdrCore = Session("m1", "s3", paneId = "herdr-core:t1", workspaceId = "hc1", spaceId = "hc1",
            slotId = "t3", spaceKind = "herdr-core")
        val tern = Session("m1", "s4", paneId = "tern:1", workspaceId = "tr1", spaceId = "tr1", slotId = "t4",
            spaceKind = "tern")
        val paseo = Session("m1", "s5", sourceKind = "runtime", spaceKind = "paseo", spaceId = "p1",
            capabilities = SessionCapabilities(read = true, send = true, close = true, rename = true))

        assertTrue(herdr.canRenameWith() && herdr.canRenameTab() && herdr.canRenameSpace() && herdr.canCloseWith() &&
            herdr.canSplitWith() && herdr.canCloseTabWith() && herdr.canGitWith() && herdr.canRunHereWith())
        assertTrue(orca.canRenameWith() && orca.canRenameTab() && orca.canRenameSpace() && orca.canCloseWith() &&
            orca.canGitWith())
        assertFalse(orca.canSplitWith() || orca.canCloseTabWith() || orca.canRunHereWith())
        assertTrue(tern.canRenameWith() && tern.canRenameTab() && tern.canRenameSpace())
        assertFalse(tern.canCloseWith() || tern.canSplitWith() || tern.canCloseTabWith() || tern.canGitWith())
        assertFalse(herdrCore.canRenameWith() || herdrCore.canRenameTab() || herdrCore.canRenameSpace() ||
            herdrCore.canCloseWith() || herdrCore.canGitWith())
        assertTrue(paseo.canRenameWith() && paseo.canRenameSpace() && paseo.canCloseWith())
        assertFalse(paseo.canRenameTab())

        val reported = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(
                host("herdr", PaneAbilities()),
                host("orca", PaneAbilities(
                    rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = true)),
                host("herdr-core", PaneAbilities(
                    rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = false)),
            )),
        )
        assertFalse(herdr.canRenameWith(reported) || herdr.canRenameTab(reported) || herdr.canRenameSpace(reported) ||
            herdr.canCloseWith(reported) || herdr.canSplitWith(reported) || herdr.canCloseTabWith(reported) ||
            herdr.canGitWith(reported) || herdr.canRunHereWith(reported))
        assertTrue(orca.canRenameWith(reported) && orca.canRenameTab(reported) && orca.canRenameSpace(reported) &&
            orca.canCloseWith(reported) && orca.canSplitWith(reported) && orca.canCloseTabWith(reported) &&
            orca.canGitWith(reported) && orca.canRunHereWith(reported))
        assertTrue(herdrCore.canRenameWith(reported) && herdrCore.canRenameTab(reported) &&
            herdrCore.canRenameSpace(reported) && herdrCore.canCloseWith(reported) && herdrCore.canSplitWith(reported) &&
            herdrCore.canCloseTabWith(reported) && herdrCore.canGitWith(reported))
        assertFalse(herdrCore.canRunHereWith(reported))

        val nodeRefuses = herdr.copy(capabilities = SessionCapabilities(rename = false, close = false))
        assertFalse(nodeRefuses.canRenameWith(reported))
        assertFalse(nodeRefuses.canCloseWith(reported))

        assertEquals(SessionRename(title = "New"), SessionRename.changes(herdrCore, "New", "Tab", canRenameTab = false))
        assertEquals(SessionRename(title = "New", tabName = "Tab"),
            SessionRename.changes(herdrCore.copy(paneId = "herdr-core:t1"), "New", "Tab", canRenameTab = true))
    }

    @Test fun legacyConveniencePredicatesUseTheFallbackNotAllActions() {
        assertTrue(Session("m", "h", paneId = "w1:p1").canClose)
        assertTrue(Session("m", "h", paneId = "w1:p1").canRename)
        assertFalse(Session("m", "c", paneId = "herdr-core:t1").canClose)
        assertFalse(Session("m", "c", paneId = "herdr-core:t1").canRename)
        assertFalse(Session("m", "t", paneId = "tern:1").canClose)
        assertTrue(Session("m", "t", paneId = "tern:1").canRename)
    }

    @Test fun orcaNativeChatUsesOrcaRenameLikeTheWeb() {
        val chat = Session("m1", "chat", sourceKind = "runtime", spaceKind = "orca",
            spaceId = "repo::/app", spaceName = "app")

        assertTrue(chat.orcaChatRenamesSpace())
        assertTrue(chat.canRenameSpace())

        val noRename = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(host("orca", PaneAbilities(rename = false, git = true)))),
        )
        assertFalse(chat.orcaChatRenamesSpace(noRename))
        assertFalse(chat.canRenameSpace(noRename))
        assertFalse("the Orca chat override does not follow a stale host field",
            chat.copy(host = "herdr").canRenameSpace(noRename))
        val rename = noRename.remember(
            "m1",
            PanesResponse(listOf(host("orca", PaneAbilities(rename = true)))),
        )
        assertTrue(chat.copy(host = "herdr").canRenameSpace(rename))

        assertFalse(chat.copy(spaceKind = "paseo").orcaChatRenamesSpace())
        assertFalse(chat.copy(spaceId = null).orcaChatRenamesSpace())
        assertFalse(chat.copy(sourceKind = null).orcaChatRenamesSpace())
    }
}
