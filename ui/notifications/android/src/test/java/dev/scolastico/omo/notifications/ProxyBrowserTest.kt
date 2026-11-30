package dev.scolastico.omo.notifications

import androidx.activity.ComponentActivity
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35])
class ProxyBrowserTest {
    @Test fun no_page_loads_until_the_all_destination_proxy_has_been_installed() {
        val owner=Robolectric.buildActivity(ComponentActivity::class.java).setup()
        val activity=owner.get()
        var ready:((Boolean)->Unit)?=null
        val page=ProxyBrowserPage(activity,3001,"http://localhost:3000/",{port,callback -> assertEquals(3001,port);ready=callback},{})
        assertNull(shadowOf(page.view).lastLoadedUrl)
        ready!!(true)
        assertEquals("http://localhost:3000/",shadowOf(page.view).lastLoadedUrl)
        page.controls.address.setText("google.com")
        page.controls.go.performClick()
        assertEquals("https://google.com/",shadowOf(page.view).lastLoadedUrl)
        page.controls.address.setText("file:///etc/passwd")
        page.controls.go.performClick()
        assertEquals("https://google.com/",shadowOf(page.view).lastLoadedUrl)
        page.close();owner.destroy()
    }
    @Test fun refused_proxy_never_falls_back_to_a_direct_page_load() {
        val owner=Robolectric.buildActivity(ComponentActivity::class.java).setup()
        val page=ProxyBrowserPage(owner.get(),3001,"https://example.com/",{_,done -> done(false)},{})
        assertNull(shadowOf(page.view).lastLoadedUrl)
        page.controls.address.setText("http://localhost:3000")
        page.controls.go.performClick()
        assertNull(shadowOf(page.view).lastLoadedUrl)
        page.close();owner.destroy()
    }
    @Test fun browser_proxy_covers_loopback_external_http_and_https_without_direct_fallback() {
        val config=proxyBrowserConfig(3001)
        assertEquals(1,config.proxyRules.size)
        assertEquals("socks5://127.0.0.1:3001",config.proxyRules[0].url)
        assertTrue(config.bypassRules.contains("<-loopback>"))
        assertFalse(config.isReverseBypassEnabled)
        for(bad in listOf(0,-1,65536)) {
            try {proxyBrowserConfig(bad);fail("Accepted invalid port $bad")} catch(_:IllegalArgumentException) {}
        }
    }
}
