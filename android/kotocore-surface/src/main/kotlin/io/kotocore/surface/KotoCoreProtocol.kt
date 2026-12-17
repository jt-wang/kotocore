package io.kotocore.surface

/**
 * Pure-Kotlin interface matching KotoCore's 3-function C-ABI (`kotocore.h`).
 * Host Android apps bind `libkotocore.so` via JNA or a thin JNI shim while
 * keeping all session/MCP/policy/provenance logic inside the shared Go core.
 */
interface KotoCoreEngine {
    fun abiVersion(): String
    fun invoke(method: String, requestJson: String = "{}"): String
}
