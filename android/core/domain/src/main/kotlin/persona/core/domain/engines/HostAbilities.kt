package persona.core.domain.engines

import persona.core.contracts.Session
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.domain.sort.canTerminal
import persona.core.domain.sort.hasSource
import persona.core.domain.sort.hostKind

/**
 * What a terminal host can do with its workspaces, tabs and panes (#17053, aligned with Web
 * `web/src/lib/host-abilities.ts` and `server/internal/proto/panes.go` `PaneAbilities`).
 *
 * The node reports these per host in `GET /machines/{mid}/panes`, so a host that gains an ability gets its actions
 * without a client change. An older node omits the report and [fallback] supplies what that node did.
 */
data class HostAbilities(
    /** Rename a workspace or tab. */
    val rename: Boolean = false,
    /** Close one pane. */
    val closePane: Boolean = false,
    /** Split a pane. */
    val split: Boolean = false,
    /** Close a whole tab. */
    val closeTab: Boolean = false,
    /** Run Git Pull, Push or Fetch in a pane's or workspace's folder. */
    val git: Boolean = false,
    /** Start an agent in a plain shell pane. */
    val runHere: Boolean = false,
) {
    companion object {
        val NONE = HostAbilities()
        val ALL = HostAbilities(
            rename = true,
            closePane = true,
            split = true,
            closeTab = true,
            git = true,
            runHere = true,
        )

        /**
         * What a node that predates `abilities` does, by host kind: classic herdr everything; Orca rename, close a
         * pane and Git; Tern and Rex rename; every other host nothing.
         */
        private val FALLBACK: Map<String, HostAbilities> = mapOf(
            "herdr" to ALL,
            "orca" to HostAbilities(rename = true, closePane = true, git = true),
            "tern" to HostAbilities(rename = true),
            "rex" to HostAbilities(rename = true),
        )

        /** The legacy behavior for [host]; null and empty mean herdr, the host most computers have. */
        fun fallback(host: String?): HostAbilities =
            FALLBACK[normalizeHostKind(host)] ?: NONE

        /** Converts a reported wire value; fields omitted from its JSON stay false. */
        fun fromWire(abilities: PaneAbilities): HostAbilities = HostAbilities(
            rename = abilities.rename,
            closePane = abilities.closePane,
            split = abilities.split,
            closeTab = abilities.closeTab,
            git = abilities.git,
            runHere = abilities.runHere,
        )

        /** The node's own report when present, else the legacy behavior for the listed host's kind. */
        fun of(host: PaneHost): HostAbilities = of(host.kind, host.abilities)

        /** The node's own report when present, else the legacy behavior for [kind]. */
        fun of(kind: String?, reported: PaneAbilities?): HostAbilities =
            reported?.let(::fromWire) ?: fallback(kind)
    }
}

private fun normalizeHostKind(host: String?): String =
    host?.takeIf(String::isNotEmpty) ?: Engines.DEFAULT

/**
 * The latest abilities reported for each `(machineId, hostKind)` by `GET /machines/{mid}/panes`.
 *
 * This is an immutable value: [remember] replaces one computer's entries with its latest response and drops hosts it
 * no longer lists. An absent entry falls back to [HostAbilities.fallback], never to "all actions".
 */
data class HostAbilitiesSnapshot(
    private val entries: Map<Pair<String, String>, HostAbilities> = emptyMap(),
) {
    fun forHost(machineId: String, host: String?): HostAbilities {
        val normalized = normalizeHostKind(host)
        return entries[machineId to normalized] ?: HostAbilities.fallback(normalized)
    }

    fun forSession(session: Session): HostAbilities =
        forHost(session.machineId, session.abilityHostKind)

    /**
     * Records every host in [response] for [machineId], dropping hosts that response no longer lists. Returns `this`
     * when nothing changed.
     */
    fun remember(machineId: String, response: PanesResponse?): HostAbilitiesSnapshot {
        val next = LinkedHashMap<Pair<String, String>, HostAbilities>(entries.size + (response?.hosts?.size ?: 0))
        for ((key, value) in entries) {
            if (key.first != machineId) next[key] = value
        }
        for (host in response?.hosts.orEmpty()) {
            next[machineId to normalizeHostKind(host.kind)] = HostAbilities.of(host)
        }
        return if (next == entries) this else HostAbilitiesSnapshot(next)
    }

    fun clear(machineId: String): HostAbilitiesSnapshot {
        if (entries.none { it.key.first == machineId }) return this
        return HostAbilitiesSnapshot(entries.filterKeys { it.first != machineId })
    }

    companion object {
        val EMPTY = HostAbilitiesSnapshot()
    }
}

