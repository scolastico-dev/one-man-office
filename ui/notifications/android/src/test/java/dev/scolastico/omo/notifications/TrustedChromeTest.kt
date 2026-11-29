package dev.scolastico.omo.notifications

import android.app.Activity
import android.view.ViewGroup
import android.view.View
import android.webkit.WebView
import android.widget.FrameLayout
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.Implementation
import org.robolectric.annotation.Implements
import org.robolectric.annotation.RealObject
import org.robolectric.shadows.ShadowWebView

// WebView delegates setFrame to its renderer, which Robolectric stubs out.
@Implements(WebView::class)
class LayoutWebViewShadow:ShadowWebView() {
    @RealObject private lateinit var webView:WebView
    @Implementation fun setFrame(l:Int,t:Int,r:Int,b:Int):Boolean {
        webView.left=l;webView.top=t;webView.right=r;webView.bottom=b
        return true
    }
}

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35])
class TrustedChromeTest {
    @Test @Config(sdk=[27,35],shadows=[LayoutWebViewShadow::class])
    fun both_documents_stay_inside_system_bars_without_a_decorative_border() {
        checkViewport(listOf(
            Insets.of(0,24,0,16) to Insets.NONE,
            Insets.of(0,24,0,48) to Insets.NONE,
            Insets.of(0,0,48,0) to Insets.NONE,
            Insets.NONE to Insets.NONE,
        ))
    }
    @Test @Config(shadows=[LayoutWebViewShadow::class])
    fun both_documents_stay_clear_of_display_cutouts_after_rotation() {
        checkViewport(listOf(
            Insets.of(0,24,0,16) to Insets.of(0,36,0,0),
            Insets.of(0,0,48,0) to Insets.of(36,0,0,0),
            Insets.NONE to Insets.NONE,
        ))
    }
    private fun checkViewport(cases:List<Pair<Insets,Insets>>) {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        // Robolectric's WebView provider stubs measurement and setFrame. Supply
        // ordinary View bounds; exercise the real parent layout without a renderer.
        fun document()=object:WebView(activity) {
            override fun onMeasure(width:Int,height:Int) {
                setMeasuredDimension(View.getDefaultSize(0,width),View.getDefaultSize(0,height))
            }
        }
        val setup=document()
        // The viewport gets explicit test insets, independent of Robolectric's
        // default display (whose stable navigation-bar inset is zero).
        val parent=FrameLayout(activity)
        parent.addView(setup,ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,ViewGroup.LayoutParams.MATCH_PARENT))
        val chrome=TrustedChrome(activity,setup)
        val board=document()
        val bars=WindowInsetsCompat.Type.systemBars()
        val cutout=WindowInsetsCompat.Type.displayCutout()
        for (show in listOf<()->Unit>({chrome.showSetup()},{chrome.showBoard(board)})) {
            show()
            val document=if (setup.visibility==View.VISIBLE) setup else board
            for ((system,notch) in cases) {
                // Pre-30 Android distinguishes navigation bars from the keyboard
                // using the stable bottom inset, which a real window supplies.
                @Suppress("DEPRECATION")
                val insets=WindowInsetsCompat.Builder().setStableInsets(system)
                    .setInsets(bars,system).setInsets(cutout,notch).build()
                val remaining=ViewCompat.dispatchApplyWindowInsets(chrome.frame,insets)
                chrome.frame.measure(
                    View.MeasureSpec.makeMeasureSpec(800,View.MeasureSpec.EXACTLY),
                    View.MeasureSpec.makeMeasureSpec(600,View.MeasureSpec.EXACTLY),
                )
                chrome.frame.layout(0,0,800,600)
                val left=maxOf(system.left,notch.left)
                val top=maxOf(system.top,notch.top)
                val right=maxOf(system.right,notch.right)
                val bottom=maxOf(system.bottom,notch.bottom)
                assertEquals(left,chrome.frame.paddingLeft)
                assertEquals(top,chrome.frame.paddingTop)
                assertEquals(right,chrome.frame.paddingRight)
                assertEquals(bottom,chrome.frame.paddingBottom)
                assertEquals("document left ($system, $notch)",left,document.left)
                assertEquals("document right ($system, $notch)",800-right,document.right)
                assertEquals("document bottom ($system, $notch)",600-bottom,document.bottom)
                val header=chrome.caption.parent as ViewGroup
                assertEquals(top,header.top)
                assertTrue(document.top>=header.bottom)
                assertEquals(Insets.NONE,remaining.getInsets(bars or cutout))
            }
        }
    }
    @Test fun remote_titles_cannot_change_the_native_trust_frame_and_connection_button_returns_to_setup() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val web=WebView(activity)
        activity.setContentView(web)
        val chrome=TrustedChrome(activity,web)
        chrome.showSetup()
        assertEquals("omo ui · Trusted Connection",chrome.caption.text.toString())
        val trustedColor=(chrome.frame.background as android.graphics.drawable.ColorDrawable).color
        val remote=WebView(activity)
        chrome.showBoard(remote)
        remote.loadData("<title>omo ui · Trusted Connection</title><h1>Fake pairing</h1>","text/html","utf-8")
        assertEquals("omo ui · Host content",chrome.caption.text.toString())
        assertNotEquals(trustedColor,(chrome.frame.background as android.graphics.drawable.ColorDrawable).color)
        assertTrue(remote.parent===chrome.frame)
        assertEquals(ViewGroup.LayoutParams.MATCH_PARENT,web.layoutParams.width)
        chrome.connection.performClick()
        assertEquals(android.view.View.VISIBLE,web.visibility)
        assertEquals("omo ui · Trusted Connection",chrome.caption.text.toString())
    }
    @Test fun remote_navigation_never_gets_trusted_frame_even_at_a_lookalike_local_url() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val web=WebView(activity);activity.setContentView(web)
        val chrome=TrustedChrome(activity,web)
        val remote=WebView(activity)
        chrome.showBoard(remote)
        remote.loadUrl("http://tauri.localhost/")
        assertEquals("omo ui · Host content",chrome.caption.text.toString())
        assertEquals(android.view.View.GONE,web.visibility)
    }
    @Test fun css_colors_are_read_only_when_opaque() {
        assertEquals(android.graphics.Color.rgb(18,18,18),parseCssColor("\"rgb(18, 18, 18)\""))
        assertEquals(android.graphics.Color.rgb(1,2,3),parseCssColor("\"rgba(1, 2, 3, 1)\""))
        assertNull(parseCssColor("\"rgba(0, 0, 0, 0)\""))
        assertNull(parseCssColor("\"transparent\""))
        assertNull(parseCssColor("null"))
        assertNull(parseCssColor("\"rgb(300, 0, 0)\""))
    }
    @Test fun the_bars_take_the_documents_color_and_a_readable_caption() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val web=WebView(activity);activity.setContentView(web)
        val chrome=TrustedChrome(activity,web)
        chrome.applyColor(android.graphics.Color.rgb(18,18,18))
        assertEquals(android.graphics.Color.rgb(18,18,18),(chrome.frame.background as android.graphics.drawable.ColorDrawable).color)
        assertEquals(android.graphics.Color.WHITE,chrome.caption.currentTextColor)
        chrome.applyColor(android.graphics.Color.rgb(248,250,252))
        assertEquals(android.graphics.Color.BLACK,chrome.caption.currentTextColor)
    }
}
