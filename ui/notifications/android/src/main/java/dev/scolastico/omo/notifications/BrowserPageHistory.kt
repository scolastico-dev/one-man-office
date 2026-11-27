package dev.scolastico.omo.notifications

import android.net.Uri
import android.webkit.WebView

/** Visibility belongs to a history entry, including separate opens of the same address. */
internal class BrowserPageHistory {
    private val flags=mutableMapOf<Int,Boolean>()
    private var addresses=emptyList<String>()
    private var index=-1
    private var active=false
    private var pending:Boolean?=null

    fun opening(hidden:Boolean) {pending=hidden}

    fun visited(next:List<String>,at:Int,board:Boolean):Boolean {
        if(at !in next.indices) return pending ?: active
        val traversal=next==addresses && at!=index
        val hidden=pending ?: when {
            board -> false
            traversal || at<index -> flags[at] ?: false
            at==index -> flags[at] ?: active
            else -> active
        }
        // A new navigation after Back replaces the old forward entries. Explicit opens
        // disambiguate the case where the replacement has exactly the same address.
        if(at>index && (pending!=null || next!=addresses)) flags.keys.removeAll {it>=at}
        flags.keys.removeAll {it>=next.size}
        flags[at]=hidden
        addresses=next.toList()
        index=at
        active=hidden
        pending=null
        return hidden
    }

    fun current(at:Int):Boolean=flags[at] ?: pending ?: active

    fun update(view:WebView,url:String,origin:String,chrome:TrustedChrome,committed:Boolean,onNavigate:(String)->Unit) {
        val history=view.copyBackForwardList()
        val currentUrl=history.currentItem?.url ?: url
        val parsed=Uri.parse(currentUrl)
        val base=Uri.parse(origin)
        val board=parsed.scheme==base.scheme && parsed.authority==base.authority && !parsed.path.orEmpty().startsWith("/proxy/")
        val hidden=if(committed) {
            val urls=(0 until history.size).map {history.getItemAtIndex(it).url}
            visited(urls,history.currentIndex,board && !parsed.path.orEmpty().startsWith("/_omo/"))
        } else current(history.currentIndex)
        chrome.updateBrowser(currentUrl,board || hidden,onNavigate)
    }
}
