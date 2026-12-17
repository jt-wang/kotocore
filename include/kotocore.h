#ifndef KOTOCORE_H
#define KOTOCORE_H

#ifdef __cplusplus
extern "C" {
#endif

/**
 * Language-agnostic C-ABI contract for KotoCore (kotocore/1).
 *
 * KotoCore is a headless, zero-UI, BYOA (Bring Your Own Agent) voice & meeting
 * session protocol runtime. Any native backend (Go c-shared/c-archive, Rust
 * cdylib/staticlib, or C/C++) implements these exact 3 exported symbols so
 * Swift (.xcframework), Flutter (dart:ffi), Kotlin (JNI/JNA), and CLI callers
 * can swap runtimes with zero caller code changes.
 *
 * Performance & ownership rules:
 * - Raw PCM audio MUST NOT cross this C-ABI boundary; keep audio on native
 *   zero-allocation threads and pass compact structured events/commands here.
 * - Every non-NULL `char*` returned by `kotocore_abi_version` or
 *   `kotocore_invoke` is heap-allocated by the native backend and MUST be
 *   released by calling `kotocore_free`.
 */

/** Returns JSON: {"abi":"kotocore/1","backend":"go"|"rust","version":"0.2.0"} */
char* kotocore_abi_version(void);

/**
 * Invokes a versioned protocol method with UTF-8 JSON request payload and
 * returns a UTF-8 JSON envelope:
 *   {"ok":true,"data":...}
 *   {"ok":false,"error":{"code":"...","message":"..."}}
 */
char* kotocore_invoke(const char* method, const char* req_json);

/** Releases a C string previously returned by `kotocore_*`. Safe on NULL. */
void kotocore_free(char* ptr);

#ifdef __cplusplus
}
#endif

#endif /* KOTOCORE_H */
