package dev.scolastico.omo.notifications

import android.app.Activity
import android.content.Intent
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35])
class SignInBrowserTest {
    @Test fun native_sign_in_opens_a_browsable_external_intent() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        SignInBrowser.open(activity,"https://relay.example/v1/auth/browser/state")
        val intent=shadowOf(activity).nextStartedActivity
        assertEquals(Intent.ACTION_VIEW,intent.action)
        assertEquals("https://relay.example/v1/auth/browser/state",intent.dataString)
        assertTrue(intent.categories.contains(Intent.CATEGORY_BROWSABLE))
    }
    @Test fun non_web_and_credential_urls_never_leave_the_app() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        listOf("javascript:alert(1)","file:///etc/passwd","https://user:password@relay.example/").forEach {
            try {SignInBrowser.open(activity,it);fail("accepted invalid browser address")} catch(e:IllegalArgumentException) {}
            assertNull(shadowOf(activity).nextStartedActivity)
        }
    }
}
