package com.remotepc.app.data.model

import kotlinx.serialization.Serializable

@Serializable
data class Session(
    val id: String,
    val name: String,
    val cwd: String,
    val command: String,
    val pid: Int,
    val isRunning: Boolean,
    val exitCode: Int = 0,
    val createdAt: String = "",
    val bubbleId: String = "",
    val role: String = "shell", // "claude", "server", "agy", "shell"
    // Agent state (Orbit 2.0), set only on agent terminals: working, needs_you, waiting, stuck,
    // done or offline. See docs/orbit-2.0/README.md#agent-state-model.
    val agentState: String = "",
    val stateSince: String = "",
    val stateReason: String = "",
    val agentTool: String = "",
    val agentDialog: String = "", // at a prompt: "permission" or "question"
    val stateDetail: String = "",
    val agentSummary: String = ""
)

@Serializable
data class CreateSessionRequest(
    val name: String,
    val cwd: String,
    val command: String,
    val bubbleId: String? = null,
    val role: String? = null,
    val cols: Int = 100,
    val rows: Int = 30
)

@Serializable
data class DirItem(
    val name: String,
    val path: String
)

@Serializable
data class DirectoryResponse(
    val current: String,
    val parent: String,
    val dirs: List<DirItem> = emptyList()
)

@Serializable
data class WsControlMessage(
    val type: String,
    val data: String? = null,
    val cols: Int? = null,
    val rows: Int? = null
)

@Serializable
data class VpnStatus(
    val installed: Boolean = false,
    val connected: Boolean = false,
    val state: String = "Disconnected",
    val location: String = "",
    val ip: String = "",
    val protocol: String = "",
    val firewall: String = "",
    val error: String = ""
)

@Serializable
data class ConnectVpnRequest(
    val location: String = "",
    val protocol: String = "",
    val port: String = ""
)

@Serializable
data class VpnLocation(
    val id: String,
    val name: String,
    val group: String = ""
)

@Serializable
data class VpnProtocol(
    val id: String,
    val name: String,
    val description: String = "",
    val ports: List<String> = emptyList()
)

@Serializable
data class VpnOptionsResponse(
    val locations: List<VpnLocation> = emptyList(),
    val protocols: List<VpnProtocol> = emptyList()
)
