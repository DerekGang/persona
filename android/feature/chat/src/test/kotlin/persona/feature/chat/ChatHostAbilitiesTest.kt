package persona.feature.chat

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Session
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.domain.engines.HostAbilitiesSnapshot
import persona.core.domain.sort.SessionRename
import persona.core.domain.sort.SessionRenamer

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ChatHostAbilitiesTest {
    private val res get() = ApplicationProvider.getApplicationContext<Context>().resources

    @Test fun aReportedRenameBeyondTheLegacyFallbackIsSentByTheChatWritePath() = runTest {
        val session = Session("m1", "s1", title = "Old title", paneId = "herdr-core:t1", slotName = "Old tab")
        val sent = mutableListOf<SessionRename>()
        val renamer = object : SessionRenamer {
            override fun project(source: Flow<List<Session>>) = source
            override suspend fun rename(session: Session, title: String?, tabName: String?): Boolean = false
            override suspend fun renameEdit(session: Session, edit: SessionRename): Boolean {
                sent += edit
                return true
            }
        }
        val abilities = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(PaneHost("herdr-core", abilities = PaneAbilities(rename = true)))),
        )
        val state = ChatChromeState(res, null, backgroundScope, {}, {}, renamer)

        state.rename(session, null, "New tab", abilities)
        runCurrent()

        assertEquals(listOf(SessionRename(tabName = "New tab")), sent)
        assertEquals(res.getString(R.string.chat_action_renamed), state.notice)
    }

    @Test fun explicitFalseAndLegacyFallbackBothKeepTheChatHonest() {
        val core = Session("m1", "s1", paneId = "herdr-core:t1", spaceKind = "herdr-core")
        val herdr = Session("m1", "s2", paneId = "w1:p1", spaceKind = "herdr")
        assertNull(chatRenameNote(core))
        assertEquals(R.string.chat_chrome_rename_text, chatRenameNote(core, canRenameTab = true))
        assertNull(chatRenameNote(herdr, canRenameTab = false))
        assertEquals(R.string.chat_chrome_rename_text, chatRenameNote(herdr, canRenameTab = true))
        assertEquals(R.string.chat_chrome_rename_text, chatRenameNote(null))
    }

    @Test fun unifiedRenameNeedsTheSameReportedTabAbility() = runTest {
        val session = Session("m1", "s1", title = "Old title", paneId = "w1:p1", slotId = "t1",
            slotName = "Old tab", spaceName = "app", spaceKind = "herdr")
        val sent = mutableListOf<SessionRename>()
        val renamer = object : SessionRenamer {
            override fun project(source: Flow<List<Session>>) = source
            override suspend fun rename(session: Session, title: String?, tabName: String?): Boolean = false
            override suspend fun renameEdit(session: Session, edit: SessionRename): Boolean {
                sent += edit
                return true
            }
        }
        val state = ChatChromeState(res, null, backgroundScope, {}, {}, renamer)
        val noRename = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(listOf(PaneHost("herdr", abilities = PaneAbilities(rename = false)))),
        )

        state.renameUnified(session, "New name", noRename)
        runCurrent()
        assertEquals(emptyList<SessionRename>(), sent)

        val rename = noRename.remember(
            "m1",
            PanesResponse(listOf(PaneHost("herdr", abilities = PaneAbilities(rename = true)))),
        )
        state.renameUnified(session, "New name", rename)
        runCurrent()
        assertEquals(listOf(SessionRename(title = "New name", tabName = "New name")), sent)
    }
}
