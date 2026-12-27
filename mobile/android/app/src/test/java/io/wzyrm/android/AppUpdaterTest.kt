package io.wzyrm.android

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.runTest
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okio.Buffer
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

class AppUpdaterTest {
    private lateinit var server: MockWebServer
    private lateinit var tempRoot: File
    private lateinit var updatesDir: File

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
        tempRoot = Files.createTempDirectory("wzyrm-updater-test").toFile()
        updatesDir = File(tempRoot, AppUpdater.UPDATES_DIR_NAME)
    }

    @After
    fun tearDown() {
        server.shutdown()
        tempRoot.deleteRecursively()
    }

    private fun testUpdater(
        httpClient: OkHttpClient = OkHttpClient(),
        maxApkBytes: Long = AppUpdater.DEFAULT_MAX_APK_BYTES,
        maxChecksumsBytes: Long = AppUpdater.MAX_CHECKSUMS_BYTES,
        progressIntervalMs: Long = 0L,
        clockMs: () -> Long = System::currentTimeMillis
    ): AppUpdater {
        val base = server.url("/user1303836/wzyrm/releases/download").toString().trimEnd('/')
        return AppUpdater(
            httpClient = httpClient,
            updatesDir = updatesDir,
            releaseDownloadBase = base,
            requireHttps = false,
            maxApkBytes = maxApkBytes,
            maxChecksumsBytes = maxChecksumsBytes,
            progressIntervalMs = progressIntervalMs,
            userAgent = "wzyrm-android/0.4.33-test",
            clockMs = clockMs
        )
    }

    private fun mockReleaseRequest(version: String, sha256: String? = null): UpdateRequest {
        val base = server.url("/user1303836/wzyrm/releases/download").toString().trimEnd('/')
        val url = "$base/v$version/wzyrm-android-v$version.apk"
        return requireNotNull(
            AppUpdater.validateRequestForBase(
                rawUrl = url,
                rawVersion = version,
                rawSha256 = sha256,
                releaseDownloadBase = base,
                requireHttps = false
            )
        )
    }

    @Test
    fun validateRequestAcceptsCanonicalReleaseUrlsAndSemver() {
        val validSha = "a".repeat(64)
        val url = "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk"

        val withHash = AppUpdater.validateRequest(url, "0.4.34", validSha)
        assertNotNull(withHash)
        assertEquals("0.4.34", withHash!!.version)
        assertEquals("wzyrm-android-v0.4.34.apk", withHash.filename)
        assertEquals(url, withHash.url)
        assertEquals(
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/SHA256SUMS.txt",
            withHash.checksumsUrl
        )
        assertEquals(validSha, withHash.expectedSha256)

        val withLeadingV = AppUpdater.validateRequest(url, "v0.4.34", "")
        assertNotNull(withLeadingV)
        assertEquals("0.4.34", withLeadingV!!.version)
        assertNull(withLeadingV.expectedSha256)

        for (absent in listOf(null, "", "   ", "null", "NULL", "undefined")) {
            val req = AppUpdater.validateRequest(url, "0.4.34", absent)
            assertNotNull("Expected absent sha256 '$absent' to be accepted", req)
            assertNull(req!!.expectedSha256)
        }

        val preUrl = "https://github.com/user1303836/wzyrm/releases/download/v0.5.0-rc.1/wzyrm-android-v0.5.0-rc.1.apk"
        val prerelease = AppUpdater.validateRequest(preUrl, "0.5.0-rc.1", null)
        assertNotNull(prerelease)
        assertEquals("0.5.0-rc.1", prerelease!!.version)
    }

    @Test
    fun validateRequestRejectsUntrustedUrlsTraversalMismatchesAndBadHashes() {
        val validUrl = "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk"
        val invalidUrls = listOf(
            // Cleartext HTTP
            "http://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            // Wrong host / subdomain spoofing
            "https://evil.example/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            "https://github.com.evil.example/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            "https://objects.githubusercontent.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            // Explicit port or credentials
            "https://github.com:443/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            "https://github.com:8443/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            "https://user:pass@github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            // Wrong repository
            "https://github.com/attacker/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            "https://github.com/user1303836/other/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
            // Path traversal and normalization tricks
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/../v0.4.33/wzyrm-android-v0.4.34.apk",
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/%2e%2e/wzyrm-android-v0.4.34.apk",
            "https://github.com/user1303836/wzyrm/releases/download//v0.4.34/wzyrm-android-v0.4.34.apk",
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34\\wzyrm-android-v0.4.34.apk",
            // Mismatched tag vs filename vs requested version
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.35/wzyrm-android-v0.4.34.apk",
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.35.apk",
            // Query / fragment injection
            "$validUrl?download=1",
            "$validUrl#latest",
            // Non-APK file
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.zip",
            "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/SHA256SUMS.txt",
            ""
        )
        for (badUrl in invalidUrls) {
            assertNull("Expected URL to be rejected: $badUrl", AppUpdater.validateRequest(badUrl, "0.4.34", null))
        }

        // Mismatched requested version
        assertNull(AppUpdater.validateRequest(validUrl, "0.4.35", null))

        // Invalid semver inputs
        for (badVer in listOf(null, "", "01.2.3", "0.4", "0.4.34+build", "0.4.34-01", "vv0.4.34", "../0.4.34")) {
            assertNull("Expected version to be rejected: $badVer", AppUpdater.normalizeVersion(badVer))
        }

        // Malformed explicit SHA-256 hashes must be rejected (never silently ignored)
        val badHashes = listOf(
            "deadbeef",
            "a".repeat(63),
            "a".repeat(65),
            "A".repeat(64),
            "g".repeat(64),
            "sha256:${"a".repeat(64)}"
        )
        for (badHash in badHashes) {
            assertNull("Expected hash to be rejected: $badHash", AppUpdater.validateRequest(validUrl, "0.4.34", badHash))
        }
    }

    @Test
    fun parseSha256SumsParsesValidLinesAndRejectsMissingOrConflictingEntries() {
        val hashA = "0123456789abcdef".repeat(4)
        val hashB = "fedcba9876543210".repeat(4)
        val sums = """
            # Release checksums
            $hashB  wzyrm_0.4.34_aarch64.dmg
            $hashA  wzyrm-android-v0.4.34.apk
            $hashB  wzyrm-android-v0.4.34.apk.sig
        """.trimIndent()

        assertEquals(hashA, AppUpdater.parseSha256Sums(sums, "wzyrm-android-v0.4.34.apk"))
        assertNull(AppUpdater.parseSha256Sums(sums, "wzyrm-android-v0.4.35.apk"))

        // Binary mode asterisk, ./ prefix, uppercase normalization, CRLF
        val binarySums = "${hashA.uppercase()} *./wzyrm-android-v0.4.34.apk\r\n"
        assertEquals(hashA, AppUpdater.parseSha256Sums(binarySums, "wzyrm-android-v0.4.34.apk"))

        // Conflicting duplicate entries must fail safely
        val conflicting = "$hashA  wzyrm-android-v0.4.34.apk\n$hashB  wzyrm-android-v0.4.34.apk\n"
        assertNull(AppUpdater.parseSha256Sums(conflicting, "wzyrm-android-v0.4.34.apk"))

        // Identical duplicate entries are safe
        val identicalDuplicate = "$hashA  wzyrm-android-v0.4.34.apk\n$hashA  wzyrm-android-v0.4.34.apk\n"
        assertEquals(hashA, AppUpdater.parseSha256Sums(identicalDuplicate, "wzyrm-android-v0.4.34.apk"))

        // Path traversal in target filename rejected
        assertNull(AppUpdater.parseSha256Sums(sums, "../wzyrm-android-v0.4.34.apk"))
    }

    @Test
    fun resolveValidatedRedirectEnforcesHttpsOnlyWhenRequired() {
        val origin = "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk".toHttpUrl()

        val httpsTarget = AppUpdater.resolveValidatedRedirect(
            origin,
            "https://objects.githubusercontent.com/github-production-release-asset/asset.apk?sig=1",
            requireHttps = true
        )
        assertNotNull(httpsTarget)
        assertEquals("https", httpsTarget!!.scheme)

        assertNull(
            AppUpdater.resolveValidatedRedirect(
                origin,
                "http://objects.githubusercontent.com/asset.apk",
                requireHttps = true
            )
        )
        assertNull(
            AppUpdater.resolveValidatedRedirect(
                origin,
                "https://user:pass@objects.githubusercontent.com/asset.apk",
                requireHttps = true
            )
        )
        assertNull(AppUpdater.resolveValidatedRedirect(origin, "file:///etc/passwd", requireHttps = true))
        assertNull(AppUpdater.resolveValidatedRedirect(origin, "   ", requireHttps = true))
    }

    @Test
    fun downloadAndVerifySucceedsWithCallerSha256AndRedirectHop() = runTest {
        val payload = ByteArray(48 * 1024) { i -> ((i * 37 + 13) % 251).toByte() }
        val expectedSha = AppUpdater.sha256Hex(payload)
        val clock = AtomicLong(1_000L)

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return when (request.path) {
                    "/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk" ->
                        MockResponse()
                            .setResponseCode(302)
                            .addHeader("Location", "/cdn/release-asset.apk")
                    "/cdn/release-asset.apk" ->
                        MockResponse()
                            .setResponseCode(200)
                            .setBody(Buffer().write(payload))
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val updater = testUpdater(
            progressIntervalMs = 100L,
            clockMs = { clock.addAndGet(150L) }
        )
        val events = mutableListOf<UpdateEvent>()
        val result = updater.downloadAndVerify(mockReleaseRequest("0.4.34", expectedSha)) { events.add(it) }

        assertTrue(result is UpdateDownloadResult.Verified)
        val verified = (result as UpdateDownloadResult.Verified).update
        assertEquals("0.4.34", verified.version)
        assertEquals(expectedSha, verified.sha256)
        assertEquals("wzyrm-android-v0.4.34.apk", verified.apkFile.name)
        assertArrayEquals(payload, verified.apkFile.readBytes())
        assertEquals(listOf("wzyrm-android-v0.4.34.apk"), updatesDir.list()?.toList())

        // Verify event progression and no SHA256SUMS request when caller supplied hash
        assertEquals(2, server.requestCount)
        assertTrue(events.first() is UpdateEvent.Downloading)
        assertTrue(events.last() is UpdateEvent.Verifying)
        val finalDownload = events.filterIsInstance<UpdateEvent.Downloading>().last()
        assertEquals(payload.size.toLong(), finalDownload.downloadedBytes)
        assertEquals(payload.size.toLong(), finalDownload.totalBytes)
        assertEquals(100, finalDownload.percent)
    }

    @Test
    fun downloadAndVerifyFetchesSha256SumsWhenCallerOmitsHash() = runTest {
        val payload = "verified-apk-contents-v0.4.34".repeat(512).toByteArray()
        val expectedSha = AppUpdater.sha256Hex(payload)
        val requestedPaths = mutableListOf<String?>()

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                requestedPaths.add(request.path)
                assertNull(request.getHeader("Authorization"))
                assertNull(request.getHeader("Cookie"))
                assertNull(request.getHeader("X-Device-Name"))
                return when (request.path) {
                    "/user1303836/wzyrm/releases/download/v0.4.34/SHA256SUMS.txt" ->
                        MockResponse().setResponseCode(200).setBody("$expectedSha  wzyrm-android-v0.4.34.apk\n")
                    "/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk" ->
                        MockResponse().setResponseCode(200).setBody(Buffer().write(payload))
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val updater = testUpdater()
        val result = updater.downloadAndVerify(mockReleaseRequest("0.4.34", null))

        assertTrue(result is UpdateDownloadResult.Verified)
        val verified = (result as UpdateDownloadResult.Verified).update
        assertEquals(expectedSha, verified.sha256)
        assertArrayEquals(payload, verified.apkFile.readBytes())
        assertEquals(
            listOf(
                "/user1303836/wzyrm/releases/download/v0.4.34/SHA256SUMS.txt",
                "/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk"
            ),
            requestedPaths
        )
    }

    @Test
    fun downloadAndVerifyRejectsChecksumMismatchAndDeletesBadFile() = runTest {
        val payload = "tampered-apk-payload".repeat(256).toByteArray()
        val wrongSha = "b".repeat(64)

        server.enqueue(MockResponse().setResponseCode(200).setBody(Buffer().write(payload)))

        val updater = testUpdater()
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", wrongSha))
            fail("Expected UpdateException on SHA-256 mismatch")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("SHA-256"))
        }

        assertTrue(updatesDir.list().orEmpty().isEmpty())
        assertNull(updater.activeVersion())
    }

    @Test
    fun downloadAndVerifyFailsSafelyWhenChecksumEntryMissingOrHttpFails() = runTest {
        val otherHash = "c".repeat(64)
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return when (request.path) {
                    "/user1303836/wzyrm/releases/download/v0.4.34/SHA256SUMS.txt" ->
                        MockResponse().setResponseCode(200).setBody("$otherHash  wzyrm_0.4.34_aarch64.dmg\n")
                    "/user1303836/wzyrm/releases/download/v0.4.35/wzyrm-android-v0.4.35.apk" ->
                        MockResponse().setResponseCode(503).setBody("service unavailable")
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val updater = testUpdater()
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", null))
            fail("Expected UpdateException when APK checksum entry is missing")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("SHA-256"))
        }
        // Failed before attempting APK download
        assertEquals(1, server.requestCount)

        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.35", otherHash))
            fail("Expected UpdateException on HTTP 503")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("503"))
        }
        assertTrue(updatesDir.list().orEmpty().isEmpty())
    }

    @Test
    fun downloadAndVerifyEnforcesMaxSizeLimitForContentLengthAndChunkedStreams() = runTest {
        val oversized = ByteArray(4096) { 0x42 }
        val sha = AppUpdater.sha256Hex(oversized)
        val updater = testUpdater(maxApkBytes = 1024L)

        // 1. Rejected immediately via Content-Length header
        server.enqueue(MockResponse().setResponseCode(200).setBody(Buffer().write(oversized)))
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", sha))
            fail("Expected UpdateException when Content-Length exceeds cap")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("size"))
        }
        assertTrue(updatesDir.list().orEmpty().isEmpty())

        // 2. Rejected while streaming chunked response without Content-Length
        server.enqueue(MockResponse().setResponseCode(200).setChunkedBody(Buffer().write(oversized), 256))
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", sha))
            fail("Expected UpdateException when chunked body exceeds cap")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("size"))
        }
        assertTrue(updatesDir.list().orEmpty().isEmpty())
    }

    @Test
    fun downloadAndVerifyBlocksHttpsToHttpRedirectDowngradeEndToEnd() = runTest {
        val fakeHttpsClient = OkHttpClient.Builder()
            .addInterceptor { chain ->
                val req = chain.request()
                assertEquals("https", req.url.scheme)
                assertEquals("github.com", req.url.host)
                Response.Builder()
                    .request(req)
                    .protocol(Protocol.HTTP_1_1)
                    .code(302)
                    .message("Found")
                    .header("Location", "http://insecure.example/wzyrm-android-v0.4.34.apk")
                    .body("".toResponseBody(null))
                    .build()
            }
            .build()

        val productionUpdater = AppUpdater(
            httpClient = fakeHttpsClient,
            updatesDir = updatesDir
        )
        val req = requireNotNull(
            AppUpdater.validateRequest(
                "https://github.com/user1303836/wzyrm/releases/download/v0.4.34/wzyrm-android-v0.4.34.apk",
                "0.4.34",
                "a".repeat(64)
            )
        )

        try {
            productionUpdater.downloadAndVerify(req)
            fail("Expected HTTPS -> HTTP redirect downgrade to be blocked")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("redirect"))
        }
        assertTrue(updatesDir.list().orEmpty().isEmpty())
    }

    @Test
    fun downloadAndVerifyDeduplicatesConcurrentDownloadsAndReleasesLock() = runBlocking {
        val payload = "concurrent-apk-data".repeat(128).toByteArray()
        val sha = AppUpdater.sha256Hex(payload)
        val enteredServer = CountDownLatch(1)
        val releaseServer = CountDownLatch(1)

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                enteredServer.countDown()
                assertTrue(releaseServer.await(5, TimeUnit.SECONDS))
                return MockResponse().setResponseCode(200).setBody(Buffer().write(payload))
            }
        }

        val updater = testUpdater()
        val req = mockReleaseRequest("0.4.34", sha)

        val first = async(Dispatchers.Default) { updater.downloadAndVerify(req) }
        assertTrue(enteredServer.await(5, TimeUnit.SECONDS))
        assertEquals("0.4.34", updater.activeVersion())

        val duplicate = updater.downloadAndVerify(req)
        assertEquals(UpdateDownloadResult.AlreadyInProgress("0.4.34"), duplicate)
        assertEquals(0, updater.cleanupStaleUpdates())
        assertEquals(1, server.requestCount)

        releaseServer.countDown()
        val firstResult = first.await()
        assertTrue(firstResult is UpdateDownloadResult.Verified)
        assertNull(updater.activeVersion())

        // Subsequent download after lock release proceeds normally
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return MockResponse().setResponseCode(200).setBody(Buffer().write(payload))
            }
        }
        val third = updater.downloadAndVerify(req)
        assertTrue(third is UpdateDownloadResult.Verified)
        assertEquals(2, server.requestCount)
    }

    @Test
    fun cleanupStaleUpdatesRemovesOldFilesAndDownloadCleansBeforeSaving() = runTest {
        updatesDir.mkdirs()
        val staleApk = File(updatesDir, "wzyrm-android-v0.4.32.apk").apply { writeText("old-apk") }
        val stalePart = File(updatesDir, "wzyrm-android-v0.4.33.apk.part").apply { writeText("partial") }

        val updater = testUpdater()
        assertEquals(2, updater.cleanupStaleUpdates())
        assertFalse(staleApk.exists())
        assertFalse(stalePart.exists())

        // Recreate stale files and confirm downloadAndVerify cleans them before writing the new APK
        val anotherStale = File(updatesDir, "wzyrm-android-v0.4.31.apk").apply { writeText("older") }
        val payload = "fresh-apk".toByteArray()
        val sha = AppUpdater.sha256Hex(payload)
        server.enqueue(MockResponse().setResponseCode(200).setBody(Buffer().write(payload)))

        val result = updater.downloadAndVerify(mockReleaseRequest("0.4.34", sha))
        assertTrue(result is UpdateDownloadResult.Verified)
        assertFalse(anotherStale.exists())
        assertEquals(listOf("wzyrm-android-v0.4.34.apk"), updatesDir.list()?.toList())
    }

    @Test
    fun verifyCachedApkChecksHashConfinementAndDeletesTamperedFiles() = runTest {
        updatesDir.mkdirs()
        val apkBytes = "valid-cached-apk-bytes".toByteArray()
        val sha = AppUpdater.sha256Hex(apkBytes)
        val cachedApk = File(updatesDir, "wzyrm-android-v0.4.34.apk").apply { writeBytes(apkBytes) }

        val updater = testUpdater()
        assertTrue(updater.verifyCachedApk(cachedApk, sha))
        assertTrue(cachedApk.exists())

        // Tamper cached APK -> returns false and deletes file
        cachedApk.writeBytes("corrupted-bytes".toByteArray())
        assertFalse(updater.verifyCachedApk(cachedApk, sha))
        assertFalse(cachedApk.exists())

        // File outside updatesDir must be rejected without deleting the outside file
        val outside = File(tempRoot, "other.apk").apply { writeBytes(apkBytes) }
        assertFalse(updater.verifyCachedApk(outside, sha))
        assertTrue(outside.exists())
    }

    @Test
    fun updateEventJsonMatchesJsBridgeContract() {
        val unknownTotal = JSONObject(
            UpdateEvent.Downloading("0.4.34", 2048L, null, null).toJsonString()
        )
        assertEquals("downloading", unknownTotal.getString("stage"))
        assertEquals("0.4.34", unknownTotal.getString("version"))
        assertEquals(2048L, unknownTotal.getLong("downloaded_bytes"))
        assertTrue(unknownTotal.has("total_bytes") && unknownTotal.isNull("total_bytes"))
        assertTrue(unknownTotal.has("percent") && unknownTotal.isNull("percent"))

        val knownTotal = JSONObject(
            UpdateEvent.Downloading("0.4.34", 512L, 1024L, 50).toJsonString()
        )
        assertEquals(1024L, knownTotal.getLong("total_bytes"))
        assertEquals(50, knownTotal.getInt("percent"))

        assertEquals("verifying", JSONObject(UpdateEvent.Verifying("0.4.34").toJsonString()).getString("stage"))
        assertEquals("installing", JSONObject(UpdateEvent.Installing("0.4.34").toJsonString()).getString("stage"))
        assertEquals("idle", JSONObject(UpdateEvent.Idle("0.4.34").toJsonString()).getString("stage"))

        val perm = JSONObject(UpdateEvent.PermissionRequired("0.4.34", "Allow installs").toJsonString())
        assertEquals("permission_required", perm.getString("stage"))
        assertEquals("Allow installs", perm.getString("message"))

        val script = AppUpdater.buildUpdateEventScript(
            UpdateEvent.Error("0.4.34", "Bad\u2028line\u2029sep")
        )
        assertTrue(script.startsWith("window.dispatchEvent(new CustomEvent('wzyrm:android-update',{detail:"))
        assertFalse(script.contains("\u2028"))
        assertFalse(script.contains("\u2029"))
        assertTrue(script.contains("\\u2028"))
        assertTrue(script.contains("\\u2029"))
    }

    @Test
    fun downloadAndVerifyRejectsRedirectLoopsEmptyBodiesAndOversizedChecksums() = runTest {
        val updater = testUpdater(maxChecksumsBytes = 128L)
        val validSha = "d".repeat(64)

        // 1. Redirect loop (> 5 hops) rejected
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return MockResponse()
                    .setResponseCode(302)
                    .addHeader("Location", "/loop")
            }
        }
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", validSha))
            fail("Expected redirect loop failure")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("redirect"))
        }

        // 2. Empty 0-byte APK rejected
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return MockResponse().setResponseCode(200).setBody("")
            }
        }
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", AppUpdater.sha256Hex(ByteArray(0))))
            fail("Expected empty APK failure")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("empty"))
        }

        // 3. Oversized SHA256SUMS.txt rejected before APK download
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return MockResponse().setResponseCode(200).setBody("x".repeat(512))
            }
        }
        try {
            updater.downloadAndVerify(mockReleaseRequest("0.4.34", null))
            fail("Expected oversized checksums failure")
        } catch (e: UpdateException) {
            assertTrue(e.message.orEmpty().contains("large"))
        }
        assertTrue(updatesDir.list().orEmpty().isEmpty())
    }
}