/**
 * The host whose abilities govern this session: its pane's engine, else the host the hub reports, else its space's
 * runtime engine. None is resolved as herdr for legacy rows without any host metadata.
 */
val Session.abilityHostKind: String?
    get() = hostKind.takeIf(String::isNotEmpty)
        ?: host?.takeIf(String::isNotEmpty)
        ?: spaceKind?.takeIf(String::isNotEmpty)

/** An Orca native chat's space is its Orca worktree, renamed only where Orca reports rename (Web `orcaChatRenamesSpace`). */
fun Session.orcaChatRenamesSpace(abilities: HostAbilities): Boolean =
    !spaceId.isNullOrEmpty() && sourceKind == "runtime" && spaceKind == "orca" && abilities.rename

fun Session.orcaChatRenamesSpace(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    orcaChatRenamesSpace(reported.forHost(machineId, "orca"))

/** A terminal tab can be renamed where the host reports it and the row names its pane. */
fun Session.canRenameTab(abilities: HostAbilities): Boolean =
    !paneId.isNullOrBlank() && abilities.rename

fun Session.canRenameTab(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canRenameTab(reported.forSession(this))

/** Rename this Agent: its explicit runtime capability wins; a terminal Agent needs the host's rename ability. */
fun Session.canRenameWith(abilities: HostAbilities): Boolean =
    capabilities?.rename ?: (canTerminal && abilities.rename)

fun Session.canRenameWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canRenameWith(reported.forSession(this))

/**
 * Rename the workspace behind this space menu. Runtime spaces differ: Paseo names its projects, while an Orca native
 * chat follows Orca's reported rename ability (`orcaChatRenamesSpace`). Other sourced sessions have no node-owned rename.
 */
fun Session.canRenameSpace(abilities: HostAbilities): Boolean {
    val hasWorkspace = !workspaceId.isNullOrBlank() ||
        (!spaceId.isNullOrBlank() && spaceId != "-" && spaceKind != "directory")
    if (assistant || !hasWorkspace) return false
    if (sourceKind == "runtime") {
        return when (spaceKind) {
            "orca" -> orcaChatRenamesSpace(abilities)
            "paseo" -> true
            else -> false
        }
    }
    if (hasSource) return false
    return abilities.rename
}

fun Session.canRenameSpace(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    if (sourceKind == "runtime" && spaceKind == "orca") orcaChatRenamesSpace(reported)
    else canRenameSpace(reported.forSession(this))

/** Close this Agent: an explicit runtime close wins; a terminal pane needs the host's close-pane ability. */
fun Session.canCloseWith(abilities: HostAbilities): Boolean {
    capabilities?.close?.let { return it }
    return canTerminal && abilities.closePane
}

fun Session.canCloseWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canCloseWith(reported.forSession(this))

fun Session.canSplitWith(abilities: HostAbilities): Boolean =
    !assistant && !paneId.isNullOrBlank() && canTerminal && abilities.split

fun Session.canSplitWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canSplitWith(reported.forSession(this))

fun Session.canCloseTabWith(abilities: HostAbilities): Boolean =
    !assistant && (!slotId.isNullOrBlank() || !tabId.isNullOrBlank()) && canTerminal && abilities.closeTab

fun Session.canCloseTabWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canCloseTabWith(reported.forSession(this))

fun Session.canGitWith(abilities: HostAbilities): Boolean =
    !assistant && (!paneId.isNullOrBlank() || !workspaceId.isNullOrBlank() || !spaceId.isNullOrBlank()) && abilities.git

fun Session.canGitWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canGitWith(reported.forSession(this))

fun Session.canRunHereWith(abilities: HostAbilities): Boolean =
    !assistant && !paneId.isNullOrBlank() && abilities.runHere

fun Session.canRunHereWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canRunHereWith(reported.forSession(this))
