package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse

class TerminalPanesContractTest {
    @Test fun decodesReportedPartialEmptyAndLegacyAbilities() {
        val response = JsonCodec.decodeFromString<PanesResponse>(
            """
            {
              "hosts": [
                {
                  "kind": "herdr",
                  "new_tab": true,
                  "worktree": true,
                  "abilities": {
                    "rename": true,
                    "close_pane": true,
                    "split": true,
                    "close_tab": true,
                    "git": true,
                    "run_here": true
                  }
                },
                {
                  "kind": "orca",
                  "abilities": {
                    "rename": true,
                    "split": true,
                    "close_tab": true
                  }
                },
                {"kind": "herdr", "abilities": {}},
                {"kind": "tern"},
                {"kind": "rex", "abilities": null}
              ]
            }
            """.trimIndent(),
        )

        val full = response.hosts[0]
        assertTrue(full.worktree)
        assertEquals(
            PaneAbilities(rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = true),
            full.abilities,
        )

        assertEquals(
            PaneAbilities(rename = true, closePane = false, split = true, closeTab = true, git = false, runHere = false),
            response.hosts[1].abilities,
        )
        assertNotNull("an explicit empty object is a report, not a legacy node", response.hosts[2].abilities)
        assertEquals(PaneAbilities(), response.hosts[2].abilities)
        assertNull("an omitted abilities field means legacy behavior", response.hosts[3].abilities)
        assertNull("an explicit null means legacy behavior", response.hosts[4].abilities)
    }

    @Test fun writesTheJsonWireNamesAndRoundTrips() {
        val response = PanesResponse(
            listOf(
                PaneHost(
                    kind = "orca",
                    newTab = true,
                    worktree = true,
                    abilities = PaneAbilities(
                        rename = true,
                        closePane = true,
                        split = false,
                        closeTab = true,
                        git = false,
                        runHere = true,
                    ),
                ),
            ),
        )

        val json = JsonCodec.encodeToString(response)
        assertTrue(json, json.contains("\"close_pane\":true"))
        assertTrue(json, json.contains("\"close_tab\":true"))
        assertTrue(json, json.contains("\"run_here\":true"))
        assertTrue(json, json.contains("\"worktree\":true"))
        assertFalse(json, json.contains("\"closePane\""))
        assertFalse(json, json.contains("\"runHere\""))
        assertEquals(response, JsonCodec.decodeFromString<PanesResponse>(json))
    }
}
