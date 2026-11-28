package persona.feature.chat

import android.content.Context
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.Flow
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.designsystem.PersonaTheme
import persona.core.domain.engines.HostAbilitiesSnapshot
import persona.core.domain.sort.SessionRenamer

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-rUS-w400dp-h800dp-xhdpi")
class ChatHostAbilitiesUiTest {
    @get:Rule val rule = createComposeRule()
    private val context = ApplicationProvider.getApplicationContext<Context>()

    @Test fun chatMenuHidesAndShowsAgentActionsWithTheReportedHostAbilities() {
        val session = Session("m1", "s1", title = "Agent", status = "idle", paneId = "herdr-core:t1",
            spaceKind = "herdr-core")
        val machine = Machine("m1", "Mac", online = true)
        val renamer = object : SessionRenamer {
            override fun project(source: Flow<List<Session>>) = source
            override suspend fun rename(session: Session, title: String?, tabName: String?): Boolean = false
        }
        var abilities by mutableStateOf(HostAbilitiesSnapshot.EMPTY)
        val state = ChatChromeState(context.resources, null, CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate), {}, {}, renamer)

        rule.setContent {
            PersonaTheme {
                CompositionLocalProvider(LocalHostAbilities provides abilities) {
                    ChatHeader(
                        session = session,
                        machine = machine,
                        sessions = listOf(session),
                        state = state,
                        connection = ConnectionState.Online,
                        readOnly = false,
                        onBack = {},
                        onOpenSession = {},
                        onConnectionDetails = {},
                        onOverlay = {},
                    )
                }
            }
        }
        val rename = context.getString(R.string.chat_chrome_rename)
        val close = context.getString(R.string.chat_chrome_close_agent)

        rule.onNodeWithContentDescription(context.getString(R.string.chat_chrome_more)).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText(rename).assertCountEquals(0)
        rule.onAllNodesWithText(close).assertCountEquals(0)

        abilities = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(PaneHost("herdr-core", abilities = PaneAbilities(rename = true, closePane = true)))),
        )
        rule.waitForIdle()
        rule.onAllNodesWithText(rename).assertCountEquals(1)
        rule.onAllNodesWithText(close).assertCountEquals(1)
    }
}
