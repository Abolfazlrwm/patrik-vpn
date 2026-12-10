package com.patrikvpn.android.data

import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger

class ApiClientTest {
    private class MemoryTokens(var token: String?) : TokenStore {
        override fun refreshToken(): String? = token
        override fun saveRefreshToken(token: String?) {
            this.token = token
        }
    }

    private val json = ApiClient.defaultJson()
    private lateinit var server: MockWebServer

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    private fun auth(access: String, refresh: String) =
        """{"access_token":"$access","token_type":"Bearer","expires_in":900,"refresh_token":"$refresh","session_id":"s","user":{"id":"u","email":"a@b.c","email_verified":true,"mfa_enabled":false,"roles":[],"locale":"en"}}"""

    private fun client(tokens: TokenStore) = ApiClient(server.url("/").toString(), tokens, json, "test")

    @Test
    fun concurrentUnauthorizedCallsRefreshOnce() = runTest {
        val refreshes = AtomicInteger()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path) {
                "/v1/auth/refresh" -> {
                    refreshes.incrementAndGet()
                    assertTrue(request.body.readUtf8().contains("\"refresh_token\":\"r1\""))
                    MockResponse().setResponseCode(200).setBody(auth("a2", "r2"))
                }
                "/v1/devices" -> if (request.getHeader("Authorization") == "Bearer a2") {
                    MockResponse().setResponseCode(200).setBody("""{"devices":[]}""")
                } else {
                    MockResponse().setResponseCode(401).setBody("""{"error":{"code":"invalid_token","message":"expired"}}""")
                }
                else -> MockResponse().setResponseCode(404)
            }
        }
        val tokens = MemoryTokens("r1")
        val api = client(tokens)
        val results = List(5) { async { api.devices() } }.awaitAll()
        assertTrue(results.all { it.isEmpty() })
        assertEquals(1, refreshes.get())
        assertEquals("r2", tokens.token)
    }

    @Test
    fun rejectedRefreshClearsSession() = runTest {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path) {
                "/v1/auth/refresh" -> MockResponse().setResponseCode(401).setBody("""{"error":{"code":"invalid_token","message":"reused"}}""")
                else -> MockResponse().setResponseCode(401).setBody("""{"error":{"code":"unauthorized","message":"auth"}}""")
            }
        }
        val tokens = MemoryTokens("stale")
        val api = client(tokens)
        try {
            api.profile()
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertEquals(401, e.status)
        }
        assertNull(tokens.token)
        assertFalse(api.hasSession())
    }

    @Test
    fun outageDuringRefreshKeepsSession() = runTest {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse =
                MockResponse().setResponseCode(503).setBody("""{"error":{"code":"unavailable","message":"down"}}""")
        }
        val tokens = MemoryTokens("r1")
        val api = client(tokens)
        try {
            api.refreshSession()
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertEquals(503, e.status)
        }
        assertEquals("r1", tokens.token)
    }

    @Test
    fun apiErrorsCarryStableCodes() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(422)
                .setBody("""{"error":{"code":"weak_password","message":"too short","fields":{"password":"too short"}}}"""),
        )
        val api = client(MemoryTokens(null))
        try {
            api.register(RegisterRequest("a@b.c", "short", "en"))
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertEquals("weak_password", e.code)
            assertEquals("too short", e.fields?.get("password"))
        }
        val recorded = server.takeRequest()
        assertTrue(recorded.body.readUtf8().contains("\"client\":\"android\""))
    }

    @Test
    fun networkFailureIsReportedAsNetworkError() = runTest {
        val api = ApiClient("http://127.0.0.1:1", MemoryTokens(null), json, "test")
        try {
            api.serviceStatus()
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertTrue(e.isNetwork)
            assertEquals("network_error", e.code)
        }
    }
}
