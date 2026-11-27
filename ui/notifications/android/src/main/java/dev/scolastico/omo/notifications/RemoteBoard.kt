package dev.scolastico.omo.notifications

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.webkit.HttpAuthHandler
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import org.json.JSONObject

/** A separate WebView without Tauri/JavaScript native command interfaces. */
class RemoteBoard(private val activity:Activity,private val chrome:TrustedChrome,args:JSONObject) {
    private val origin=args.getString("origin")
    val view=WebView(activity)
    @Volatile private var policy=LinkPolicy(origin,hostsOf(args))
    private var hideBrowserControls=false
    private val files=BoardFiles((activity as androidx.activity.ComponentActivity).activityResultRegistry)
    init {
        require(WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT))
        view.settings.javaScriptEnabled=true
        view.settings.domStorageEnabled=true
        val auth=args.getString("auth")
        val user=args.getString("username")
        val secret=args.getString("secret")
        WebViewCompat.addDocumentStartJavaScript(view,args.getString("script"),setOf(origin))
        view.webViewClient=object:WebViewClient() {
            override fun shouldOverrideUrlLoading(view:WebView,request:WebResourceRequest):Boolean {
                val url=request.url.toString()
                if(url=="omo-ui:configure") {chrome.showSetup();return true}
                if(openRequest(request)) return true
                if(policy.opensInside(url)) return false
                // A page that is not omo's never shows in the board view: a link, a redirect or a script
                // that leads there goes to the normal browser; a frame that wants it is simply refused.
                if(request.isForMainFrame) openOutside(url)
                return true
            }
            override fun onPageFinished(view:WebView,url:String) {updateBrowser(url)}
            override fun doUpdateVisitedHistory(view:WebView,url:String,isReload:Boolean) {updateBrowser(url)}
            override fun onReceivedHttpAuthRequest(view:WebView,handler:HttpAuthHandler,host:String,realm:String) {
                if(auth=="basic" && boardChallengeAllowed(origin,view.url ?: "",host,realm) && handler.useHttpAuthUsernamePassword()) {
                    handler.proceed(user,secret)
                } else handler.cancel()
            }
        }
        // Default WebChromeClient refuses custom fullscreen views: the frame remains visible.
        view.webChromeClient=object:WebChromeClient() {
            override fun onShowFileChooser(view:WebView,callback:android.webkit.ValueCallback<Array<Uri>>,params:FileChooserParams)=files.choose(callback,params)
        }
        chrome.showBoard(view)
        view.loadUrl(args.getString("url"))
    }
    private fun openRequest(request:WebResourceRequest):Boolean {
        val url=request.url.toString()
        if(!request.isForMainFrame || !url.startsWith("omo-ui:open?")) return false
        val page=parseBrowserOpen(url)
        if(page!=null) {
            hideBrowserControls=page.hidden
            if(policy.opensInside(page.url)) view.loadUrl(page.url) else openOutside(page.url)
        }
        return true
    }
    private fun updateBrowser(url:String) {
        val parsed=Uri.parse(url)
        val base=Uri.parse(origin)
        val board=parsed.scheme==base.scheme && parsed.authority==base.authority && !parsed.path.orEmpty().startsWith("/proxy/")
        if(board && !parsed.path.orEmpty().startsWith("/_omo/")) hideBrowserControls=false
        chrome.updateBrowser(url,board || hideBrowserControls) {target ->
            if(LinkPolicy.outsideTarget(target)!=null) {
                if(policy.opensInside(target)) view.loadUrl(target) else openOutside(target)
            }
        }
    }
    private fun openOutside(url:String) {
        val target=LinkPolicy.outsideTarget(url) ?: return
        try {
            activity.startActivity(Intent(Intent.ACTION_VIEW,Uri.parse(target)).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch(e:Exception) {/* No browser installed: nothing opens. */}
    }
    fun setHosts(hosts:List<String>) {policy=LinkPolicy(origin,hosts)}
    fun close() {files.close();view.stopLoading()}
    fun navigate(url:String) {
        require(Uri.parse(url).scheme in listOf("http","https"))
        chrome.showBoard(view)
        view.loadUrl(url)
    }
}

private fun hostsOf(args:JSONObject):List<String> {
    val list=args.optJSONArray("hosts") ?: return emptyList()
    return List(list.length()) {list.getString(it)}
}
