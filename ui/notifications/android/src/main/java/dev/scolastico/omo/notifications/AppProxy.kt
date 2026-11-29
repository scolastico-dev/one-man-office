package dev.scolastico.omo.notifications

import androidx.webkit.ProxyConfig
import androidx.webkit.ProxyController
import androidx.webkit.WebViewFeature
import java.util.concurrent.Executor

/**
 * omo's registered apps are reached at `http://<name>-<id>.omo/`, an address no network resolves. The
 * native side serves a private loopback SOCKS listener that carries those connections through the
 * board connection; the WebViews send only `*.omo` there (reverse bypass) and everything else directly.
 */
object AppProxy {
    /** True once the WebViews route `.omo` addresses to the native listener. */
    @Volatile var active=false
        private set
    fun supported()=WebViewFeature.isFeatureSupported(WebViewFeature.PROXY_OVERRIDE) &&
        WebViewFeature.isFeatureSupported(WebViewFeature.PROXY_OVERRIDE_REVERSE_BYPASS)
    fun config(port:Int):ProxyConfig=ProxyConfig.Builder()
        .addProxyRule("socks5://127.0.0.1:$port")
        .addBypassRule("*.omo")
        .setReverseBypassEnabled(true)
        .build()
    fun apply(port:Int,executor:Executor,done:(Boolean)->Unit) {
        if(!supported()) {active=false;done(false);return}
        try {
            ProxyController.getInstance().setProxyOverride(config(port),executor) {active=true;done(true)}
        } catch(e:Exception) {active=false;done(false)}
    }
    fun clear(executor:Executor) {
        active=false
        if(!supported()) return
        try {ProxyController.getInstance().clearProxyOverride(executor) {}} catch(e:Exception) {/* Nothing to clear. */}
    }
}
