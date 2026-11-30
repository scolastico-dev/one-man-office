package dev.scolastico.omo.notifications

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Bundle
import android.os.Message
import android.os.ResultReceiver
import android.view.ViewGroup
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.core.content.ContextCompat
import androidx.webkit.ProxyConfig
import androidx.webkit.ProcessGlobalConfig
import androidx.webkit.ProxyController
import androidx.webkit.WebViewFeature

/** Runs outside the board process: Android's proxy override is process-wide. No Tauri bridge exists here. */
class ProxyBrowserActivity:ComponentActivity() {
    private var page:ProxyBrowserPage?=null
    private var id=""
    private var result:ResultReceiver?=null
    private var owner:ProxyBrowserOwnerConnection?=null
    private val receiver=object:BroadcastReceiver() {
        override fun onReceive(context:Context,intent:Intent) {
            if(intent.getStringExtra("id")==id) finish()
        }
    }
    override fun onCreate(savedInstanceState:Bundle?) {
        id=intent.getStringExtra("id") ?: ""
        @Suppress("DEPRECATION")
        val callback:ResultReceiver?=intent.getParcelableExtra("closed")
        result=callback
        // Must precede every WebView in this dedicated process.
        try {
            if(!directoryReady) {
                ProcessGlobalConfig.apply(ProcessGlobalConfig().setDataDirectorySuffix(this,"proxy-browser"))
                directoryReady=true
            }
        } catch(_:Exception) {
            super.onCreate(savedInstanceState);finish();return
        }
        super.onCreate(savedInstanceState)
        if(!supported(this)) {finish();return}
        ContextCompat.registerReceiver(this,receiver,IntentFilter(CLOSE),ContextCompat.RECEIVER_NOT_EXPORTED)
        registered=true
        onBackPressedDispatcher.addCallback(this,object:OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {page?.back()}
        })
        bindOwner(intent)
    }
    private var registered=false
    private fun bindOwner(intent:Intent) {
        owner=ProxyBrowserOwnerConnection(this,id,{open(intent)}, {page?.close();page=null;finish()})
        owner!!.start()
    }
    override fun onNewIntent(intent:Intent) {
        super.onNewIntent(intent)
        page?.close();page=null
        owner?.close();owner=null
        result?.send(0,Bundle().apply {putString("id",id)})
        setIntent(intent)
        id=intent.getStringExtra("id") ?: ""
        @Suppress("DEPRECATION")
        val callback:ResultReceiver?=intent.getParcelableExtra("closed")
        result=callback
        bindOwner(intent)
    }
    private fun open(intent:Intent) {
        val next=intent.getStringExtra("id") ?: return finish()
        val url=intent.getStringExtra("url") ?: return finish()
        val port=intent.getIntExtra("port",0)
        if(port !in 1..65535 || LinkPolicy.outsideTarget(url)==null) return finish()
        if(next==id && page!=null) {page?.navigate(url);return}
        if(page!=null) {
            page?.close()
            result?.send(0,Bundle().apply {putString("id",id)})
        }
        id=next
        @Suppress("DEPRECATION")
        result=intent.getParcelableExtra("closed")
        page=ProxyBrowserPage(this,port,url,{proxyPort,done ->
            try {
                ProxyController.getInstance().setProxyOverride(proxyBrowserConfig(proxyPort),ContextCompat.getMainExecutor(this)) {done(true)}
            } catch(_:Exception) {done(false)}
        },{finish()})
        title="omo ui · Proxy browser"
        setContentView(page!!.frame)
    }
    override fun onDestroy() {
        page?.close();page=null
        owner?.close();owner=null
        if(registered) unregisterReceiver(receiver)
        if(!isChangingConfigurations) result?.send(0,Bundle().apply {putString("id",id)})
        super.onDestroy()
    }
    companion object {
        const val CLOSE="dev.scolastico.omo.notifications.CLOSE_PROXY_BROWSER"
        private var directoryReady=false
        fun supported(context:Context)=
            WebViewFeature.isStartupFeatureSupported(context,WebViewFeature.STARTUP_FEATURE_SET_DATA_DIRECTORY_SUFFIX) &&
                WebViewFeature.isFeatureSupported(WebViewFeature.PROXY_OVERRIDE)
    }
}

/** No direct fallback, including Chromium's implicit localhost bypass. */
internal fun proxyBrowserConfig(port:Int):ProxyConfig {
    require(port in 1..65535)
    return ProxyConfig.Builder().addProxyRule("socks5://127.0.0.1:$port").removeImplicitRules().build()
}

