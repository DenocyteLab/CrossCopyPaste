package com.crosscopypaste

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.io.File

/**
 * Creating an account, signing in, a full plan, signing out and deleting the
 * account, against a real Cloud server (ccopy-cloud), when
 * CCOPY_IT_CLOUD_URL, CCOPY_IT_CLOUD_CA (its certificate, a CA) and
 * CCOPY_IT_CLOUD_LOG (its log, where emails' codes go without SMTP) are set.
 */
class CloudLiveTest {
    @Test
    fun accountRoundTrip() {
        val url = System.getenv("CCOPY_IT_CLOUD_URL")
        val ca = System.getenv("CCOPY_IT_CLOUD_CA")?.let { File(it).readBytes() }
        val log = System.getenv("CCOPY_IT_CLOUD_LOG")?.let(::File)
        assumeTrue("set CCOPY_IT_CLOUD_URL, CCOPY_IT_CLOUD_CA and CCOPY_IT_CLOUD_LOG to test against ccopy-cloud", url != null && ca != null && log != null)
        val api = CloudApi(ServerClient(url!!, caBytes = ca, app = "android/test"))
        fun device(s: CloudSession) = ServerClient(url, s.token, s.contentKey, ca, "android/test")

        val plans = api.plans()!!
        assertEquals(Limits(16L shl 10, 3), plans.first)
        assertEquals(Limits(1L shl 20, 24), plans.second)

        // No digits in the address: the code is the only number on its log line.
        val email = "android-" + System.nanoTime().toString().map { 'a' + (it - '0') }.joinToString("") + "@example.com"
        val before = codes(log!!).size
        val attempt = api.startSignUp(email)
        val code = waitForCode(log, before)
        val wrong = if (code == "000000") "111111" else "000000"
        val bad = assertThrows(SignUpException::class.java) { api.finishSignUp(email, attempt, wrong, PASSWORD, NewDevice("Pixel 9")) }
        assertEquals(SignUpException.CODE, bad.step)

        val phone = api.finishSignUp(email, attempt, code, PASSWORD, NewDevice("Pixel 9"))
        assertEquals("Pixel 9", phone.name)
        val me = device(phone).device()
        val account = me.account!!
        assertEquals(email, account.email)
        assertEquals("free", account.plan)
        assertEquals(1, account.deviceCount)
        assertEquals(Limits(1L shl 20, 24), account.premium)
        device(phone).send("hello from Android")

        // Two more devices fill the free plan; they get the same content key.
        val tablet = api.signIn(email, PASSWORD, NewDevice("Tablet"))
        val laptop = api.signIn(email, PASSWORD, NewDevice("Laptop"))
        assertArrayEquals(phone.contentKey, laptop.contentKey)
        assertEquals("hello from Android", (device(tablet).receive() as Received.Clip).text)
        val full = assertThrows(PlanFullException::class.java) { api.signIn(email, PASSWORD, NewDevice("Fourth")) }
        assertEquals("free", full.plan)
        assertEquals(3, full.limit)
        assertEquals(setOf("Pixel 9", "Tablet", "Laptop"), full.devices.map { it.name }.toSet())

        // The same phone again (its app was deleted): its old place, even on a full plan.
        val phoneAgain = ByteArray(32) { 5 }
        device(tablet).signOut()
        val before1 = api.signIn(email, PASSWORD, NewDevice("Tablet", phoneAgain))
        val again = api.signIn(email, PASSWORD, NewDevice("Tablet", phoneAgain))
        assertEquals(AppException.Kind.REVOKED, assertThrows(AppException::class.java) { device(before1).device() }.kind)
        assertEquals(3, device(again).device().account!!.deviceCount)

        // Signing out frees a place.
        device(laptop).signOut()
        assertThrows(AppException::class.java) { device(laptop).device() }
        api.signIn(email, PASSWORD, NewDevice("Fourth"))

        // A wrong password, then deleting the account.
        val wrongPassword = assertThrows(AppException::class.java) { api.signIn(email, "Wrong password 1", NewDevice("Guess")) }
        assertEquals("Wrong email or password.", wrongPassword.message)
        Thread.sleep(2500) // the server's wait after a wrong password
        val owner = CloudAccount(device(phone), phone.contentKey, email, api)
        val refused = assertThrows(ProofException::class.java) { owner.deleteAccount(owner.signed("Wrong password 1", "delete-account")) }
        assertEquals("That isn’t your password.", refused.message)
        Thread.sleep(2500)
        owner.deleteAccount(owner.signed(PASSWORD, "delete-account"))
        val gone = assertThrows(AppException::class.java) { device(tablet).device() }
        assertEquals(AppException.Kind.REVOKED, gone.kind)
    }

    private fun codes(log: File): List<String> =
        Regex("\"(\\d{6}) is your Cross Copy Paste code\"").findAll(if (log.exists()) log.readText() else "").map { it.groupValues[1] }.toList()

    private fun waitForCode(log: File, before: Int): String {
        repeat(50) {
            val all = codes(log)
            if (all.size > before) return all.last()
            Thread.sleep(100)
        }
        throw AssertionError("no new code in $log")
    }

    private companion object {
        const val PASSWORD = "Correct horse 7 battery"
    }
}
