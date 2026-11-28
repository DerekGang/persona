package persona.feature.terminal

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.domain.engines.HostAbilities

class TerminalPanesHostAbilitiesTest {
    private fun response(
        kind: String,
        abilities: PaneAbilities? = null,
        worktree: Boolean = false,
        finished: Boolean = false,
    ) = PanesResponse(listOf(
        PaneHost(
            kind = kind,
            newTab = true,
            worktree = worktree,
            abilities = abilities,
            workspaces = listOf(PaneSpace("w1", "app")),
            tabs = listOf(PaneTab("t1", "w1", "main")),
            panes = listOf(
                PaneItem(
                    pane = if (finished) "w1:p2" else "w1:p1",
                    terminal = if (finished) "pane:w1:p2" else "pane:w1:p1",
                    tabId = "t1",
                    workspaceId = "w1",
                    foreground = "zsh",
                    agentSession = "finished-session".takeIf { finished },
                ),
                PaneItem("w1:p3", terminal = "pane:w1:p3", tabId = "t1", workspaceId = "w1",
                    agent = "claude", status = "idle", sessionId = "s1"),
            ),
        ),
    ))

    @Test fun terminalTreeResolvesLegacyFallbackAndReportedOverrides() {
        val legacyOrca = terminalTree("m1", response("orca", worktree = true)).single()
        assertEquals(HostAbilities.fallback("orca"), legacyOrca.abilities)
        assertTrue(legacyOrca.canRename && legacyOrca.canGit && legacyOrca.canWorktree)
        assertTrue(legacyOrca.tabs.single().canRename)
        assertFalse(legacyOrca.tabs.single().canClose)
        val legacyShell = legacyOrca.tabs.single().panes.first { it.pane == "w1:p1" }
        assertTrue(legacyShell.canClose && legacyShell.canGit)
        assertFalse(legacyShell.canSplit || legacyShell.canRunHere)
        assertFalse(legacyOrca.tabs.single().panes.first { it.pane == "w1:p3" }.canClose)

        val restrictedHerdr = terminalTree(
            "m1",
            response("herdr", PaneAbilities()),
        ).single()
        assertEquals(HostAbilities.NONE, restrictedHerdr.abilities)
        assertFalse(restrictedHerdr.canRename || restrictedHerdr.canGit)
        assertFalse(restrictedHerdr.tabs.single().canRename || restrictedHerdr.tabs.single().canClose)
        assertFalse(restrictedHerdr.tabs.single().panes.any {
            it.canClose || it.canSplit || it.canGit || it.canRunHere
        })

        val modernOrca = terminalTree(
            "m1",
            response("orca", PaneAbilities(
                rename = true,
                closePane = true,
                split = true,
                closeTab = true,
                git = true,
                runHere = true,
            )),
        ).single()
        assertTrue(modernOrca.tabs.single().canClose)
        val modernShell = modernOrca.tabs.single().panes.first { it.pane == "w1:p1" }
        assertTrue(modernShell.canClose && modernShell.canSplit && modernShell.canGit && modernShell.canRunHere)

        for (kind in listOf("herdr-core", "tern", "rex", "botmux")) {
            val space = terminalTree("m1", response(kind)).single()
            assertFalse("$kind must not inherit another host's close ability",
                space.tabs.single().panes.first { it.pane == "w1:p1" }.canClose)
        }

        val future = terminalTree(
            "m1",
            response("future", PaneAbilities(closePane = true, split = true, closeTab = true, runHere = true)),
        ).single()
        assertTrue(future.tabs.single().canClose)
        assertTrue(future.tabs.single().panes.first { it.pane == "w1:p1" }.canClose)
        assertFalse(future.canRename || future.canGit)
    }

    @Test fun finishedCleanupRequiresAHostThatCanClosePanes() {
        assertTrue(hasFinished(response("herdr", finished = true)))
        assertTrue(hasFinished(response("orca", finished = true)))
        assertTrue(hasFinished(response("future", PaneAbilities(closePane = true), finished = true)))
        assertFalse(hasFinished(response("herdr", PaneAbilities(closePane = false), finished = true)))
        assertFalse(hasFinished(response("herdr-core", finished = true)))
        assertFalse(hasFinished(response("botmux", finished = true)))
        assertFalse(hasFinished(null))
    }

    @Test fun agentRowsRemainUncloseableEvenWhenTheirHostClosesPanes() {
        val tree = terminalTree("m1", response("herdr"))
        val agent = tree.single().tabs.single().panes.first { it.pane == "w1:p3" }
        assertEquals(TermPaneKind.Agent, agent.kind)
        assertFalse(agent.canClose)
        assertFalse(agent.canRunHere)
    }
}
