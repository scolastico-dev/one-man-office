package dev.scolastico.omo.notifications

import android.app.Activity
import android.view.View
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35])
class BrowserControlsTest {
    @Test fun visible_controls_send_navigation_and_hidden_pages_have_no_toolbar() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val actions=mutableListOf<String>()
        val controls=BrowserControls(activity) {action, url -> actions.add("$action:$url")}
        controls.update("https://docs.example/start",false)
        assertEquals(View.VISIBLE,controls.visibility)
        assertEquals("https://docs.example/start",controls.address.text.toString())
        controls.back.performClick(); controls.forward.performClick(); controls.reload.performClick()
        controls.address.setText("https://docs.example/next?q=%2F#L2")
        controls.go.performClick()
        assertEquals(listOf("back:","forward:","reload:","navigate:https://docs.example/next?q=%2F#L2"),actions)
        controls.update("https://docs.example/next",true)
        assertEquals(View.GONE,controls.visibility)
    }
    @Test fun native_open_reads_boolean_flag_without_rewriting_destination() {
        val request=parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example%2Fa%253Fb%3Fq%3D%252F%23L2&hide_browser_controls=true")!!
        assertEquals("https://docs.example/a%3Fb?q=%2F#L2",request.url)
        assertTrue(request.hidden)
        assertNull(parseBrowserOpen("omo-ui:open?url=javascript%3Aalert(1)&hide_browser_controls=true"))
        assertNull(parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example&hide_browser_controls=yes"))
    }

    @Test fun native_open_accepts_the_focus_key_a_single_window_app_has_no_use_for() {
        val request=parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example%2F&focus_key=abc")!!
        assertEquals("https://docs.example/",request.url)
        assertNull(parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example%2F&focus_key=a&focus_key=b"))
    }

    @Test fun native_open_carries_the_forward_tunnel_address_only_when_it_is_one() {
        val tunnel="http://demo-0123456789abcdef0123456789abcdef.omo/start?q=a%20b"
        val enc=java.net.URLEncoder.encode(tunnel,"UTF-8")
        val request=parseBrowserOpen("omo-ui:open?url=http%3A%2F%2Fomo-relay.invalid%2F_omo%2Fproxy%2Fbootstrap&hide_browser_controls=false&tunnel=$enc")!!
        assertEquals(tunnel,request.tunnel)
        assertNull(parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example&tunnel=https%3A%2F%2Fdocs.example"))
        assertNull(parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example&tunnel=$enc&tunnel=$enc"))
        assertNull(parseBrowserOpen("omo-ui:open?url=https%3A%2F%2Fdocs.example")!!.tunnel)
    }

    @Test fun go_click_keeps_the_edit_after_the_address_loses_focus() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val destinations=mutableListOf<String>()
        val controls=BrowserControls(activity) {action,url -> if(action=="navigate") destinations.add(url)}
        activity.setContentView(controls)
        controls.update("https://docs.example/start",false)
        controls.address.requestFocus()
        controls.address.setText("https://docs.example/next")
        controls.address.clearFocus()
        controls.go.performClick()
        assertEquals(listOf("https://docs.example/next"),destinations)
    }

}