/** Native chrome and ordinary remote WebViews. Initial navigation waits for proxy installation. */
internal class ProxyBrowserPage(
    private val activity:ComponentActivity,port:Int,url:String,
    install:(Int,(Boolean)->Unit)->Unit,private val finish:()->Unit,
) {
    val frame=LinearLayout(activity)
    val controls=BrowserControls(activity) {action,target ->
        when(action) {
            "navigate" -> navigate(target)
            "back" -> if(ready && view.canGoBack()) view.goBack() else if(pages.size>1) closePage()
            "forward" -> view.goForward()
            "reload" -> if(ready) view.reload()
        }
    }
    private val status=TextView(activity)
    private val pages=mutableListOf<WebView>()
    private var ready=false
    private var closed=false
    private val files=BoardFiles(activity.activityResultRegistry)
    val view:WebView get()=pages.last()
    init {
        frame.orientation=LinearLayout.VERTICAL
        androidx.core.view.ViewCompat.setOnApplyWindowInsetsListener(frame) {view,insets ->
            val safe=insets.getInsets(androidx.core.view.WindowInsetsCompat.Type.systemBars() or androidx.core.view.WindowInsetsCompat.Type.displayCutout())
            view.setPadding(safe.left,safe.top,safe.right,safe.bottom)
            androidx.core.view.WindowInsetsCompat.CONSUMED
        }
        status.text="omo ui · Proxy browser · Connecting through omo…"
        frame.addView(status)
        frame.addView(controls)
        show(newPage())
        controls.update(url,false)
        install(port) {ok ->
            if(!closed) {
                ready=ok
                status.text=if(ok) "omo ui · Proxy browser" else "Cannot install proxy. Update Android System WebView."
                if(ok) navigate(url)
            }
        }
    }
    private fun newPage():WebView {
        val remote=WebView(activity)
        remote.settings.javaScriptEnabled=true
        remote.settings.domStorageEnabled=true
        remote.settings.allowFileAccess=false
        remote.settings.allowContentAccess=false
        remote.settings.setSupportMultipleWindows(true)
        remote.webViewClient=object:WebViewClient() {
            override fun shouldOverrideUrlLoading(view:WebView,request:WebResourceRequest):Boolean =
                !ready || LinkPolicy.outsideTarget(request.url.toString())==null
            override fun onPageFinished(view:WebView,url:String) {update(view,url)}
            override fun doUpdateVisitedHistory(view:WebView,url:String,isReload:Boolean) {update(view,url)}
        }
        remote.webChromeClient=object:WebChromeClient() {
            override fun onCreateWindow(view:WebView,isDialog:Boolean,isUserGesture:Boolean,resultMsg:Message):Boolean {
                if(!ready || closed) return false
                val child=newPage()
                show(child)
                (resultMsg.obj as WebView.WebViewTransport).webView=child
                resultMsg.sendToTarget()
                return true
            }
            override fun onCloseWindow(window:WebView) {
                if(window===view) closePage() else if(pages.remove(window)) window.destroy()
            }
            override fun onShowFileChooser(view:WebView,callback:android.webkit.ValueCallback<Array<android.net.Uri>>,params:FileChooserParams)=files.choose(callback,params)
        }
        return remote
    }
    private fun show(remote:WebView) {
        pages.lastOrNull()?.let {frame.removeView(it)}
        pages.add(remote)
        frame.addView(remote,LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,0,1f))
    }
    private fun update(remote:WebView,url:String) {
        if(!closed && remote===view) controls.update(url,false)
    }
    fun navigate(input:String) {
        if(!ready || closed) return
        val value=input.trim()
        val authority=value.substringBefore('/').substringBefore('?').substringBefore('#')
        val host=authority.substringBefore(':')
        val target=if(value.contains("://")) value else if(host.equals("localhost",true) || host.matches(Regex("[0-9.]+")) || value.startsWith("[")) "http://$value" else "https://$value"
        if(LinkPolicy.outsideTarget(target)!=null) {
            val uri=android.net.Uri.parse(target)
            view.loadUrl(if(uri.path.isNullOrEmpty()) uri.buildUpon().path("/").build().toString() else target)
        }
    }
    fun back() {if(ready && view.canGoBack()) view.goBack() else closePage()}
    private fun closePage() {
        if(pages.size==1) {finish();return}
        val old=pages.removeAt(pages.lastIndex)
        frame.removeView(old);old.stopLoading();old.destroy()
        frame.addView(view,LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,0,1f))
        controls.update(view.url ?: "",false)
    }
    fun close() {
        closed=true;ready=false;files.close()
        for(remote in pages) {frame.removeView(remote);remote.stopLoading();remote.destroy()}
        pages.clear()
    }
}
