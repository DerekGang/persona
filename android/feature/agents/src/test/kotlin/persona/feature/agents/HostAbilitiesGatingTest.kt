package persona.feature.agents

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.DetectedEngine
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.AgentWorkspace
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.designsystem.JAction
import persona.core.designsystem.PersonaTheme
import persona.core.domain.engines.HostAbilities
import persona.core.domain.engines.HostAbilitiesSnapshot
import persona.core.domain.sort.AgentSession
import persona.feature.chat.LocalHostAbilities

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-rUS-w400dp-h800dp-xhdpi")
class HostAbilitiesGatingTest {
    @get:Rule val rule = createComposeRule()
    private val context = ApplicationProvider.getApplicationContext<android.content.Context>()

    @Test fun sessionMenuAndSwipeFollowReportedHostAbilities() {
        val rename = context.getString(R.string.agents_action_rename)
        val close = context.getString(R.string.agents_action_close_agent)
        val herdr = Session("m1", "s1", status = "idle", paneId = "w1:p1", spaceKind = "herdr")
        val tern = Session("m1", "s2", status = "idle", paneId = "tern:1", spaceKind = "tern")
        val core = Session("m1", "s3", status = "idle", paneId = "herdr-core:t1", spaceKind = "herdr-core")

        var session by mutableStateOf(herdr)
        var abilities by mutableStateOf(HostAbilitiesSnapshot.EMPTY)
        var items: List<JAction> = emptyList()

        rule.setContent {
            PersonaTheme {
                CompositionLocalProvider(LocalHostAbilities provides abilities) {
                    items = AgentSessionMenuItems(
                        row = AgentSession(session),
                        pinned = false,
                        muted = false,
                        busy = false,
                        onOpen = {},
                        onPin = {},
                        onMute = {},
                        onRead = {},
                        onRename = {},
                        onStopLoop = {},
                        onHandoff = {},
                        onClose = {},
                    )
                }
            }
        }

        fun labelsFor(value: Session, snapshot: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): List<String> {
            rule.runOnIdle {
                session = value
                abilities = snapshot
            }
            rule.waitForIdle()
            return items.map { it.label }
        }

        assertTrue(rename in labelsFor(herdr))
        assertTrue(close in labelsFor(herdr))
        assertTrue(rename in labelsFor(tern))
        assertFalse(close in labelsFor(tern))
        assertFalse(rename in labelsFor(core))
        assertFalse(close in labelsFor(core))

        val reported = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(
                PaneHost("herdr", abilities = PaneAbilities()),
                PaneHost("herdr-core", abilities = PaneAbilities(rename = true, closePane = true)),
            )),
        )
        assertFalse(rename in labelsFor(herdr, reported))
        assertFalse(close in labelsFor(herdr, reported))
        assertTrue(rename in labelsFor(core, reported))
        assertTrue(close in labelsFor(core, reported))

        assertNull(closeSwipe(AgentSession(tern), busy = false) {})
        assertNull(closeSwipe(AgentSession(core), busy = false) {})
        assertNotNull(closeSwipe(AgentSession(core), busy = false, hostAbilities = reported) {})
    }

    @Test fun spaceRenameFollowsTheHostAndOrcaOverride() {
        val renameSpace = context.getString(R.string.agents_dialog_rename_space)
        val herdr = Session("m1", "s1", paneId = "w1:p1", workspaceId = "w1", spaceId = "w1",
            spaceName = "app", spaceKind = "herdr")
        val core = Session("m1", "s2", paneId = "herdr-core:t1", workspaceId = "hc1", spaceId = "hc1",
            spaceName = "app", spaceKind = "herdr-core")
        val orcaChat = Session("m1", "s3", sourceKind = "runtime", spaceKind = "orca", spaceId = "repo::/app",
            spaceName = "app")

        var session by mutableStateOf(herdr)
        var abilities by mutableStateOf(HostAbilitiesSnapshot.EMPTY)
        var items: List<JAction> = emptyList()

        rule.setContent {
            PersonaTheme {
                CompositionLocalProvider(LocalHostAbilities provides abilities) {
                    items = agentSpaceActions(
                        session = session,
                        pinned = false,
                        muted = false,
                        busy = false,
                        onPin = {},
                        onMute = {},
                        onRename = {},
                    )
                }
            }
        }

        fun labelsFor(value: Session, snapshot: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): List<String> {
            rule.runOnIdle {
                session = value
                abilities = snapshot
            }
            rule.waitForIdle()
            return items.map { it.label }
        }

        assertTrue(renameSpace in labelsFor(herdr))
        assertTrue(renameSpace in labelsFor(orcaChat))
        assertFalse(renameSpace in labelsFor(core))

        val reported = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(
                PaneHost("orca", abilities = PaneAbilities(rename = false, git = true)),
                PaneHost("herdr-core", abilities = PaneAbilities(rename = true)),
            )),
        )
        assertFalse(renameSpace in labelsFor(orcaChat, reported))
        assertTrue(renameSpace in labelsFor(core, reported))
    }

    @Test fun renameNoteAndOrcaWorktreeRenameUseReportedRename() {
        val core = Session("m1", "s1", paneId = "herdr-core:t1", spaceKind = "herdr-core")
        val coreRenaming = Session("m1", "s2", paneId = "herdr-core:t2", spaceKind = "herdr-core")
        assertNull(renameNote(core, space = false))
        assertTrue(renameNote(coreRenaming, space = false, canRenameTab = true) != null)

        val machine = Machine("m1", "Mac", online = true, engineHosts = listOf("orca"),
            engines = listOf(DetectedEngine("orca", "Orca", true)))
        val row = AgentWorkspace(machineId = "m1", source = "orca", sourceId = "w1", title = "feature",
            cwd = "/work/feature", isMain = false)
        val target = WorktreeTarget.of(row)

        val defaultGate = WorktreeGates.resolve(target, listOf(row), listOf(machine), WorktreeAccess.Full)
        assertTrue(defaultGate.canRename)
        val noRename = WorktreeGates.resolve(
            target,
            listOf(row),
            listOf(machine),
            WorktreeAccess.Full,
            HostAbilities(rename = false, git = true),
        )
        assertFalse(noRename.canRename)
        assertTrue(noRename.canCreate && noRename.canDelete)
    }
}
