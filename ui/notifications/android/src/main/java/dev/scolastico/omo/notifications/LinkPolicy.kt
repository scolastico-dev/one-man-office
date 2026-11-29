package dev.scolastico.omo.notifications

import java.net.URI

/**
 * Which addresses the board WebView shows itself: omo's own pages (the board's host and the hosts
 * below it) and the hosts the user added. Everything else goes to the normal browser.
 * Mirrors `omo_ui_core::links::LinkPolicy`; `hosts` are already checked and lowercased by the native side.
 */
class LinkPolicy(private val boardOrigin:String,private val hosts:List<String>) {
    private val boardHost=hostOf(boardOrigin) ?: ""
    private val boardPort=portOf(boardOrigin)
    fun opensInside(url:String):Boolean {
        if(url=="about:blank") return true
        val uri=parse(url) ?: return false
        if(uri.scheme?.lowercase() !in listOf("http","https")) return false
        val host=hostOf(url) ?: return false
        if(host.isEmpty() || host==SETUP_HOST) return false
        // Another port of the board's host is another service (an agent's dev server, say).
        if(boardHost.isNotEmpty() && portOf(url)==boardPort && (host==boardHost || (!isAddress(host) && host.endsWith(".$boardHost")))) return true
        if(isApp(url)) return true
        return !isAddress(host) && hosts.any {glob(it,host)}
    }
    /**
     * The relay's bridge shows the board to the server under a virtual host, so addresses the server
     * builds (a forward's Open address) name it. They are reached through the private board address.
     */
    fun localize(url:String):String? {
        val uri=parse(url) ?: return null
        if(uri.scheme?.lowercase()!="http" || uri.userInfo!=null || hostOf(url)!=RELAY_HOST || portOf(url)!=80) return null
        val base=parse(boardOrigin) ?: return null
        val rest=url.substring(url.indexOf("//")+2).let {r -> r.indexOfAny(charArrayOf('/','?','#')).let {if(it<0) "" else r.substring(it)}}
        return "${base.scheme}://${base.rawAuthority}"+(if(rest.isEmpty()||rest[0]!='/') "/" else "")+rest
    }
    companion object {
        /** The host the relay's bridge gives the server (`omo-relay.invalid` in `relay/bridge.rs`). */
        const val RELAY_HOST="omo-relay.invalid"
        /** The bundled connection screen is served from this host. */
        const val SETUP_HOST="tauri.localhost"
        private fun parse(url:String):URI? = try {URI(url)} catch(e:Exception) {null}
        private fun hostOf(url:String):String? {
            val host=parse(url)?.host ?: return null
            return host.trimEnd('.').lowercase()
        }
        private fun portOf(url:String):Int {
            val uri=parse(url) ?: return -1
            return if(uri.port!=-1) uri.port else if(uri.scheme?.lowercase()=="https") 443 else 80
        }
        private fun isAddress(host:String) = host.startsWith("[") || host.contains(':') || host.all {it.isDigit() || it=='.'}
        private val APP_HOST=Regex("^(?i:[a-z0-9-]{1,29})-[0-9a-f]{32}\\.(?i:omo)$")
        /**
         * A registered app at its tunnel address `http://<name>-<id>.omo/`, which the app's proxy
         * (see [AppProxy]) carries to omo; the same shape the Rust side serves.
         */
        fun isApp(url:String):Boolean {
            val uri=parse(url) ?: return false
            if(uri.scheme!="http" || uri.userInfo!=null || (uri.port!=-1 && uri.port!=80)) return false
            val host=uri.host ?: return false
            return APP_HOST.matches(host)
        }
        /** A web address without credentials: the only kind handed to the browser. */
        fun outsideTarget(url:String):String? {
            val uri=parse(url) ?: return null
            val web=uri.scheme?.lowercase() in listOf("http","https")
            return if(web && !uri.host.isNullOrEmpty() && uri.userInfo==null) url else null
        }
        fun glob(pattern:String,text:String):Boolean {
            var p=0;var t=0;var star=-1;var mark=0
            while(t<text.length) {
                if(p<pattern.length && pattern[p]=='*') {star=p;mark=t;p++}
                else if(p<pattern.length && pattern[p]==text[t]) {p++;t++}
                else if(star>=0) {p=star+1;mark++;t=mark}
                else return false
            }
            return pattern.substring(p).all {it=='*'}
        }
    }
}
